// Package arms is Champions: Return to Arms (PS2): its identity, composition and
// wire formats. docs/games/arms/ has the protocol notes and relay assessment.
package arms

import (
	"net/netip"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service/characters"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
	"github.com/dead-game-entrepreneurs/sol/internal/service/gateway"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/service/rooms"
	"github.com/dead-game-entrepreneurs/sol/internal/service/social"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
)

// Info is the title's identity and default ports (docs/ports.md).
var Info = game.Info{
	Slug:           "arms",
	DisplayName:    "Champions: Return to Arms",
	Platform:       "PS2",
	RequestVersion: 6,
	GatewayPort:    40810,
	LobbyPort:      22010,
	DiscoveryPort:  22011,
	RelayPool:      [2]int{22200, 22299},
	Rules: "Welcome to Sol, a revival server for Champions: Return to Arms.\n\n" +
		"Network support is a work in progress\nand can not guarantee stability.\n\n" +
		"[IMPORTANT]:\nOnline character saves may be unstable.\nUse them at your own risk.\n",
}

// PublicRooms are the lobby's fixed chat rooms.
var PublicRooms = []string{"Sol", "Adventurous", "Courageous", "Champion", "Legendary", "Epic"}

// CharacterSize is a character blob's decompressed size (upstream
// CHARACTER_DATA_SIZE).
const CharacterSize = 19504

// Definition registers the title.
func Definition() title.Definition {
	return title.Definition{Info: Info, Build: func(title.Env) (title.Services, error) {
		return title.Services{
			Gateway: gateway.Options{AddressForm: realm.Counted},
			Login:   login.Options{Accounts: true, CreateAccounts: true},
			Social:  &social.Options{Lists: true},
			Rooms:   &rooms.Options{Public: PublicRooms},
			Games: games.Options{
				Codec: Codec{},
				IDs: games.IDs{CreatePublic: 0x54, CreatePrivate: 0x56, GetGame: 0x57, Match: 0x55,
					Discovery: 0x66, Cancel: 0x60, JoinSuccess: 0x5F, Acknowledge: []uint16{0x05}},
				JoinReplies:      games.JoinReplies{NoUser: 1, NotFound: 2},
				CancelLeavesRoom: true,
				MatchNeedsLogin:  true,
			},
			Characters:   &characters.Options{DataSize: CharacterSize},
			Connectivity: title.Connectivity{Relay: RelayCodec{}},
		}, nil
	}}
}

// Codec is the title's game wire formats.
type Codec struct{}

func (Codec) Form() realm.StringForm { return realm.Counted }

// DecodeCreate reads 0x56 (name, LAN endpoint) or 0x54 (four unknown
// fields, "d,m,k,s,n|name", two unknown fields, LAN endpoint).
func (Codec) DecodeCreate(r *realm.Reader, private bool) (games.Create, error) {
	if private {
		c := games.Create{Name: r.UTF16()}
		c.LocalAddr, c.LocalPort = r.UTF16(), r.U32()
		return c, r.Err()
	}
	r.U16()
	r.U32()
	r.U32()
	r.U32()
	info := r.UTF16()
	r.U32()
	r.U32()
	c := games.Create{Data: info, Info: info}
	c.LocalAddr, c.LocalPort = r.UTF16(), r.U32()
	c.Name, c.Attributes = ParseGameInfo(info)
	return c, r.Err()
}

// ParseGameInfo splits "difficulty,mode,kills,mission,save|name"; the
// attributes stay zero when the numbers do not parse.
func ParseGameInfo(info string) (name string, attributes [5]int8) {
	name, wide, _ := parseGameInfo(info)
	for i, n := range wide {
		attributes[i] = int8(n)
	}
	return name, attributes
}

// parseGameInfo keeps the numbers at full width, as the stats report them raw.
func parseGameInfo(info string) (name string, attributes [5]int, ok bool) {
	numbers, name, found := strings.Cut(info, "|")
	if !found {
		return "", attributes, false
	}
	fields := strings.Split(numbers, ",")
	if len(fields) < len(attributes) {
		return name, attributes, false
	}
	var parsed [5]int
	for i := range parsed {
		n, err := strconv.Atoi(strings.TrimSpace(fields[i]))
		if err != nil {
			return name, attributes, false
		}
		parsed[i] = n
	}
	return name, parsed, true
}

// Game info attributes in order, named as upstream's GameSession stores them.
const (
	attrDifficulty = iota
	attrMode
	attrArenaKills
	attrMission
	attrNetworkSave
)

// Stats gives a public game's raw attributes; what their values mean in game
// is not known (docs/games/arms/network.md#stats).
func (Codec) Stats(g *games.Game) games.Settings {
	_, a, ok := parseGameInfo(g.Info)
	if g.Private || !ok {
		return games.Settings{}
	}
	return games.Settings{
		GameType: "mode " + strconv.Itoa(a[attrMode]),
		Map:      "mission " + strconv.Itoa(a[attrMission]),
		Attributes: map[string]any{
			"difficulty":       a[attrDifficulty],
			"arena_kill_count": a[attrArenaKills],
			"network_save":     a[attrNetworkSave],
		},
	}
}

func (Codec) DecodeJoin(r *realm.Reader) (uint32, string, uint32, error) {
	id := r.U32()
	local, port := r.UTF16(), r.U32()
	return id, local, port, r.Err()
}

func addr(ep netip.AddrPort) string {
	if !ep.IsValid() {
		return ""
	}
	return ep.Addr().String()
}

// EncodeGetGame writes upstream's placeholder string, the game ID and the
// host's public and LAN addresses, both with its public port.
func (Codec) EncodeGetGame(w *realm.Writer, g *games.Game, host games.View) {
	w.UTF16("Test")
	w.U32(g.ID)
	w.UTF16(addr(host.External))
	w.U32(uint32(host.External.Port()))
	w.UTF16(host.LocalAddr)
	w.U32(uint32(host.External.Port()))
}

// EncodeMatch writes the parallel lists of upstream ResultMatchGame_RTA,
// including its unknown fourth list (a count and a single zero).
func (Codec) EncodeMatch(w *realm.Writer, list []games.Listing) {
	n := uint32(len(list))
	w.U32(n)
	for _, l := range list {
		w.UTF16(l.Data)
	}
	w.U32(n)
	for range list {
		w.UTF16("") // player count text: upstream never fills it
	}
	w.U32(n)
	for _, l := range list {
		w.U32(l.Game.ID)
	}
	w.U32(n)
	w.U32(0)
	w.U32(n)
	for _, l := range list {
		w.UTF16(l.Host.LocalAddr)
	}
	w.U32(n)
	for _, l := range list {
		w.U32(l.Host.LocalPort)
	}
	w.U32(n)
	for _, l := range list {
		w.UTF16(addr(l.Host.External))
	}
	w.U32(n)
	for _, l := range list {
		w.U32(uint32(l.Host.External.Port()))
	}
}

// RequestConnect is 0x65: the joiner's LAN and public endpoints.
func (Codec) RequestConnect(joiner games.View) *realm.Writer {
	w := realm.Notify(0x65)
	w.UTF8(joiner.LocalAddr)
	w.U32(joiner.LocalPort)
	w.UTF8(addr(joiner.External))
	w.U32(uint32(joiner.External.Port()))
	return w
}

// RelayCodec: Return to Arms game info names no address, so nothing beyond
// the endpoint fields needs rewriting.
type RelayCodec struct{}

func (RelayCodec) GameData(data string, _ netip.AddrPort) string { return data }
