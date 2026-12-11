// Package game holds what every title shares regardless of the services it
// composes: its identity (Info) and its default ports. Behavior lives in
// internal/service/<name>; titles compose services in internal/games/<slug>.
package game

import (
	"errors"
	"fmt"
)

// ErrUnsupported marks an operation a title has not implemented or verified.
var ErrUnsupported = errors.New("unsupported operation")

// Unsupported returns an ErrUnsupported error naming the title and operation.
func Unsupported(slug, what string) error {
	return fmt.Errorf("%s %s: %w", slug, what, ErrUnsupported)
}

// GatewayPorts is the number of consecutive gateway listeners a client may
// try (upstream LobbyServer::Start opens eight per title).
const GatewayPorts = 8

// Info is a title's identity: what configuration and logs need to know
// before any service is built.
type Info struct {
	// Slug names the title in configuration (SOL_<SLUG>_*) and logs;
	// DisplayName and Platform are as the README lists them.
	Slug, DisplayName, Platform string
	// RequestVersion is the version field the title's requests carry.
	RequestVersion uint32
	// GatewayPort is the first of GatewayPorts TCP gateway listeners; the
	// client dials these, so they are fixed by the disc (docs/ports.md).
	GatewayPort int
	// LobbyPort (TCP) and DiscoveryPort (UDP) are advertised to the client.
	LobbyPort, DiscoveryPort int
	// RelayPool is the default first and last UDP port of the relay pool.
	RelayPool [2]int
	// Rules is the text the rules screen shows; SOL_<SLUG>_RULES replaces it.
	Rules string
}
