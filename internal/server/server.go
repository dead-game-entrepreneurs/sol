// Package server runs the process: one service runtime per enabled title,
// built from its title.Definition, and the loopback HTTP listener (health and
// stats). It binds every listener before serving any of them.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/app"
	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/discovery"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/internal/service/stats"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
)

// SessionTimeout is a connection's idle limit (upstream disconnects a client
// silent for 30 seconds; clients send keep-alives, message 0x24).
const SessionTimeout = 30 * time.Second

// StatsService is this service's name in the stats document.
const StatsService = "sol"

// Options are the process-wide dependencies.
type Options struct {
	Config app.Config
	// Titles are the registered title definitions by slug.
	Titles map[string]title.Definition
	Store  storage.Store
	Log    *slog.Logger
	// Ready, when set, is called once every listener is bound.
	Ready func()
	// Runtimes, when set, receives each assembled title (tests).
	Runtimes func(*title.Runtime)
}

// accessAdapter exposes app.AccessPolicy to services that key by IP string.
type accessAdapter struct {
	p       *app.AccessPolicy
	refused *refusals
}

func (a accessAdapter) AllowAuthentication(ip string) bool {
	addr, err := netip.ParseAddr(ip)
	return err == nil && a.p.AllowAuthentication(addr)
}

func (a accessAdapter) HashSlot(ctx context.Context) (func(), error) { return a.p.AcquireHash(ctx) }

// admit returns one listener's admission, which logs its refusals.
func (a accessAdapter) admit(log *slog.Logger, name string) service.Admit {
	return func(ip string) (func(), bool) {
		addr, err := netip.ParseAddr(ip)
		if err == nil {
			err = a.p.Acquire(addr)
		}
		if err != nil {
			a.refused.warn(log, ip, name, err)
			return nil, false
		}
		return func() { a.p.Release(addr) }, true
	}
}

const (
	refusalInterval = time.Minute
	refusalTable    = 2048
)

// refusals rate-limits refused-connection warnings to one per IP per minute,
// tracking at most 2048 addresses.
type refusals struct {
	mu   sync.Mutex
	last map[string]time.Time
}

func (r *refusals) warn(log *slog.Logger, ip, listener string, reason error) {
	now := time.Now()
	r.mu.Lock()
	if _, seen := r.last[ip]; !seen && len(r.last) >= refusalTable {
		for key, t := range r.last {
			if now.Sub(t) >= refusalInterval {
				delete(r.last, key)
			}
		}
	}
	t, seen := r.last[ip]
	quiet := seen && now.Sub(t) < refusalInterval || !seen && len(r.last) >= refusalTable
	if !quiet {
		r.last[ip] = now
	}
	r.mu.Unlock()
	if !quiet {
		log.Warn("connection refused", "ip", ip, "listener", listener, "reason", reason.Error())
	}
}

type task struct {
	name string
	run  func(context.Context) error
}

type process struct {
	o       Options
	access  accessAdapter
	policy  *app.AccessPolicy
	tasks   []task
	closers []func()
	// titles are the assembled titles in configuration order.
	titles []*title.Runtime
}

func (p *process) listenTCP(log *slog.Logger, name string, addr netip.Addr, port int) (net.Listener, error) {
	ln, err := net.Listen("tcp4", netip.AddrPortFrom(addr, uint16(port)).String())
	if err != nil {
		return nil, fmt.Errorf("%s listener: %w", name, err)
	}
	p.closers = append(p.closers, func() { ln.Close() })
	log.Info("listener bound", "service", name, "proto", "tcp", "address", ln.Addr().String())
	return ln, nil
}

func (p *process) listenUDP(log *slog.Logger, name string, addr netip.Addr, port int) (*net.UDPConn, error) {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(addr, uint16(port))))
	if err != nil {
		return nil, fmt.Errorf("%s listener: %w", name, err)
	}
	p.closers = append(p.closers, func() { conn.Close() })
	log.Info("listener bound", "service", name, "proto", "udp", "address", conn.LocalAddr().String())
	return conn, nil
}

// Run binds every listener, then serves until ctx ends or a service fails.
func Run(ctx context.Context, o Options) error {
	policy := app.NewAccessPolicy(o.Config.AllowedCIDRs)
	p := &process{o: o, policy: policy, access: accessAdapter{policy, &refusals{last: map[string]time.Time{}}}}
	defer func() {
		for i := len(p.closers) - 1; i >= 0; i-- {
			p.closers[i]()
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for _, binding := range o.Config.Games {
		if err := p.title(ctx, binding); err != nil {
			return fmt.Errorf("%s: %w", binding.Info.Slug, err)
		}
	}
	if err := p.health(); err != nil {
		return err
	}
	if o.Ready != nil {
		o.Ready()
	}
	o.Log.Info("server started", "titles", len(o.Config.Games))
	errs := make(chan error, len(p.tasks))
	var wg sync.WaitGroup
	for _, t := range p.tasks {
		wg.Go(func() {
			err := t.run(ctx)
			if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
				o.Log.Error("service failed", "service", t.name, "err", err)
				errs <- fmt.Errorf("%s: %w", t.name, err)
			}
			cancel()
		})
	}
	<-ctx.Done()
	o.Log.Info("server stopping")
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return err
	}
	return ctx.Err()
}

// title builds, assembles and binds one title.
func (p *process) title(ctx context.Context, binding app.Binding) error {
	cfg := p.o.Config
	info := binding.Info
	def, ok := p.o.Titles[info.Slug]
	if !ok {
		return errors.New("no registered definition")
	}
	log := p.o.Log.With("game", info.Slug)
	svcs, err := def.Build(title.Env{Info: info, Store: p.o.Store, Log: log})
	if err != nil {
		return err
	}
	svcs.Login.Rules = info.Rules
	rt := service.NewRuntime(&info, p.o.Store, log)
	rt.Advertise, rt.Access, rt.Timeout = cfg.AdvertiseIP, p.access, SessionTimeout
	tr, err := title.Assemble(rt, svcs)
	if err != nil {
		return err
	}
	if err := p.relay(ctx, log, binding, tr); err != nil {
		return err
	}
	for i, port := range binding.GatewayPorts() {
		ln, err := p.listenTCP(log, "gateway", cfg.BindIP, port)
		if err != nil {
			return err
		}
		admit := p.access.admit(log, "gateway")
		p.tasks = append(p.tasks, task{info.Slug + " gateway " + strconv.Itoa(i), func(ctx context.Context) error {
			return rt.Serve(ctx, ln, service.ListenerGateway, admit)
		}})
	}
	lobby, err := p.listenTCP(log, "lobby", cfg.BindIP, info.LobbyPort)
	if err != nil {
		return err
	}
	disc, err := p.listenUDP(log, "discovery", cfg.BindIP, info.DiscoveryPort)
	if err != nil {
		return err
	}
	admit := p.access.admit(log, "lobby")
	p.tasks = append(p.tasks,
		task{info.Slug + " lobby", func(ctx context.Context) error {
			return rt.Serve(ctx, lobby, service.ListenerLobby, admit)
		}},
		task{info.Slug + " discovery", func(ctx context.Context) error {
			return discovery.Serve(ctx, rt, disc, p.policy.Allowed, tr.Games.Discover)
		}},
	)
	p.titles = append(p.titles, tr)
	if p.o.Runtimes != nil {
		p.o.Runtimes(tr)
	}
	log.Info("title enabled", "title", info.DisplayName, "services", tr.Names(), "advertise", cfg.AdvertiseIP.String(),
		"gateway_ports", strconv.Itoa(info.GatewayPort)+"-"+strconv.Itoa(info.GatewayPort+game.GatewayPorts-1),
		"lobby_port", info.LobbyPort, "discovery_port", info.DiscoveryPort)
	return nil
}

// relay resolves the title's connectivity mode, logs it, and in relay mode
// starts the relay on the title's pool and attaches it to the games service.
func (p *process) relay(ctx context.Context, log *slog.Logger, binding app.Binding, tr *title.Runtime) error {
	cfg := p.o.Config
	mode, err := tr.Services.Connectivity.Mode(binding.Info.Slug, binding.RelayMode)
	if err != nil {
		return err
	}
	pool := strconv.Itoa(binding.RelayFirst) + "-" + strconv.Itoa(binding.RelayLast)
	if mode == relay.ModeDirect {
		log.Warn("relay disabled; players behind NAT may be unable to host or join", "mode", string(mode),
			"relay_ports", pool)
		return nil
	}
	rcfg := relay.Config{Bind: cfg.RelayBindIP, Address: cfg.RelayAdvertiseIP, First: binding.RelayFirst, Last: binding.RelayLast}
	if err := rcfg.Validate(); err != nil {
		return fmt.Errorf("SOL_RELAY_ADVERTISE_IP or the relay pool: %w", err)
	}
	r := relay.New(tr.RT, rcfg, tr.Services.Connectivity.Relay, tr.Games.Discover)
	if err := r.Start(ctx); err != nil {
		return err
	}
	p.closers = append(p.closers, r.Close)
	tr.RT.Mu.Lock()
	tr.Games.AttachRelay(r)
	tr.RT.Mu.Unlock()
	log.Info("connectivity", "mode", string(mode), "relay_address", rcfg.Address.String(),
		"relay_bind", rcfg.Bind.String(), "relay_ports", pool)
	return nil
}

// health serves GET /healthz for the container healthcheck and
// GET /api/v1/stats (docs/stats-api.md), on loopback by default.
func (p *process) health() error {
	cfg := p.o.Config
	ln, err := p.listenTCP(p.o.Log, "health", cfg.HTTPBind, cfg.HTTPPort)
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /api/v1/stats", p.stats)
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	p.tasks = append(p.tasks, task{"health", func(ctx context.Context) error {
		stop := context.AfterFunc(ctx, func() { srv.Close() })
		defer stop()
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return ctx.Err()
	}})
	return nil
}

// stats serves the stats document to loopback clients only, whatever
// SOL_HTTP_BIND is, snapshotting each title under its lock.
func (p *process) stats(w http.ResponseWriter, r *http.Request) {
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err != nil || !peer.Addr().Unmap().IsLoopback() {
		http.NotFound(w, r)
		return
	}
	doc := stats.Document{Schema: stats.Schema, Service: StatsService, GeneratedAt: stats.Timestamp(time.Now()),
		Games: make([]stats.Title, 0, len(p.titles))}
	for _, tr := range p.titles {
		tr.RT.Mu.Lock()
		doc.Games = append(doc.Games, tr.Stats())
		tr.RT.Mu.Unlock()
	}
	body, err := json.Marshal(doc)
	if err != nil {
		p.o.Log.Error("stats encoding failed", "err", err)
		http.Error(w, "stats unavailable", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(body)
	p.o.Log.Debug("stats served", "titles", len(doc.Games))
}

// Healthcheck asks a running server's health listener at addr.
func Healthcheck(addr string, timeout time.Duration) error {
	client := &http.Client{Timeout: timeout}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: %s", resp.Status)
	}
	return nil
}

// Titles indexes definitions by slug and lists their identities in order,
// for app.LoadConfig.
func Titles(defs ...title.Definition) (map[string]title.Definition, []game.Info) {
	bySlug := make(map[string]title.Definition, len(defs))
	infos := make([]game.Info, 0, len(defs))
	for _, d := range defs {
		bySlug[d.Info.Slug] = d
		infos = append(infos, d.Info)
	}
	return bySlug, infos
}
