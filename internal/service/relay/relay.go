// Package relay forwards peer gameplay through a pool of UDP ports so players
// behind home NAT and carrier-grade NAT can host and join without opening
// ports. Each port stands for one player to the other players in its game.
// docs/services/relay.md describes the design and its limits.
package relay

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/service"
)

// Mode is the operator's connectivity choice for a title.
type Mode string

const (
	// ModeRelay relays every player (the default).
	ModeRelay Mode = "relay"
	// ModeAdaptive would try direct first; no title declares the signal it
	// needs, so configuration refuses it.
	ModeAdaptive Mode = "adaptive"
	// ModeDirect turns the relay off: an operator override for LAN testing.
	ModeDirect Mode = "direct"
)

// ParseMode validates a mode name.
func ParseMode(s string) (Mode, error) {
	switch m := Mode(s); m {
	case ModeRelay, ModeAdaptive, ModeDirect:
		return m, nil
	}
	return "", fmt.Errorf("relay mode must be relay, adaptive or direct, not %q", s)
}

// Codec is a title's relay codec: the title records, beyond the endpoint
// fields the games service fills, that name a player's own address.
type Codec interface {
	// GameData returns host-published listing data rewritten so any address
	// it carries for the host names host instead.
	GameData(data string, host netip.AddrPort) string
}

// Peer is a relayed player as a packet rewriter sees it.
type Peer struct {
	// Relay is the player's relay endpoint; Public the endpoint its
	// discovery datagram came from.
	Relay, Public netip.AddrPort
}

// PacketView is what a rewriter knows about one forwarded datagram.
type PacketView struct {
	Sender, Recipient Peer
	// Member finds a player of the sender's game by relay endpoint, public
	// endpoint, or (when only one player has it) public address.
	Member func(netip.AddrPort) (Peer, bool)
}

// PacketRewriter is optional for a Codec whose game datagrams name player
// endpoints. It returns a rewritten copy, or nil to forward the original.
type PacketRewriter interface {
	RewritePacket(packet []byte, view PacketView) []byte
}

// Discoverer handles a discovery datagram that arrived on a relay port and
// reports whether it was one (the games service's Discover).
type Discoverer func(observed netip.AddrPort, datagram []byte, port int) bool

// Limits.
const (
	// MaxPorts bounds a pool.
	MaxPorts = 128
	// MaxDatagram is the largest datagram forwarded.
	MaxDatagram = 2048
	// HoldPackets and HoldTime bound packets held until the receiving
	// player's NAT is open to their source port, or its lease is proved.
	HoldPackets = 8
	HoldTime    = 5 * time.Second
	// IdleTimeout ends a lease whose lobby session is gone after this long
	// without traffic (Champions of Norrath leaves the lobby at game start).
	IdleTimeout = 60 * time.Second
	// ReuseDelay keeps a released port out of use, for stray packets.
	ReuseDelay = 5 * time.Second
	// PacketRate is the per-player limit, in packets per second.
	PacketRate = 600
	sweepEvery = time.Second
)

// ErrCapacity reports a pool with no free port.
var ErrCapacity = errors.New("relay: no free relay port")

// Config is a title's relay pool.
type Config struct {
	// Bind is the sockets' address; Address is advertised to players.
	Bind, Address netip.Addr
	First, Last   int
}

// Validate checks the pool and advertised address.
func (c Config) Validate() error {
	switch {
	case !c.Address.Is4() || c.Address.IsUnspecified() || c.Address.IsMulticast():
		return fmt.Errorf("relay address %s is not a unicast IPv4 address", c.Address)
	case !c.Bind.Is4():
		return fmt.Errorf("relay bind address %s is not IPv4", c.Bind)
	case c.First < 1024 || c.Last > 65535 || c.First >= c.Last || c.Last-c.First+1 > MaxPorts:
		return fmt.Errorf("relay pool %d-%d must be 2 to %d unprivileged ports", c.First, c.Last, MaxPorts)
	}
	return nil
}

type held struct {
	data []byte
	from int
	at   time.Time
}

// lease is one player's relay port.
type lease struct {
	key   uint64
	port  int
	group uint32
	// proved is the endpoint the player's discovery datagram came from.
	proved netip.AddrPort
	// paths are the endpoints the player sent from, by destination port:
	// its NAT admits replies from that port to that endpoint.
	paths    map[int]netip.AddrPort
	held     []held
	attached bool
	active   time.Time
	tokens   float64
	refill   time.Time
	packets  uint64
	dropped  uint64
}

type send struct {
	conn *net.UDPConn
	data []byte
	to   netip.AddrPort
}

// Relay is one title's relay. Its state is guarded by Runtime.Mu.
type Relay struct {
	rt       *service.Runtime
	cfg      Config
	codec    Codec
	discover Discoverer
	log      *slog.Logger
	conns    map[int]*net.UDPConn
	leases   map[uint64]*lease
	byPort   map[int]*lease
	reuse    map[int]time.Time
	wg       sync.WaitGroup
	cancel   context.CancelFunc
	pending  []send
	kick     chan struct{}
}

// New creates a relay; Start binds its pool.
func New(rt *service.Runtime, cfg Config, codec Codec, discover Discoverer) *Relay {
	return &Relay{
		rt: rt, cfg: cfg, codec: codec, discover: discover, log: rt.Log.With("service", "relay"),
		conns: map[int]*net.UDPConn{}, leases: map[uint64]*lease{}, byPort: map[int]*lease{}, reuse: map[int]time.Time{},
		kick: make(chan struct{}, 1),
	}
}

// Start binds every pool port and forwards until ctx ends or Close.
func (r *Relay) Start(ctx context.Context) error {
	for port := r.cfg.First; port <= r.cfg.Last; port++ {
		conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(r.cfg.Bind, uint16(port))))
		if err != nil {
			r.closeConns()
			return fmt.Errorf("relay port %d: %w", port, err)
		}
		r.conns[port] = conn
	}
	ctx, r.cancel = context.WithCancel(ctx)
	for port, conn := range r.conns {
		r.wg.Go(func() { r.receive(ctx, port, conn) })
	}
	r.wg.Go(func() { r.sweepLoop(ctx) })
	context.AfterFunc(ctx, r.closeConns)
	return nil
}

func (r *Relay) closeConns() {
	for _, conn := range r.conns {
		conn.Close()
	}
}

// Close stops forwarding, closes the sockets and forgets every lease.
func (r *Relay) Close() {
	if r.cancel != nil {
		r.cancel()
	}
	r.closeConns()
	r.wg.Wait()
	r.rt.Mu.Lock()
	r.leases, r.byPort = map[uint64]*lease{}, map[int]*lease{}
	r.rt.Mu.Unlock()
}

// endpoint is the advertised endpoint of a lease.
func (r *Relay) endpoint(l *lease) netip.AddrPort {
	return netip.AddrPortFrom(r.cfg.Address, uint16(l.port))
}

// Reserve leases a port for the player key in game group, keeping its port if
// it holds one, and returns the port's advertised endpoint.
func (r *Relay) Reserve(key uint64, group uint32) (netip.AddrPort, error) {
	now := r.rt.Now()
	if l := r.leases[key]; l != nil {
		if l.group != group {
			r.dropHeld(l)
			l.group, l.proved, l.paths = group, netip.AddrPort{}, map[int]netip.AddrPort{}
		}
		l.attached, l.active = true, now
		return r.endpoint(l), nil
	}
	for port := r.cfg.First; port <= r.cfg.Last; port++ {
		if r.byPort[port] != nil || now.Before(r.reuse[port]) {
			continue
		}
		delete(r.reuse, port)
		l := &lease{key: key, port: port, group: group, paths: map[int]netip.AddrPort{}, attached: true,
			active: now, tokens: PacketRate, refill: now}
		r.leases[key], r.byPort[port] = l, l
		r.log.Info("relay lease opened", "relay_port", port, "game_id", group, "leases", len(r.leases))
		return r.endpoint(l), nil
	}
	return netip.AddrPort{}, fmt.Errorf("%w (%d-%d)", ErrCapacity, r.cfg.First, r.cfg.Last)
}

// Endpoint returns the advertised endpoint of key's lease.
func (r *Relay) Endpoint(key uint64) (netip.AddrPort, bool) {
	if l := r.leases[key]; l != nil {
		return r.endpoint(l), true
	}
	return netip.AddrPort{}, false
}

// Observe records the endpoint key's discovery datagram came from, received
// on relay port port (0: the discovery port). It proves the lease.
func (r *Relay) Observe(key uint64, observed netip.AddrPort, port int) {
	l := r.leases[key]
	if l == nil {
		return
	}
	first := !l.proved.IsValid()
	l.proved, l.active = observed, r.rt.Now()
	if port != 0 && port != l.port {
		l.paths[port] = observed
	}
	if first {
		r.log.Info("relay lease confirmed", "relay_port", l.port, "game_id", l.group, "observed", observed.String())
		if observed.Addr() == r.cfg.Address {
			// Clients that compare peer IPs with their own then bypass the relay.
			r.log.Warn("player shares the relay address; give the relay its own (SOL_RELAY_ADVERTISE_IP)",
				"relay_port", l.port, "observed", observed.String())
		}
	}
	r.flushTo(l, false)
}

// Release ends key's lease at once.
func (r *Relay) Release(key uint64, reason string) {
	if l := r.leases[key]; l != nil {
		r.release(l, reason)
	}
}

// Detach marks key's lobby session gone: an unproved lease ends, a proved one
// keeps forwarding until IdleTimeout passes without traffic.
func (r *Relay) Detach(key uint64) {
	l := r.leases[key]
	if l == nil {
		return
	}
	if !l.proved.IsValid() {
		r.release(l, "unconfirmed")
		return
	}
	l.attached = false
	r.log.Info("relay lease detached", "relay_port", l.port, "game_id", l.group)
}

// GameData applies the title codec to listing data.
func (r *Relay) GameData(data string, host netip.AddrPort) string {
	return r.codec.GameData(data, host)
}

func (r *Relay) release(l *lease, reason string) {
	delete(r.leases, l.key)
	delete(r.byPort, l.port)
	r.reuse[l.port] = r.rt.Now().Add(ReuseDelay)
	r.log.Info("relay lease released", "relay_port", l.port, "game_id", l.group, "reason", reason,
		"packets", l.packets, "dropped", l.dropped)
}

func (r *Relay) dropHeld(l *lease) {
	if len(l.held) > 0 {
		r.log.Debug("relay held packets dropped", "relay_port", l.port, "count", len(l.held))
		l.held = nil
	}
}

func (r *Relay) receive(ctx context.Context, port int, conn *net.UDPConn) {
	buf := make([]byte, MaxDatagram+1)
	for {
		n, src, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		src = netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
		data := append([]byte(nil), buf[:n]...)
		r.rt.Mu.Lock()
		r.handle(port, src, data)
		out := r.pending
		r.pending = nil
		r.rt.Mu.Unlock()
		r.deliver(out)
	}
}

func (r *Relay) deliver(out []send) {
	for _, s := range out {
		if _, err := s.conn.WriteToUDPAddrPort(s.data, s.to); err != nil {
			r.log.Debug("relay send failed", "to", s.to.String(), "err", err)
		}
	}
}

func (r *Relay) drop(port int, src netip.AddrPort, reason string) {
	r.log.Debug("relay packet dropped", "relay_port", port, "from", src.String(), "reason", reason)
}

// handle forwards one datagram that arrived on port from src.
func (r *Relay) handle(port int, src netip.AddrPort, data []byte) {
	if len(data) > MaxDatagram {
		r.drop(port, src, "too-large")
		return
	}
	if r.discover != nil && r.discover(src, data, port) {
		return
	}
	dest := r.byPort[port]
	if dest == nil {
		r.drop(port, src, "no-lease")
		return
	}
	sender, reason := r.sender(dest, port, src)
	if sender == nil {
		dest.dropped++
		r.drop(port, src, reason)
		return
	}
	now := r.rt.Now()
	if !sender.allow(now) {
		sender.dropped++
		r.drop(port, src, "rate-limit")
		return
	}
	sender.paths[port], sender.active = src, now
	sender.packets++
	// The sender's NAT now admits packets from port: release what waited.
	r.flushTo(sender, false)
	if rw, ok := r.codec.(PacketRewriter); ok {
		if out := rw.RewritePacket(data, r.packetView(sender, dest)); out != nil {
			r.log.Debug("relay packet rewritten", "relay_port", dest.port, "from_port", sender.port)
			data = out
		}
	}
	r.forward(sender, dest, data, now)
}

func (r *Relay) peer(l *lease) Peer { return Peer{Relay: r.endpoint(l), Public: l.proved} }

func (r *Relay) packetView(sender, dest *lease) PacketView {
	return PacketView{Sender: r.peer(sender), Recipient: r.peer(dest), Member: func(ep netip.AddrPort) (Peer, bool) {
		var byAddr []*lease
		for _, l := range r.leases {
			if l.group != sender.group || !l.proved.IsValid() {
				continue
			}
			if r.endpoint(l) == ep || l.proved == ep {
				return r.peer(l), true
			}
			if l.proved.Addr() == ep.Addr() {
				byAddr = append(byAddr, l)
			}
		}
		if len(byAddr) == 1 {
			return r.peer(byAddr[0]), true
		}
		return Peer{}, false
	}}
}

// sender finds dest's game peer that src belongs to: by proved endpoint or
// used path, else by address when only one peer has it (docs/services/relay.md).
func (r *Relay) sender(dest *lease, port int, src netip.AddrPort) (*lease, string) {
	var byAddr []*lease
	for _, l := range r.leases {
		if l == dest || l.group != dest.group || !l.proved.IsValid() {
			continue
		}
		if l.proved == src {
			return l, ""
		}
		for _, ep := range l.paths {
			if ep == src {
				return l, ""
			}
		}
		if l.proved.Addr() == src.Addr() {
			byAddr = append(byAddr, l)
		}
	}
	switch len(byAddr) {
	case 0:
		return nil, "unknown-source"
	case 1:
		r.log.Debug("relay path learned", "relay_port", byAddr[0].port, "to_port", port, "from", src.String())
		return byAddr[0], ""
	}
	return nil, "ambiguous-source"
}

func (l *lease) allow(now time.Time) bool {
	l.tokens = min(PacketRate, l.tokens+now.Sub(l.refill).Seconds()*PacketRate)
	l.refill = now
	if l.tokens < 1 {
		return false
	}
	l.tokens--
	return true
}

// forward sends data from sender's port to dest, holding it while dest is
// unproved or its NAT has not yet been opened to sender's port.
func (r *Relay) forward(sender, dest *lease, data []byte, now time.Time) {
	to, open := dest.paths[sender.port]
	if !open {
		to = dest.proved
	}
	if !to.IsValid() || !open {
		if len(dest.held) >= HoldPackets {
			dest.held = dest.held[1:]
			dest.dropped++
		}
		dest.held = append(dest.held, held{data, sender.port, now})
		r.log.Debug("relay packet held", "relay_port", dest.port, "from_port", sender.port)
		return
	}
	r.queue(sender.port, data, to)
	dest.active = now
	if sender.packets <= 20 || sender.packets%500 == 0 {
		r.log.Debug("relay packet forwarded", "from_port", sender.port, "relay_port", dest.port,
			"to", to.String(), "bytes", len(data), "sender_packets", sender.packets)
	}
}

// queue adds a datagram to send once Runtime.Mu is released; the sweep loop
// delivers what callers outside the receive loop queue.
func (r *Relay) queue(from int, data []byte, to netip.AddrPort) {
	if conn := r.conns[from]; conn != nil {
		r.pending = append(r.pending, send{conn, data, to})
		select {
		case r.kick <- struct{}{}:
		default:
		}
	}
}

// flushTo sends l's held packets whose path is open now; expired ones go to
// the proved endpoint, or are dropped when the lease is still unproved.
func (r *Relay) flushTo(l *lease, expire bool) {
	if len(l.held) == 0 {
		return
	}
	now := r.rt.Now()
	kept := l.held[:0]
	for _, h := range l.held {
		to, open := l.paths[h.from]
		late := now.Sub(h.at) >= HoldTime
		switch {
		case open:
			r.queue(h.from, h.data, to)
		case late && l.proved.IsValid():
			r.queue(h.from, h.data, l.proved)
		case late:
			l.dropped++
		case r.byPort[h.from] == nil:
			l.dropped++
		default:
			kept = append(kept, h)
		}
	}
	if n := len(l.held) - len(kept); n > 0 {
		r.log.Debug("relay held packets flushed", "relay_port", l.port, "count", n, "expired", expire)
	}
	l.held = kept
}

func (r *Relay) sweepLoop(ctx context.Context) {
	t := time.NewTicker(sweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.Tick()
		case <-r.kick:
			r.rt.Mu.Lock()
			out := r.pending
			r.pending = nil
			r.rt.Mu.Unlock()
			r.deliver(out)
		}
	}
}

// Tick expires held packets and idle detached leases and sends what that
// releases; the sweep loop calls it every second.
func (r *Relay) Tick() {
	r.rt.Mu.Lock()
	r.sweep()
	out := r.pending
	r.pending = nil
	r.rt.Mu.Unlock()
	r.deliver(out)
}

func (r *Relay) sweep() {
	now := r.rt.Now()
	for _, l := range r.leases {
		r.flushTo(l, true)
		if !l.attached && now.Sub(l.active) >= IdleTimeout {
			r.release(l, "idle")
		}
	}
	for port, until := range r.reuse {
		if !now.Before(until) {
			delete(r.reuse, port)
		}
	}
}
