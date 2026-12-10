package gateway_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/tests/support/realmtest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/titletest"
)

func TestGatewayNamesTheLobby(t *testing.T) {
	titles := titletest.Start(t, titletest.Options{}, norrath.Definition(), arms.Definition())
	for slug, tt := range titles {
		t.Run(slug, func(t *testing.T) {
			for i := range 8 {
				gw := netip.AddrPortFrom(titletest.Server, uint16(tt.Binding.Info.GatewayPort+i))
				c := realmtest.Dial(t, netip.MustParseAddr("127.0.0.2"), gw, tt.Binding.Info.RequestVersion)
				reply, body := c.Call(0x43, nil)
				require.EqualValues(t, 0, reply)
				var addr string
				if slug == "arms" {
					addr = body.UTF8()
				} else {
					addr = body.SZUTF8()
				}
				require.Equal(t, titletest.Server.String(), addr)
				require.EqualValues(t, tt.Binding.Info.LobbyPort, body.U32())
				require.NoError(t, body.Err())
			}
		})
	}
}

func TestGatewayDoesNotSignIn(t *testing.T) {
	tt := titletest.Start(t, titletest.Options{}, norrath.Definition())["norrath"]
	c := realmtest.Dial(t, netip.MustParseAddr("127.0.0.2"), tt.Gateway(), 2)
	require.EqualValues(t, 4, c.Login("foo", "bar"))
	reply, body := c.Call(0x27, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 36, body.U32(), "the key exchange answers anywhere")
	require.EqualValues(t, len(realm.DefaultKey), body.U32())
}
