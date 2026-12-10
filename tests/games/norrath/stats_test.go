package norrath_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
)

// Only a game info of exactly "name [stage]" gives a map, so text a player
// typed in brackets never becomes one (docs/games/norrath/network.md#stats).
func TestStatsMapIsTheStage(t *testing.T) {
	for info, want := range map[string]string{
		"Wanderers [Kelethin]":   "Kelethin",
		"[Brom] trip [Kelethin]": "",
		"Wanderers [Brom] home":  "",
		"Wanderers":              "",
	} {
		got := norrath.Codec{}.Stats(&games.Game{Info: info})
		require.Equal(t, games.Settings{Map: want}, got, info)
	}
	private := norrath.Codec{}.Stats(&games.Game{Info: "Wanderers [Kelethin]", Private: true})
	require.Equal(t, games.Settings{}, private)
}
