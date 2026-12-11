package arms_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
)

func TestStatsGiveRawAttributes(t *testing.T) {
	got := arms.Codec{}.Stats(&games.Game{Info: "1,2,5,3,1|Ruins Run"})
	require.Equal(t, games.Settings{GameType: "mode 2", Map: "mission 3", Attributes: map[string]any{
		"difficulty": 1, "arena_kill_count": 5, "network_save": 1}}, got)
	wide := arms.Codec{}.Stats(&games.Game{Info: "1,2,200,3,1|Arena"})
	require.Equal(t, 200, wide.Attributes["arena_kill_count"], "raw, not narrowed to int8")
	for _, g := range []*games.Game{
		{Info: "1,2,5,3,1|Ruins Run", Private: true},
		{Info: "1,2,x,3,1|Ruins Run"},
		{Info: "Ruins Run"},
	} {
		require.Equal(t, games.Settings{}, arms.Codec{}.Stats(g), g.Info)
	}
}
