// Package titletest runs whole titles as internal/server assembles them, on
// loopback with free ports and the memory store.
package titletest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/app"
	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/server"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
	"github.com/dead-game-entrepreneurs/sol/tests/support/realmtest"
)

// Server is the address every test server binds and advertises.
var Server = netip.MustParseAddr("127.0.0.1")

// Options adjust a test server.
type Options struct {
	// Mode is SOL_<SLUG>_RELAY_MODE for every title ("" for the default).
	Mode string
	// RelayPorts is each title's pool size (default 16).
	RelayPorts int
	Store      storage.Store
}

// Title is one running title.
type Title struct {
	Binding app.Binding
	Runtime *title.Runtime
	// HTTP is the process's health and stats listener, shared by its titles.
	HTTP  netip.AddrPort
	clock *Clock
}

// Lobby is the title's lobby endpoint.
func (t *Title) Lobby() netip.AddrPort {
	return netip.AddrPortFrom(Server, uint16(t.Binding.Info.LobbyPort))
}

// Gateway is the title's first gateway endpoint.
func (t *Title) Gateway() netip.AddrPort {
	return netip.AddrPortFrom(Server, uint16(t.Binding.Info.GatewayPort))
}

// Dial opens a lobby connection from local.
func (t *Title) Dial(tb testing.TB, local string) *realmtest.Client {
	return realmtest.Dial(tb, netip.MustParseAddr(local), t.Lobby(), t.Binding.Info.RequestVersion)
}

// Get fetches path from the HTTP listener and returns the response and its body.
func (t *Title) Get(tb testing.TB, path string) (*http.Response, []byte) {
	tb.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://" + t.HTTP.String() + path)
	require.NoError(tb, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(tb, err)
	return resp, body
}

// Advance moves the title's clock forward.
func (t *Title) Advance(d time.Duration) { t.clock.Advance(d) }

// Clock is a runtime clock tests can move forward.
type Clock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.offset += d
	c.mu.Unlock()
}

// Start runs the definitions until the test ends and returns them by slug.
func Start(t testing.TB, opts Options, defs ...title.Definition) map[string]*Title {
	t.Helper()
	if opts.RelayPorts == 0 {
		opts.RelayPorts = 16
	}
	if opts.Store == nil {
		opts.Store = storage.NewMemory()
	}
	titles, _ := server.Titles(defs...)
	cfg := app.Config{
		AdvertiseIP: Server, BindIP: Server, RelayAdvertiseIP: Server, RelayBindIP: Server,
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")},
		HTTPBind:     Server, LogLevel: slog.LevelDebug,
	}
	used := map[int]bool{}
	cfg.HTTPPort = freeRange(t, 1, used)
	out := map[string]*Title{}
	for _, def := range defs {
		info := def.Info
		info.GatewayPort = freeRange(t, game.GatewayPorts, used)
		info.LobbyPort = freeRange(t, 1, used)
		info.DiscoveryPort = freeRange(t, 1, used)
		first := freeRange(t, opts.RelayPorts, used)
		b := app.Binding{Info: info, RelayMode: opts.Mode, RelayFirst: first, RelayLast: first + opts.RelayPorts - 1}
		cfg.Games = append(cfg.Games, b)
		out[info.Slug] = &Title{Binding: b, HTTP: netip.AddrPortFrom(Server, uint16(cfg.HTTPPort)), clock: &Clock{}}
	}
	level := slog.LevelWarn
	if os.Getenv("SOL_TEST_LOG") != "" {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, server.Options{Config: cfg, Titles: titles, Store: opts.Store, Log: log,
			Ready: func() { close(ready) },
			Runtimes: func(tr *title.Runtime) {
				tt := out[tr.RT.Info.Slug]
				tt.Runtime = tr
				tr.RT.Mu.Lock()
				tr.RT.Now = tt.clock.Now
				tr.RT.Mu.Unlock()
			}})
	}()
	select {
	case <-ready:
	case err := <-done:
		cancel()
		require.FailNow(t, "server did not start", "%v", err)
	case <-time.After(10 * time.Second):
		cancel()
		require.FailNow(t, "server start timed out")
	}
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("server did not stop")
		}
	})
	return out
}

var portMu sync.Mutex
var nextBase = 20000 + (os.Getpid()%400)*100

// freeRange returns the first port of n consecutive ports free for TCP and UDP.
func freeRange(t testing.TB, n int, used map[int]bool) int {
	t.Helper()
	portMu.Lock()
	defer portMu.Unlock()
	for tries := 0; tries < 2000; tries++ {
		base := nextBase
		nextBase += n
		if nextBase > 60000 {
			nextBase = 20000
		}
		if available(base, n, used) {
			for p := base; p < base+n; p++ {
				used[p] = true
			}
			return base
		}
	}
	require.FailNow(t, "no free port range")
	return 0
}

func available(base, n int, used map[int]bool) bool {
	for p := base; p < base+n; p++ {
		if used[p] {
			return false
		}
		addr := netip.AddrPortFrom(Server, uint16(p))
		ln, err := net.Listen("tcp4", addr.String())
		if err != nil {
			return false
		}
		ln.Close()
		pc, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(addr))
		if err != nil {
			return false
		}
		pc.Close()
	}
	return true
}
