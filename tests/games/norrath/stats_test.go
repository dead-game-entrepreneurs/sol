package norrath_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
)

// The stage may be player text, so no game reports settings
// (docs/games/norrath/network.md#stats).
func TestStatsReportNoSettings(t *testing.T) {
	for _, g := range []*games.Game{
		{Name: "Wanderers [Kelethin]"},
		{Name: "Wanderers", Private: true},
	} {
		require.Equal(t, games.Settings{}, norrath.Codec{}.Stats(g), g.Name)
	}
}
