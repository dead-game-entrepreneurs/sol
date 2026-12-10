package title_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/internal/title"
)

// Every title is peer-hosted: it must ship a relay codec, default to forced
// relay and refuse adaptive (no documented failure signal).
func TestEveryTitleDefaultsToForcedRelay(t *testing.T) {
	for _, def := range []title.Definition{norrath.Definition(), arms.Definition()} {
		t.Run(def.Info.Slug, func(t *testing.T) {
			svcs, err := def.Build(title.Env{Info: def.Info})
			require.NoError(t, err)
			require.NoError(t, svcs.Connectivity.Validate())
			mode, err := svcs.Connectivity.Mode(def.Info.Slug, "")
			require.NoError(t, err)
			require.Equal(t, relay.ModeRelay, mode)
			mode, err = svcs.Connectivity.Mode(def.Info.Slug, "direct")
			require.NoError(t, err)
			require.Equal(t, relay.ModeDirect, mode)
			_, err = svcs.Connectivity.Mode(def.Info.Slug, "adaptive")
			require.ErrorContains(t, err, "failure signal")
			require.NotZero(t, def.Info.RelayPool[0])
		})
	}
}

func TestATitleWithoutARelayCodecIsRefused(t *testing.T) {
	require.Error(t, title.Connectivity{}.Validate())
}
