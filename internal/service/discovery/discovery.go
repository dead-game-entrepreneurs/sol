// Package discovery is the realm's UDP discovery listener: a client sends its
// session ID from its game socket so the server learns that socket's public
// endpoint. docs/services/discovery.md describes it.
package discovery

import (
	"context"
	"errors"
	"net"
	"net/netip"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
)

// Target handles a discovery datagram (the games service's Discover).
type Target func(observed netip.AddrPort, datagram []byte, relayPort int) bool

// Allowed reports whether an address may use the listener.
type Allowed func(netip.Addr) bool

// Serve reads datagrams until ctx ends, handing each to target with the
// runtime's lock held.
func Serve(ctx context.Context, rt *service.Runtime, conn *net.UDPConn, allowed Allowed, target Target) error {
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	buf := make([]byte, 512)
	for {
		n, src, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return ctx.Err()
			}
			continue
		}
		src = netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
		if allowed != nil && !allowed(src.Addr()) {
			continue
		}
		if n < realm.DiscoverySize {
			rt.Log.Debug("discovery datagram ignored", "from", src.String(), "size", n)
			continue
		}
		rt.Mu.Lock()
		ok := target(src, buf[:n], 0)
		rt.Mu.Unlock()
		if !ok {
			rt.Log.Debug("discovery datagram unknown", "from", src.String())
		}
	}
}
