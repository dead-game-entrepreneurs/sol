package games_test

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
)

func TestParsePlayers(t *testing.T) {
	for in, want := range map[string][3]any{
		" 2 / 4 :Crypt run\r\nmore": {2, 4, "Crypt run"},
		"1/4:":                      {1, 4, ""},
		"3 /4 Lair":                 {3, 4, ""},
	} {
		current, most, text, ok := games.ParsePlayers(in)
		require.True(t, ok, in)
		require.Equal(t, want, [3]any{current, most, text}, in)
	}
	_, _, _, ok := games.ParsePlayers("open game")
	require.False(t, ok)
}

func TestNameAndStage(t *testing.T) {
	name, stage := norrath.NameAndStage("Guild Hall [Kelethin]")
	require.Equal(t, "Guild Hall", name)
	require.Equal(t, "Kelethin", stage)
	name, _ = norrath.NameAndStage("no stage")
	require.Equal(t, "", name)
}

func TestParseGameInfo(t *testing.T) {
	name, attrs := arms.ParseGameInfo("2,1,0,7,1|Ruins Run")
	require.Equal(t, "Ruins Run", name)
	require.Equal(t, [5]int8{2, 1, 0, 7, 1}, attrs)
	name, attrs = arms.ParseGameInfo("x|Odd")
	require.Equal(t, "Odd", name)
	require.Zero(t, attrs)
	name, _ = arms.ParseGameInfo("no pipe")
	require.Equal(t, "", name)
}

func TestNorrathGameDataNamesTheRelay(t *testing.T) {
	data := []byte(" 1 / 4 :desc" + strings.Repeat(" ", 300))
	copy(data[220:244], "192.0.2.33\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	out := norrath.RelayCodec{}.GameData(string(data), netip.MustParseAddrPort("203.0.113.9:41005"))
	require.Len(t, out, len(data))
	require.Equal(t, "203.0.113.9"+strings.Repeat("\x00", 13), out[220:244])
	require.Equal(t, string(data[:220]), out[:220])
	require.Equal(t, "short", norrath.RelayCodec{}.GameData("short", netip.MustParseAddrPort("203.0.113.9:1")))
}
