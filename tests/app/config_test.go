package app_test

import (
	"log/slog"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/app"
	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
)

var titles = []game.Info{norrath.Info, arms.Info}

func env(extra map[string]string) func(string) (string, bool) {
	base := map[string]string{
		"SOL_ADVERTISE_IP": "192.0.2.10",
		"SOL_DATABASE_URL": "postgres://sol@127.0.0.1/sol",
	}
	for k, v := range extra {
		base[k] = v
	}
	return func(name string) (string, bool) {
		v, ok := base[name]
		return v, ok
	}
}

func TestDefaults(t *testing.T) {
	c, err := app.LoadConfig(env(nil), titles)
	require.NoError(t, err)
	require.Equal(t, netip.MustParseAddr("192.0.2.10"), c.RelayAdvertiseIP)
	require.Equal(t, netip.MustParseAddr("0.0.0.0"), c.BindIP)
	require.Equal(t, slog.LevelInfo, c.LogLevel)
	require.Equal(t, 18090, c.HTTPPort)
	require.Len(t, c.Games, 2)
	n := c.Games[0]
	require.Equal(t, "norrath", n.Info.Slug)
	require.Equal(t, []int{40800, 40801, 40802, 40803, 40804, 40805, 40806, 40807}, n.GatewayPorts())
	require.Equal(t, 40900, n.Info.LobbyPort)
	require.Equal(t, 40901, n.Info.DiscoveryPort)
	require.Equal(t, 41000, n.RelayFirst)
	require.Equal(t, 41099, n.RelayLast)
	require.Equal(t, "", n.RelayMode, "unset: the title default (forced relay)")
	require.Equal(t, 41100, c.Games[1].RelayFirst)
}

func TestOverrides(t *testing.T) {
	c, err := app.LoadConfig(env(map[string]string{
		"SOL_GAMES":                 "arms",
		"SOL_ARMS_RELAY_MODE":       "direct",
		"SOL_ARMS_LOBBY_PORT":       "41910",
		"SOL_ARMS_RULES":            `Line one\nLine two`,
		"SOL_RELAY_ADVERTISE_IP":    "198.51.100.7",
		"SOL_ARMS_RELAY_FIRST_PORT": "42000",
		"SOL_ARMS_RELAY_LAST_PORT":  "42001",
	}), titles)
	require.NoError(t, err)
	require.Len(t, c.Games, 1)
	b := c.Games[0]
	require.Equal(t, "direct", b.RelayMode)
	require.Equal(t, 41910, b.Info.LobbyPort)
	require.Equal(t, "Line one\nLine two", b.Info.Rules)
	require.Equal(t, netip.MustParseAddr("198.51.100.7"), c.RelayAdvertiseIP)
	require.Equal(t, []int{42000, 42001}, b.RelayPorts())
}

func TestRejects(t *testing.T) {
	for name, extra := range map[string]map[string]string{
		"unknown game":       {"SOL_GAMES": "xiii"},
		"bad mode":           {"SOL_NORRATH_RELAY_MODE": "sometimes"},
		"overlapping ports":  {"SOL_ARMS_LOBBY_PORT": "40900"},
		"pool overlap":       {"SOL_ARMS_RELAY_FIRST_PORT": "41050", "SOL_ARMS_RELAY_LAST_PORT": "41060"},
		"pool too large":     {"SOL_NORRATH_RELAY_LAST_PORT": "41500"},
		"gateway over lobby": {"SOL_NORRATH_GATEWAY_PORT": "40895"},
		"wildcard advertise": {"SOL_ADVERTISE_IP": "0.0.0.0"},
		"bad log level":      {"SOL_LOG_LEVEL": "loud"},
		"bad network":        {"SOL_ALLOWED_CIDRS": "192.0.2.1/24"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := app.LoadConfig(env(extra), titles)
			require.Error(t, err)
		})
	}
	_, err := app.LoadConfig(func(string) (string, bool) { return "", false }, titles)
	require.ErrorContains(t, err, "SOL_ADVERTISE_IP")
}
