package relay_test

import (
	"net/netip"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/tests/support/titletest"
)

func TestConfigValidate(t *testing.T) {
	ok := relay.Config{Bind: netip.MustParseAddr("0.0.0.0"), Address: netip.MustParseAddr("192.0.2.10"), First: 41000, Last: 41099}
	require.NoError(t, ok.Validate())
	for name, c := range map[string]relay.Config{
		"wildcard address": {Bind: ok.Bind, Address: netip.MustParseAddr("0.0.0.0"), First: 41000, Last: 41001},
		"privileged":       {Bind: ok.Bind, Address: ok.Address, First: 1000, Last: 1001},
		"one port":         {Bind: ok.Bind, Address: ok.Address, First: 41000, Last: 41000},
		"too many":         {Bind: ok.Bind, Address: ok.Address, First: 41000, Last: 41000 + relay.MaxPorts},
	} {
		require.Error(t, c.Validate(), name)
	}
}

func TestParseMode(t *testing.T) {
	for _, m := range []string{"relay", "adaptive", "direct"} {
		got, err := relay.ParseMode(m)
		require.NoError(t, err)
		require.EqualValues(t, m, got)
	}
	_, err := relay.ParseMode("auto")
	require.Error(t, err)
}

// TestFullPoolRefusesTheJoin: with every port leased, the server refuses the
// game or the join instead of handing out an unrelayed endpoint.
func TestFullPoolRefusesTheJoin(t *testing.T) {
	tt := titletest.Start(t, titletest.Options{RelayPorts: 2}, norrath.Definition())["norrath"]
	create := func(ip, name string) uint32 {
		c := tt.Dial(t, ip)
		require.EqualValues(t, 0, c.Login("foo", "bar"))
		reply, _ := c.Call(0x08, func(w *realm.Writer) {
			c.Session(w)
			w.UTF16(name)
		})
		return reply
	}
	require.EqualValues(t, 0, create("127.0.0.2", "one"))
	require.EqualValues(t, 0, create("127.0.0.3", "two"))
	require.EqualValues(t, 2, create("127.0.0.4", "three"), "general error: no relay port")
}
