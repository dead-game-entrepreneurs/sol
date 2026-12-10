// Package games is the realm's game sessions: hosting public and private
// games, listing and finding them, the discovery handshake that learns each
// player's NAT mapping and introduces joiners to the host, and the relay hooks
// that replace those endpoints with relay ports. docs/services/games.md
// describes it.
package games

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/service/stats"
)

// Message IDs both titles share.
const (
	MsgStartGame      = 0x23
	MsgUpdateGameData = 0x44
	MsgGameDiscovered = 0x3E
	MsgClientFound    = 0x40
)

// Reply codes (upstream RequestCreatePublicGame.hpp and friends).
const (
	ReplySuccess  = 0
	ReplyFatal    = 1
	ReplyGeneral  = 2
	ReplyNameUsed = 38
	// ReplyTimeout and ReplyNotFound answer lookups (RequestGetGame.hpp).
	ReplyTimeout  = 1
	ReplyNotFound = 2
)

// MaxPlayers is a game's party size (upstream GameSession::m_members).
const MaxPlayers = 4

// MaxName bounds a game name, in characters.
const MaxName = 64

// State is a game's lifecycle.
type State uint8

const (
	// NotReady: created, waiting for the host's discovery datagram.
	NotReady State = iota
	// Open: the host's endpoint is known and joiners are introduced.
	Open
	// Started: removed from the lists; its players keep playing.
	Started
)

// Player is a signed-in user's game state.
type Player struct {
	User *login.User
	// Key identifies the player to the relay.
	Key  uint64
	Game *Game
	Host bool
	// LocalAddr and LocalPort are the LAN endpoint the client reported.
	LocalAddr string
	LocalPort uint32
	// Observed is the endpoint its discovery datagram came from.
	Observed netip.AddrPort
}

// Game is one hosted game.
type Game struct {
	ID      uint32
	Name    string
	Owner   string
	Private bool
	State   State
	Members []*Player
	// Current and Max players; the host's game data may overwrite both.
	Current, Max int
	// Data is the title's listing text (CoN game data, RTA game info).
	Data        string
	Description string
	Attributes  [5]int8
	// Info is the create request's game info text, for the codec's Stats.
	Info string
	// StartedAt is when the host started the game.
	StartedAt time.Time
	removed   bool
}

// Host is the game's owner, or nil.
func (g *Game) Host() *Player {
	if len(g.Members) == 0 || !g.Members[0].Host {
		return nil
	}
	return g.Members[0]
}

// joinable reports an open game with room for p (upstream IsJoinable).
func (g *Game) joinable(p *Player) bool {
	if p != nil && slices.Contains(g.Members, p) {
		return false
	}
	return !g.removed && g.State == Open && g.Current < g.Max
}

// View is what one player is shown of another's endpoints.
type View struct {
	External  netip.AddrPort
	LocalAddr string
	LocalPort uint32
	// SameNetwork: the viewer shares the player's public address.
	SameNetwork bool
}

// Listing is a game as one viewer sees it in a list.
type Listing struct {
	Game *Game
	Host View
	// Data is the game's listing text, rewritten for the relay if needed.
	Data string
}

// Create is a decoded create request.
type Create struct {
	// Info is the game info text as sent, kept for the codec's Stats.
	Name, Data, Info string
	Attributes       [5]int8
	LocalAddr        string
	LocalPort        uint32
}

// Relay is the relay service as games uses it.
type Relay interface {
	Reserve(key uint64, group uint32) (netip.AddrPort, error)
	Endpoint(key uint64) (netip.AddrPort, bool)
	Observe(key uint64, observed netip.AddrPort, port int)
	Release(key uint64, reason string)
	Detach(key uint64)
	GameData(data string, host netip.AddrPort) string
}

// Rooms is the chat service as games uses it.
type Rooms interface {
	LeavePrivate(*login.User)
	ClosePrivate(name string)
}

// Users is the login service as games uses it.
type Users interface {
	User(*service.Session) *login.User
	BySessionID(string) *login.User
	OnLeave(func(*login.User))
	All() []*login.User
}

// Service is the games service of one runtime.
type Service struct {
	rt    *service.Runtime
	opts  Options
	users Users
	rooms Rooms
	relay Relay
	games []*Game
	// started are games in progress while a member is still signed in.
	started []*Game
	next    uint32
	keys    uint64
	key     *service.Key[Player]
}

// New registers the title's game handlers. rooms may be nil.
func New(rt *service.Runtime, users Users, rooms Rooms, opts Options) (*Service, error) {
	if opts.Codec == nil {
		return nil, errors.New("games: a title codec is required")
	}
	g := &Service{rt: rt, opts: opts, users: users, rooms: rooms, key: service.NewKey[Player]("games")}
	users.OnLeave(g.left)
	ids := opts.IDs
	rt.Handle(ids.CreatePublic, g.create(false))
	rt.Handle(ids.CreatePrivate, g.create(true))
	rt.Handle(ids.GetGame, g.getGame)
	rt.Handle(ids.Match, g.match)
	rt.Handle(ids.Discovery, g.discoveryRequest)
	rt.Handle(ids.Cancel, g.cancel)
	for _, id := range ids.Acknowledge {
		rt.Handle(id, acknowledge)
	}
	if ids.JoinSuccess != 0 {
		rt.Handle(ids.JoinSuccess, g.joinSuccess)
	}
	rt.Handle(MsgStartGame, g.start)
	rt.Handle(MsgUpdateGameData, g.updateData)
	return g, nil
}

// AttachRelay routes endpoints through r. Call it with Runtime.Mu held,
// before serving.
func (g *Service) AttachRelay(r Relay) { g.relay = r }

// Player returns u's game state.
func (g *Service) Player(u *login.User) *Player {
	p := service.State(u.Session, g.key)
	if p.User == nil {
		g.keys++
		p.User, p.Key = u, g.keys
	}
	return p
}

// SameParty reports two players in the same game.
func (g *Service) SameParty(a, b *login.User) bool {
	pa, pb := g.Player(a), g.Player(b)
	return pa.Game != nil && pa.Game == pb.Game
}

func (g *Service) find(match func(*Game) bool) *Game {
	for _, game := range g.games {
		if match(game) {
			return game
		}
	}
	return nil
}

func (g *Service) byName(name string) *Game {
	if name == "" {
		return nil
	}
	return g.find(func(x *Game) bool { return x.Name == name })
}

func (g *Service) byID(id uint32) *Game { return g.find(func(x *Game) bool { return x.ID == id }) }

func (g *Service) remove(game *Game, reason string) {
	if game.removed {
		return
	}
	game.removed = true
	g.games = slices.DeleteFunc(g.games, func(x *Game) bool { return x == game })
	g.rt.Log.Info("game removed", "game_id", game.ID, "name", game.Name, "reason", reason)
}

func acknowledge(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

// discoveryEndpoint is where p sends its discovery datagram: the relay port
// that stands for the game's host, so the NAT admits the host's traffic.
func (g *Service) discoveryEndpoint(p *Player) (netip.AddrPort, error) {
	direct := netip.AddrPortFrom(g.rt.Advertise, uint16(g.rt.Info.DiscoveryPort))
	if g.relay == nil {
		return direct, nil
	}
	own, err := g.relay.Reserve(p.Key, p.Game.ID)
	if err != nil {
		return netip.AddrPort{}, err
	}
	if p.Host {
		return own, nil
	}
	if host := p.Game.Host(); host != nil {
		if ep, ok := g.relay.Endpoint(host.Key); ok {
			return ep, nil
		}
	}
	return direct, nil
}

// leaveGame drops p from its game without the relay lease.
func (g *Service) leaveGame(p *Player) {
	game := p.Game
	if game == nil {
		return
	}
	p.Game, p.Host = nil, false
	if i := slices.Index(game.Members, p); i >= 0 {
		game.Members = slices.Delete(game.Members, i, i+1)
		game.Current = max(game.Current-1, 0)
	}
	if !game.removed && (len(game.Members) == 0 || game.Host() == nil) {
		g.remove(game, "empty")
	}
}

func (g *Service) left(u *login.User) {
	p := g.Player(u)
	game := p.Game
	if game != nil && p.Host && !game.removed {
		g.remove(game, "host-left")
	}
	if g.relay != nil {
		g.relay.Detach(p.Key)
	}
	// A later login on the same connection starts as a new player.
	if game != nil {
		game.Members = slices.DeleteFunc(game.Members, func(x *Player) bool { return x == p })
	}
	*p = Player{}
}

func (g *Service) create(private bool) service.Handler {
	return func(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
		req.Body.EncryptedUTF16()
		c, err := g.opts.Codec.DecodeCreate(req.Body, private)
		if err == nil {
			err = req.Body.Err()
		}
		if err != nil {
			return service.Close, err
		}
		reply := func(code uint32, discovery netip.AddrPort) (service.Outcome, error) {
			w := realm.Result(req, code)
			addr := ""
			if discovery.IsValid() {
				addr = discovery.Addr().String()
			}
			w.String(g.opts.Codec.Form(), addr)
			w.U32(uint32(discovery.Port()))
			s.Send(w)
			return service.Keep, nil
		}
		u := g.users.User(s)
		if u == nil {
			return reply(ReplyFatal, netip.AddrPort{})
		}
		refuse := func(code uint32, reason string) (service.Outcome, error) {
			s.Log.Info("game refused", "name", c.Name, "reason", reason)
			return reply(code, netip.AddrPort{})
		}
		if c.Name == "" || len([]rune(c.Name)) > MaxName {
			return refuse(ReplyGeneral, "invalid-name")
		}
		if g.byName(c.Name) != nil {
			return refuse(ReplyNameUsed, "name-in-use")
		}
		p := g.Player(u)
		if p.Game != nil {
			g.leaveGame(p)
		}
		g.next++
		game := &Game{ID: g.next, Name: c.Name, Owner: u.Handle, Private: private, Max: MaxPlayers,
			Data: c.Data, Attributes: c.Attributes, Info: c.Info}
		p.Game, p.Host, p.Observed = game, true, netip.AddrPort{}
		if c.LocalAddr != "" {
			p.LocalAddr, p.LocalPort = c.LocalAddr, c.LocalPort
		}
		game.Members = []*Player{p}
		game.Current = 1
		discovery, err := g.discoveryEndpoint(p)
		if err != nil {
			s.Log.Warn("relay capacity exhausted", "err", err)
			p.Game, p.Host = nil, false
			return refuse(ReplyGeneral, "relay-capacity")
		}
		g.games = append(g.games, game)
		s.Log.Info("game created", "game_id", game.ID, "name", game.Name, "private", private)
		return reply(ReplySuccess, discovery)
	}
}

func (g *Service) getGame(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name := req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := g.users.User(s)
	if u == nil {
		s.Send(realm.Result(req, ReplyTimeout))
		return service.Keep, nil
	}
	game := g.byName(name)
	code := uint32(ReplySuccess)
	switch {
	case game == nil:
		code = ReplyNotFound
	case game.Current >= game.Max || game.Host() == nil:
		code = ReplyTimeout
	}
	if code != ReplySuccess {
		s.Log.Info("game lookup failed", "name", name, "reply", code)
		s.Send(realm.Result(req, code))
		return service.Keep, nil
	}
	p := g.Player(u)
	if p.Game != game {
		g.leaveGame(p)
		p.Game, p.Host = game, false
	}
	w := realm.Result(req, ReplySuccess)
	g.opts.Codec.EncodeGetGame(w, game, g.view(game.Host(), p))
	s.Send(w)
	return service.Keep, nil
}

// view is what viewer is shown of p's endpoints: its relay endpoint while a
// relay runs, else what the client and its discovery datagram reported.
func (g *Service) view(p, viewer *Player) View {
	if g.relay != nil {
		if ep, ok := g.relay.Endpoint(p.Key); ok {
			return View{External: ep, LocalAddr: ep.Addr().String(), LocalPort: uint32(ep.Port())}
		}
		return View{}
	}
	v := View{External: p.Observed, LocalAddr: p.LocalAddr, LocalPort: p.LocalPort}
	v.SameNetwork = viewer != nil && p.Observed.IsValid() && viewer.User.Session.Peer == p.Observed.Addr()
	return v
}

func (g *Service) match(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	var viewer *Player
	if u := g.users.User(s); u != nil {
		viewer = g.Player(u)
	} else if g.opts.MatchNeedsLogin {
		s.Log.Debug("empty game list", "reason", "not-signed-in")
		w := realm.Result(req, ReplySuccess)
		g.opts.Codec.EncodeMatch(w, nil)
		s.Send(w)
		return service.Keep, nil
	}
	var list []Listing
	for _, game := range g.games {
		host := game.Host()
		if game.Private || game.State != Open || host == nil {
			continue
		}
		l := Listing{Game: game, Host: g.view(host, viewer), Data: game.Data}
		if g.relay != nil && l.Host.External.IsValid() {
			l.Data = g.relay.GameData(game.Data, l.Host.External)
		}
		list = append(list, l)
	}
	w := realm.Result(req, ReplySuccess)
	g.opts.Codec.EncodeMatch(w, list)
	s.Send(w)
	return service.Keep, nil
}

func (g *Service) discoveryRequest(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	id, local, port, err := g.opts.Codec.DecodeJoin(req.Body)
	if err == nil {
		err = req.Body.Err()
	}
	if err != nil {
		return service.Close, err
	}
	codes := g.opts.JoinReplies
	reply := func(code uint32, discovery netip.AddrPort) (service.Outcome, error) {
		w := realm.Result(req, code)
		addr := ""
		if discovery.IsValid() {
			addr = discovery.Addr().String()
		}
		w.String(g.opts.Codec.Form(), addr)
		w.U32(uint32(discovery.Port()))
		s.Send(w)
		return service.Keep, nil
	}
	u := g.users.User(s)
	if u == nil {
		return reply(codes.NoUser, netip.AddrPort{})
	}
	game := g.byID(id)
	p := g.Player(u)
	switch {
	case game == nil:
		s.Log.Info("join refused", "game_id", id, "reason", "not-found")
		return reply(codes.NotFound, netip.AddrPort{})
	case codes.CheckJoinable && !game.joinable(p):
		s.Log.Info("join refused", "game_id", id, "reason", "full-or-closed")
		return reply(codes.Full, netip.AddrPort{})
	}
	if p.Game != game {
		g.leaveGame(p)
	}
	p.Game, p.Host = game, false
	if local != "" {
		p.LocalAddr, p.LocalPort = local, port
	}
	discovery, err := g.discoveryEndpoint(p)
	if err != nil {
		s.Log.Warn("relay capacity exhausted", "err", err)
		return reply(codes.NotFound, netip.AddrPort{})
	}
	s.Log.Info("join started", "game_id", id, "name", game.Name)
	return reply(ReplySuccess, discovery)
}

// Discover handles a discovery datagram from the discovery port (relayPort 0)
// or a relay port, and reports whether it named a signed-in session.
func (g *Service) Discover(observed netip.AddrPort, datagram []byte, relayPort int) bool {
	id, ok := realm.ParseDiscovery(datagram)
	if !ok {
		return false
	}
	u := g.users.BySessionID(id)
	if u == nil {
		return false
	}
	via := "discovery"
	if relayPort != 0 {
		via = "relay"
	}
	log := u.Session.Log.With("observed", observed.String(), "via", via)
	if observed.Addr().Unmap() != u.Session.Peer {
		log.Info("discovery refused", "reason", "address-mismatch")
		return true
	}
	p := g.Player(u)
	p.Observed = observed
	if g.relay != nil {
		g.relay.Observe(p.Key, observed, relayPort)
	}
	game := p.Game
	if game == nil || game.removed {
		log.Debug("discovery without a game")
		return true
	}
	if p.Host {
		if game.State != NotReady {
			return true
		}
		game.State = Open
		w := realm.Notify(MsgGameDiscovered)
		g.writeEndpoint(w, g.own(p))
		u.Session.Send(w)
		log.Info("game open", "game_id", game.ID, "name", game.Name)
		return true
	}
	host := game.Host()
	if game.State != Open || host == nil {
		log.Info("join refused", "game_id", game.ID, "reason", "not-open")
		return true
	}
	w := realm.Notify(MsgClientFound)
	g.writeEndpoint(w, g.own(p))
	u.Session.Send(w)
	host.User.Session.Send(g.opts.Codec.RequestConnect(g.view(p, host)))
	log.Info("joiner introduced", "game_id", game.ID, "owner", host.User.Name)
	return true
}

// own is the endpoint a client is told is its own.
func (g *Service) own(p *Player) netip.AddrPort {
	if g.opts.OwnPublicAddress {
		return p.Observed
	}
	return g.view(p, p).External
}

func (g *Service) writeEndpoint(w *realm.Writer, ep netip.AddrPort) {
	addr := ""
	if ep.IsValid() {
		addr = ep.Addr().String()
	}
	w.String(g.opts.Codec.Form(), addr)
	w.U32(uint32(ep.Port()))
}

func (g *Service) cancel(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	if u := g.users.User(s); u != nil {
		p := g.Player(u)
		if game := p.Game; game != nil {
			s.Log.Info("game left", "game_id", game.ID, "name", game.Name)
			g.leaveGame(p)
			if g.relay != nil {
				g.relay.Release(p.Key, "left-game")
			}
		}
		if g.opts.CancelLeavesRoom && g.rooms != nil {
			g.rooms.LeavePrivate(u)
		}
	}
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

func (g *Service) joinSuccess(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	u := g.users.User(s)
	if u == nil {
		s.Send(realm.Result(req, ReplyFatal))
		return service.Keep, nil
	}
	p := g.Player(u)
	game := p.Game
	if game == nil || !game.joinable(p) || len(game.Members) >= MaxPlayers {
		s.Log.Info("join not recorded", "reason", "not-joinable")
		s.Send(realm.Result(req, ReplyFatal))
		return service.Keep, nil
	}
	game.Members = append(game.Members, p)
	game.Current++
	s.Log.Info("game joined", "game_id", game.ID, "name", game.Name, "players", game.Current)
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

func (g *Service) start(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	u := g.users.User(s)
	if u == nil || g.Player(u).Game == nil || g.Player(u).Game.removed {
		s.Send(realm.Result(req, ReplyFatal))
		return service.Keep, nil
	}
	game := g.Player(u).Game
	game.State, game.StartedAt = Started, g.rt.Now()
	g.remove(game, "started")
	g.started = append(g.pruneStarted(g.attached()), game)
	if g.rooms != nil {
		g.rooms.ClosePrivate(game.Name)
	}
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

// attached counts the signed-in users whose game each game is.
func (g *Service) attached() map[*Game]int {
	n := map[*Game]int{}
	for _, u := range g.users.All() {
		if p := service.State(u.Session, g.key); p.Game != nil && p.User == u {
			n[p.Game]++
		}
	}
	return n
}

// pruneStarted drops started games no signed-in user is attached to.
func (g *Service) pruneStarted(attached map[*Game]int) []*Game {
	g.started = slices.DeleteFunc(g.started, func(game *Game) bool { return attached[game] == 0 })
	return g.started
}

// Lobbies lists every game, waiting or started, for the stats document; a
// started game counts its attached players. Call it with Runtime.Mu held.
func (g *Service) Lobbies() []stats.Lobby {
	attached := g.attached()
	var out []stats.Lobby
	for _, game := range slices.Concat(g.games, g.pruneStarted(attached)) {
		set := g.opts.Codec.Stats(game)
		l := stats.Lobby{
			ID: "game-" + strconv.FormatUint(uint64(game.ID), 10), State: stats.Waiting,
			Players: game.Current, MaxPlayers: stats.Int(game.Max),
			GameType: stats.Text(set.GameType), Map: stats.Text(set.Map),
			Attributes: maps.Clone(set.Attributes),
		}
		if l.Attributes == nil {
			l.Attributes = map[string]any{}
		}
		l.Attributes["kind"], l.Attributes["private"] = "game", game.Private
		if game.State == Started {
			l.State, l.StartedAt, l.Players = stats.Playing, stats.Time(game.StartedAt), attached[game]
		}
		out = append(out, l)
	}
	return out
}

// Occupies reports whether u is in a game Lobbies lists.
func (g *Service) Occupies(u *login.User) bool {
	p := service.State(u.Session, g.key)
	return p.Game != nil && p.User == u && (!p.Game.removed || slices.Contains(g.started, p.Game))
}

// GameDataSize is the shortest game data upstream accepts.
const GameDataSize = 256

// localAddrOffset is where game data carries the host's LAN address (24
// bytes), read by upstream RequestUpdateGameData.
const localAddrOffset, localAddrSize = 220, 24

func (g *Service) updateData(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	data := req.Body.UTF8()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	s.Send(realm.Result(req, ReplySuccess))
	u := g.users.User(s)
	if u == nil {
		return service.Keep, nil
	}
	p := g.Player(u)
	game := p.Game
	if game == nil || game.removed || !p.Host || len(data) < GameDataSize {
		s.Log.Debug("game data ignored", "size", len(data))
		return service.Keep, nil
	}
	game.Data = data
	if current, most, text, ok := ParsePlayers(data); ok {
		game.Current, game.Max, game.Description = current, min(max(most, 1), MaxPlayers), text
	}
	local := data[localAddrOffset : localAddrOffset+localAddrSize]
	if i := strings.IndexByte(local, 0); i >= 0 {
		local = local[:i]
	}
	p.LocalAddr = local
	s.Log.Debug("game data updated", "game_id", game.ID, "players", game.Current, "max", game.Max)
	return service.Keep, nil
}

// ParsePlayers reads the " current / max : description" prefix of game data
// (upstream's sscanf format " %hhd / %hhd :%199[^\r\n]").
func ParsePlayers(data string) (current, most int, description string, ok bool) {
	rest := data
	num := func() (int, bool) {
		rest = strings.TrimLeft(rest, " \t\r\n")
		end := 0
		if end < len(rest) && (rest[end] == '-' || rest[end] == '+') {
			end++
		}
		for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
			end++
		}
		n, err := strconv.Atoi(rest[:end])
		rest = rest[end:]
		return int(int8(n)), err == nil
	}
	if current, ok = num(); !ok {
		return 0, 0, "", false
	}
	if rest = strings.TrimLeft(rest, " \t\r\n"); !strings.HasPrefix(rest, "/") {
		return 0, 0, "", false
	}
	rest = rest[1:]
	if most, ok = num(); !ok {
		return 0, 0, "", false
	}
	if rest = strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(rest, ":") {
		description = rest[1:]
		if i := strings.IndexAny(description, "\r\n\x00"); i >= 0 {
			description = description[:i]
		}
		if len(description) > 199 {
			description = description[:199]
		}
	}
	return current, most, description, true
}

// String names a game in logs.
func (game *Game) String() string { return fmt.Sprintf("%d:%s", game.ID, game.Name) }
