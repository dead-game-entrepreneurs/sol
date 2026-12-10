package norrath_test

import (
	"bytes"
	"encoding/binary"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/tests/support/nattest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/realmtest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/titletest"
)

const wait = 2 * time.Second

// player is one simulated console: its lobby connection and game socket.
type player struct {
	lobby   *realmtest.Client
	console *nattest.Console
	public  netip.AddrPort
}

func start(t *testing.T, mode string) *titletest.Title {
	return titletest.Start(t, titletest.Options{Mode: mode}, norrath.Definition())["norrath"]
}

func signIn(t *testing.T, tt *titletest.Title, nat *nattest.NAT) *player {
	p := &player{lobby: tt.Dial(t, nat.Public.String()), console: nat.Console()}
	require.EqualValues(t, 0, p.lobby.Login("foo", "bar"))
	return p
}

func endpoint(t *testing.T, ip string, port uint32) netip.AddrPort {
	addr, err := netip.ParseAddr(ip)
	require.NoError(t, err, ip)
	return netip.AddrPortFrom(addr, uint16(port))
}

// host creates a public game and completes its discovery; it returns the
// game ID and the host's discovery target.
func host(t *testing.T, p *player) uint32 {
	reply, body := p.lobby.Call(0x0A, func(w *realm.Writer) {
		p.lobby.Session(w)
		w.U16(0)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		w.UTF16("Guild Hall [Kelethin]")
	})
	require.EqualValues(t, 0, reply)
	target := endpoint(t, body.SZUTF8(), body.U32())
	p.public = p.console.Send(target, realm.DiscoveryDatagram(p.lobby.SessionID))
	m := p.lobby.Expect(0x3E)
	m.Body.U32()
	require.Equal(t, p.public, endpoint(t, m.Body.SZUTF8(), m.Body.U32()), "own address is the public endpoint")
	_, body = p.lobby.Call(0x18, p.lobby.Session)
	require.EqualValues(t, 1, body.U32())
	body.UTF16()
	body.U32()
	body.UTF16()
	body.U32()
	body.UTF16()
	body.U32()
	return body.U32()
}

// listedHost reads the host's "ip:port" from the joiner's game list.
func listedHost(t *testing.T, p *player) netip.AddrPort {
	reply, body := p.lobby.Call(0x18, p.lobby.Session)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 1, body.U32())
	ip, port, ok := strings.Cut(body.UTF16(), ":")
	require.True(t, ok)
	n, err := strconv.Atoi(port)
	require.NoError(t, err)
	return endpoint(t, ip, uint32(n))
}

// join runs the joiner's discovery and returns where the host was told the
// joiner is.
func join(t *testing.T, game uint32, hostP, p *player) netip.AddrPort {
	reply, body := p.lobby.Call(0x25, func(w *realm.Writer) {
		p.lobby.Session(w)
		w.U32(game)
	})
	require.EqualValues(t, 0, reply)
	target := endpoint(t, body.SZUTF8(), body.U32())
	p.public = p.console.Send(target, realm.DiscoveryDatagram(p.lobby.SessionID))
	m := p.lobby.Expect(0x40)
	m.Body.U32()
	require.Equal(t, p.public, endpoint(t, m.Body.SZUTF8(), m.Body.U32()))
	m = hostP.lobby.Expect(0x3F)
	m.Body.U32()
	return endpoint(t, m.Body.SZUTF8(), m.Body.U32())
}

func exchange(t *testing.T, a *player, aSeesB netip.AddrPort, b *player, bSeesA netip.AddrPort) {
	t.Helper()
	a.console.Send(aSeesB, []byte("a to b"))
	b.console.Send(bSeesA, []byte("b to a"))
	got, err := b.console.ReceiveFrom(bSeesA, wait)
	require.NoError(t, err, "b hears a from the endpoint b was told")
	require.Equal(t, "a to b", string(got))
	got, err = a.console.ReceiveFrom(aSeesB, wait)
	require.NoError(t, err, "a hears b from the endpoint a was told")
	require.Equal(t, "b to a", string(got))
}

func TestForcedRelayAcrossNATs(t *testing.T) {
	cases := []struct {
		name         string
		host, joiner func(t *testing.T) *nattest.NAT
	}{
		{"port-restricted both", natAt("127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent),
			natAt("127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent)},
		{"symmetric host", natAt("127.0.0.2", nattest.Symmetric, nattest.PortDependent),
			natAt("127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent)},
		{"symmetric joiner", natAt("127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent),
			natAt("127.0.0.3", nattest.Symmetric, nattest.PortDependent)},
		{"symmetric both", natAt("127.0.0.2", nattest.Symmetric, nattest.PortDependent),
			natAt("127.0.0.3", nattest.Symmetric, nattest.PortDependent)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tt := start(t, "")
			h := signIn(t, tt, c.host(t))
			game := host(t, h)
			j := signIn(t, tt, c.joiner(t))
			hostRelay := listedHost(t, j)
			require.Equal(t, titletest.Server, hostRelay.Addr(), "the list names the relay")
			joinerRelay := join(t, game, h, j)
			require.Equal(t, titletest.Server, joinerRelay.Addr())
			require.NotEqual(t, hostRelay, joinerRelay)
			exchange(t, h, joinerRelay, j, hostRelay)
		})
	}
}

func natAt(ip string, m nattest.Mapping, f nattest.Filtering) func(t *testing.T) *nattest.NAT {
	return func(t *testing.T) *nattest.NAT { return nattest.New(t, ip, m, f) }
}

func TestForcedRelaySharedCarrierAddress(t *testing.T) {
	tt := start(t, "")
	cgnat := nattest.New(t, "127.0.0.4", nattest.EndpointIndependent, nattest.PortDependent)
	h := signIn(t, tt, cgnat)
	game := host(t, h)
	j := signIn(t, tt, cgnat)
	hostRelay := listedHost(t, j)
	joinerRelay := join(t, game, h, j)
	exchange(t, h, joinerRelay, j, hostRelay)
}

// TestForcedRelayFourPlayerMesh: guests also talk to each other, as both
// clients do (docs/games/norrath/network.md#topology).
func TestForcedRelayFourPlayerMesh(t *testing.T) {
	tt := start(t, "")
	h := signIn(t, tt, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent))
	game := host(t, h)
	var guests []*player
	relayOf := map[*player]netip.AddrPort{}
	hostRelay := netip.AddrPort{}
	for i, mapping := range []nattest.Mapping{nattest.EndpointIndependent, nattest.Symmetric, nattest.EndpointIndependent} {
		g := signIn(t, tt, nattest.New(t, "127.0.0."+strconv.Itoa(3+i), mapping, nattest.PortDependent))
		hostRelay = listedHost(t, g)
		relayOf[g] = join(t, game, h, g)
		guests = append(guests, g)
	}
	relayOf[h] = hostRelay
	for _, g := range guests {
		exchange(t, h, relayOf[g], g, hostRelay)
	}
	for i, a := range guests {
		for _, b := range guests[i+1:] {
			exchange(t, a, relayOf[b], b, relayOf[a])
		}
	}
}

// TestRelayOutlivesTheLobbyConnection: Champions of Norrath leaves the lobby
// when the game starts; play continues until the relay goes idle.
func TestRelayOutlivesTheLobbyConnection(t *testing.T) {
	tt := start(t, "")
	h := signIn(t, tt, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent))
	game := host(t, h)
	j := signIn(t, tt, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent))
	hostRelay := listedHost(t, j)
	joinerRelay := join(t, game, h, j)
	exchange(t, h, joinerRelay, j, hostRelay)
	reply, _ := h.lobby.Call(0x23, h.lobby.Session)
	require.EqualValues(t, 0, reply)
	h.lobby.Close()
	j.lobby.Close()
	time.Sleep(200 * time.Millisecond)
	exchange(t, h, joinerRelay, j, hostRelay)
	tt.Advance(relay.IdleTimeout + time.Second)
	time.Sleep(1500 * time.Millisecond) // one sweep
	h.console.Send(joinerRelay, []byte("after idle"))
	_, err := j.console.ReceiveFrom(hostRelay, 500*time.Millisecond)
	require.ErrorIs(t, err, nattest.ErrTimeout, "an idle detached lease is released")
}

// TestDirectModeNeedsPermissiveNATs: upstream's direct play works between
// full-cone NATs and fails behind a per-destination NAT (the relay evidence).
func TestDirectModeNeedsPermissiveNATs(t *testing.T) {
	t.Run("working direct", func(t *testing.T) {
		tt := start(t, string(relay.ModeDirect))
		h := signIn(t, tt, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.Open))
		game := host(t, h)
		j := signIn(t, tt, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.Open))
		hostSeen := listedHost(t, j)
		require.Equal(t, h.public, hostSeen, "direct mode lists the host's own endpoint")
		joinerSeen := join(t, game, h, j)
		require.Equal(t, j.public, joinerSeen)
		exchange(t, h, joinerSeen, j, hostSeen)
	})
	t.Run("blocked direct", func(t *testing.T) {
		tt := start(t, string(relay.ModeDirect))
		h := signIn(t, tt, nattest.New(t, "127.0.0.2", nattest.Symmetric, nattest.PortDependent))
		game := host(t, h)
		j := signIn(t, tt, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent))
		hostSeen := listedHost(t, j)
		joinerSeen := join(t, game, h, j)
		h.console.Send(joinerSeen, []byte("punch"))
		j.console.Send(hostSeen, []byte("hello"))
		_, err := h.console.Receive(time.Second)
		require.ErrorIs(t, err, nattest.ErrTimeout)
		_, err = j.console.Receive(100 * time.Millisecond)
		require.ErrorIs(t, err, nattest.ErrTimeout)
	})
}

// startPacket builds a lobby type-9 start-game packet naming entries' NAT
// endpoints, addressed to player own.
func startPacket(entries []netip.AddrPort, own int) []byte {
	b := make([]byte, 0xEC)
	binary.LittleEndian.PutUint32(b, 9)
	binary.LittleEndian.PutUint32(b[4:], uint32(len(entries)))
	for i, ep := range entries {
		copy(b[0x08+i*24:], ep.Addr().String())
		binary.LittleEndian.PutUint32(b[0x68+i*4:], uint32(ep.Port()))
		copy(b[0x78+i*24:], "192.0.2.7")
		binary.LittleEndian.PutUint32(b[0xD8+i*4:], 3000)
	}
	binary.LittleEndian.PutUint32(b[0xE8:], uint32(own))
	return b
}

func startEntries(t *testing.T, b []byte) []netip.AddrPort {
	var out []netip.AddrPort
	for i := range int(binary.LittleEndian.Uint32(b[4:])) {
		text, _, _ := bytes.Cut(b[0x08+i*24:0x08+(i+1)*24], []byte{0})
		out = append(out, endpoint(t, string(text), binary.LittleEndian.Uint32(b[0x68+i*4:])))
		require.Equal(t, "192.0.2.7", string(bytes.TrimRight(b[0x78+i*24:0x78+(i+1)*24], "\x00")), "LAN fields untouched")
	}
	return out
}

// TestStartPacketNamesRelayEndpoints: each guest's copy of the host's type-9
// packet names relay endpoints for everyone but the guest itself.
func TestStartPacketNamesRelayEndpoints(t *testing.T) {
	tt := start(t, "")
	h := signIn(t, tt, nattest.New(t, "127.0.0.2", nattest.EndpointIndependent, nattest.PortDependent))
	game := host(t, h)
	a := signIn(t, tt, nattest.New(t, "127.0.0.3", nattest.EndpointIndependent, nattest.PortDependent))
	hostRelay := listedHost(t, a)
	aRelay := join(t, game, h, a)
	b := signIn(t, tt, nattest.New(t, "127.0.0.4", nattest.Symmetric, nattest.PortDependent))
	listedHost(t, b)
	bRelay := join(t, game, h, b)
	exchange(t, h, aRelay, a, hostRelay)
	exchange(t, h, bRelay, b, hostRelay)

	entries := []netip.AddrPort{h.public, aRelay, bRelay}
	h.console.Send(aRelay, startPacket(entries, 1))
	got, err := a.console.ReceiveFrom(hostRelay, wait)
	require.NoError(t, err)
	require.Equal(t, []netip.AddrPort{hostRelay, a.public, bRelay}, startEntries(t, got))

	h.console.Send(bRelay, startPacket(entries, 2))
	got, err = b.console.ReceiveFrom(hostRelay, wait)
	require.NoError(t, err)
	require.Equal(t, []netip.AddrPort{hostRelay, aRelay, b.public}, startEntries(t, got))

	other := []byte("not a start packet")
	h.console.Send(aRelay, other)
	got, err = a.console.ReceiveFrom(hostRelay, wait)
	require.NoError(t, err)
	require.Equal(t, other, got, "other datagrams pass unchanged")
}
