// Package app holds the process-wide pieces: configuration from SOL_*
// environment variables, connection access limits and JSON logging.
package app

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
)

// MaxRelayPorts is relay.MaxPorts.
const MaxRelayPorts = 128

// maxRules bounds SOL_<SLUG>_RULES, in characters.
const maxRules = 1024

// Binding is an enabled title and its ports.
type Binding struct {
	// Info is the title's identity with the configured ports and rules.
	Info game.Info
	// RelayMode is SOL_<SLUG>_RELAY_MODE: relay, adaptive, direct or ""
	// when unset (title.Connectivity.Mode decides).
	RelayMode string
	// RelayFirst and RelayLast are the relay pool.
	RelayFirst, RelayLast int
}

// GatewayPorts lists the title's gateway listener ports.
func (b Binding) GatewayPorts() []int {
	ports := make([]int, game.GatewayPorts)
	for i := range ports {
		ports[i] = b.Info.GatewayPort + i
	}
	return ports
}

// RelayPorts lists the relay pool's ports.
func (b Binding) RelayPorts() []int {
	var ports []int
	for port := b.RelayFirst; b.RelayFirst != 0 && port <= b.RelayLast; port++ {
		ports = append(ports, port)
	}
	return ports
}

// Config is the validated service configuration.
type Config struct {
	AdvertiseIP netip.Addr
	// BindIP is the game listeners' address (SOL_BIND_IP).
	BindIP netip.Addr
	// RelayAdvertiseIP is the address relayed players send to; RelayBindIP
	// the relay sockets' address.
	RelayAdvertiseIP, RelayBindIP netip.Addr
	// AllowedCIDRs limit connections and discovery datagrams.
	AllowedCIDRs []netip.Prefix
	// Games are the enabled titles in SOL_GAMES order.
	Games []Binding
	// HTTPBind and HTTPPort are the health listener's address.
	HTTPBind    netip.Addr
	HTTPPort    int
	DatabaseURL string
	LogLevel    slog.Level
}

// LoadConfig reads and validates the configuration; SOL_GAMES selects among
// titles by slug. A nil getenv reads the process environment.
func LoadConfig(getenv func(string) (string, bool), titles []game.Info) (Config, error) {
	if getenv == nil {
		getenv = os.LookupEnv
	}
	lookup := lookupIn(getenv)
	truthy := func(name string) string {
		v, _ := getenv(name)
		return v
	}
	c := Config{}
	advertise, ok := getenv("SOL_ADVERTISE_IP")
	if !ok {
		return c, errors.New("SOL_ADVERTISE_IP is required")
	}
	var err error
	if c.AdvertiseIP, err = parseIPv4("SOL_ADVERTISE_IP", advertise); err != nil {
		return c, err
	}
	if c.AdvertiseIP.IsUnspecified() {
		return c, errors.New("SOL_ADVERTISE_IP cannot be a wildcard address")
	}
	if c.AllowedCIDRs, err = ParseNetworks(lookup("SOL_ALLOWED_CIDRS", "0.0.0.0/0")); err != nil {
		return c, fmt.Errorf("SOL_ALLOWED_CIDRS: %w", err)
	}
	if c.BindIP, err = parseIPv4("SOL_BIND_IP", lookup("SOL_BIND_IP", "0.0.0.0")); err != nil {
		return c, err
	}
	if c.RelayBindIP, err = parseIPv4("SOL_RELAY_BIND_IP", lookup("SOL_RELAY_BIND_IP", c.BindIP.String())); err != nil {
		return c, err
	}
	if c.RelayAdvertiseIP, err = parseIPv4("SOL_RELAY_ADVERTISE_IP",
		lookup("SOL_RELAY_ADVERTISE_IP", c.AdvertiseIP.String())); err != nil {
		return c, err
	}
	if c.HTTPBind, c.HTTPPort, err = HTTPEndpoint(getenv); err != nil {
		return c, err
	}
	if c.Games, err = bindings(lookup, truthy, titles); err != nil {
		return c, err
	}
	if err := c.checkPorts(); err != nil {
		return c, err
	}
	if c.DatabaseURL = truthy("SOL_DATABASE_URL"); c.DatabaseURL == "" {
		return c, errors.New("SOL_DATABASE_URL is required")
	}
	switch level := lookup("SOL_LOG_LEVEL", "info"); strings.ToLower(level) {
	case "debug":
		c.LogLevel = slog.LevelDebug
	case "info":
		c.LogLevel = slog.LevelInfo
	case "warn":
		c.LogLevel = slog.LevelWarn
	case "error":
		c.LogLevel = slog.LevelError
	default:
		return c, fmt.Errorf("SOL_LOG_LEVEL must be debug, info, warn or error, not %q", level)
	}
	return c, nil
}

// HTTPEndpoint reads the health listener's SOL_HTTP_BIND and SOL_HTTP_PORT
// as LoadConfig does, without the rest of the configuration.
func HTTPEndpoint(getenv func(string) (string, bool)) (netip.Addr, int, error) {
	lookup := lookupIn(getenv)
	bind, err := parseIPv4("SOL_HTTP_BIND", lookup("SOL_HTTP_BIND", "127.0.0.1"))
	if err != nil {
		return netip.Addr{}, 0, err
	}
	port, err := parsePort(lookup, "SOL_HTTP_PORT", 18090)
	if err != nil {
		return netip.Addr{}, 0, err
	}
	return bind, port, nil
}

// lookupIn returns the value, or def when unset (a set but empty value is
// used as is).
func lookupIn(getenv func(string) (string, bool)) func(name, def string) string {
	return func(name, def string) string {
		if v, ok := getenv(name); ok {
			return v
		}
		return def
	}
}

func bindings(lookup func(name, def string) string, truthy func(string) string, titles []game.Info) ([]Binding, error) {
	known := make(map[string]game.Info, len(titles))
	var all []string
	for _, info := range titles {
		known[info.Slug] = info
		all = append(all, info.Slug)
	}
	selected := truthy("SOL_GAMES")
	if selected == "" {
		selected = strings.Join(all, ",")
	}
	var result []Binding
	var slugs []string
	for _, s := range strings.Split(selected, ",") {
		s = strings.TrimSpace(s)
		info, ok := known[s]
		if !ok {
			return nil, fmt.Errorf("SOL_GAMES: unknown game slug %q", s)
		}
		if slices.Contains(slugs, s) {
			return nil, fmt.Errorf("SOL_GAMES: %q is listed twice", s)
		}
		slugs = append(slugs, s)
		prefix := "SOL_" + strings.ToUpper(s) + "_"
		b := Binding{Info: info}
		var err error
		if b.Info.GatewayPort, err = parsePort(lookup, prefix+"GATEWAY_PORT", info.GatewayPort); err != nil {
			return nil, err
		}
		if b.Info.GatewayPort+game.GatewayPorts-1 > 65535 {
			return nil, fmt.Errorf("%sGATEWAY_PORT %d leaves no room for %d gateway ports", prefix,
				b.Info.GatewayPort, game.GatewayPorts)
		}
		if b.Info.LobbyPort, err = parsePort(lookup, prefix+"LOBBY_PORT", info.LobbyPort); err != nil {
			return nil, err
		}
		if b.Info.DiscoveryPort, err = parsePort(lookup, prefix+"DISCOVERY_PORT", info.DiscoveryPort); err != nil {
			return nil, err
		}
		if mode := truthy(prefix + "RELAY_MODE"); mode != "" {
			if mode != "adaptive" && mode != "relay" && mode != "direct" {
				return nil, fmt.Errorf("%sRELAY_MODE must be relay, adaptive or direct, not %q", prefix, mode)
			}
			b.RelayMode = mode
		}
		if b.RelayFirst, err = parsePort(lookup, prefix+"RELAY_FIRST_PORT", info.RelayPool[0]); err != nil {
			return nil, err
		}
		if b.RelayLast, err = parsePort(lookup, prefix+"RELAY_LAST_PORT", info.RelayPool[1]); err != nil {
			return nil, err
		}
		if b.RelayFirst < 1024 || b.RelayFirst >= b.RelayLast || b.RelayLast-b.RelayFirst+1 > MaxRelayPorts {
			return nil, fmt.Errorf("%sRELAY_FIRST_PORT and %sRELAY_LAST_PORT must name 2 to %d unprivileged ports, not %d-%d",
				prefix, prefix, MaxRelayPorts, b.RelayFirst, b.RelayLast)
		}
		if rules := truthy(prefix + "RULES"); rules != "" {
			if len([]rune(rules)) > maxRules || strings.ContainsFunc(rules, func(r rune) bool { return r < ' ' && r != '\n' }) {
				return nil, fmt.Errorf("%sRULES must be at most %d printable characters (\\n allowed)", prefix, maxRules)
			}
			b.Info.Rules = strings.ReplaceAll(rules, `\n`, "\n")
		}
		result = append(result, b)
	}
	return result, nil
}

// checkPorts rejects any two listeners sharing a port number (TCP and UDP
// alike, to keep the layout unambiguous) and pools overlapping anything.
func (c *Config) checkPorts() error {
	owner := map[int]string{c.HTTPPort: "SOL_HTTP_PORT"}
	claim := func(port int, name string) error {
		if other, ok := owner[port]; ok {
			return fmt.Errorf("%s %d is also %s", name, port, other)
		}
		owner[port] = name
		return nil
	}
	for _, b := range c.Games {
		prefix := "SOL_" + strings.ToUpper(b.Info.Slug) + "_"
		for _, port := range b.GatewayPorts() {
			if err := claim(port, prefix+"GATEWAY_PORT range"); err != nil {
				return err
			}
		}
		if err := claim(b.Info.LobbyPort, prefix+"LOBBY_PORT"); err != nil {
			return err
		}
		if err := claim(b.Info.DiscoveryPort, prefix+"DISCOVERY_PORT"); err != nil {
			return err
		}
	}
	for _, b := range c.Games {
		name := "SOL_" + strings.ToUpper(b.Info.Slug) + "_RELAY pool"
		for _, port := range b.RelayPorts() {
			if err := claim(port, name); err != nil {
				return err
			}
		}
	}
	return nil
}

func parseIPv4(name, value string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(value)
	if err != nil || !addr.Is4() {
		return netip.Addr{}, fmt.Errorf("%s must be an IPv4 address, not %q", name, value)
	}
	return addr, nil
}

func parsePort(lookup func(name, def string) string, name string, def int) (int, error) {
	value := lookup(name, strconv.Itoa(def))
	port, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("%s must be a port number from 1 to 65535, not %q", name, value)
	}
	return port, nil
}

// ParseNetworks parses comma-separated IPv4 CIDRs; an address alone is a /32.
// At least one network is required.
func ParseNetworks(value string) ([]netip.Prefix, error) {
	var result []netip.Prefix
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if !strings.Contains(item, "/") {
			item += "/32"
		}
		prefix, err := netip.ParsePrefix(item)
		if err != nil || !prefix.Addr().Is4() {
			return nil, fmt.Errorf("%q is not an IPv4 network", item)
		}
		if prefix.Masked() != prefix {
			return nil, fmt.Errorf("%q has host bits set", item)
		}
		result = append(result, prefix)
	}
	if len(result) == 0 {
		return nil, errors.New("at least one allowed IPv4 CIDR is required")
	}
	return result, nil
}
