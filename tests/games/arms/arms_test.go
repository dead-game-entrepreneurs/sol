package arms_test

import (
	"bytes"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
	"github.com/dead-game-entrepreneurs/sol/tests/support/nattest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/realmtest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/titletest"
)

const wait = 2 * time.Second

// lan is a documentation address standing in for a console's LAN address.
const lan = "192.0.2.50"

type player struct {
	lobby   *realmtest.Client
	console *nattest.Console
	public  netip.AddrPort
}

func start(t *testing.T, store storage.Store) *titletest.Title {
	return titletest.Start(t, titletest.Options{Store: store}, arms.Definition())["arms"]
}

func account(t *testing.T, tt *titletest.Title, ip, name, handle string) *player {
	nat := nattest.New(t, ip, nattest.EndpointIndependent, nattest.PortDependent)
	p := &player{lobby: tt.Dial(t, ip), console: nat.Console()}
	require.EqualValues(t, 0, p.lobby.CreateAccount(name, "secret1", handle))
	require.Len(t, p.lobby.SessionID, realm.SessionIDLength)
	return p
}

func endpoint(t *testing.T, ip string, port uint32) netip.AddrPort {
	addr, err := netip.ParseAddr(ip)
	require.NoError(t, err, ip)
	return netip.AddrPortFrom(addr, uint16(port))
}

// The client sends empty frames and asks for the game list (0x55) while still
// on the login screen; both must leave the connection open (local run).
func TestLoginScreenTraffic(t *testing.T) {
	tt := start(t, storage.NewMemory())
	c := tt.Dial(t, "127.0.0.2")
	c.KeepAlive()
	reply, list := c.Call(0x55, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 0, list.U32(), "no games before signing in")
	c.KeepAlive()
	require.EqualValues(t, 0, c.CreateAccount("valeria", "secret1", "Valeria"))
}

func TestAccountsAreShared(t *testing.T) {
	store := storage.NewMemory()
	tt := start(t, store)
	p := account(t, tt, "127.0.0.2", "Valeria", "Val")
	p.lobby.Close()
	again := tt.Dial(t, "127.0.0.2")
	require.EqualValues(t, 4, again.Login("Valeria", "wrong-password"))
	require.EqualValues(t, 0, again.Login("valeria", "secret1"), "names ignore case")
	second := tt.Dial(t, "127.0.0.3")
	require.EqualValues(t, 1, second.Login("Valeria", "secret1"), "one session per account")
	dup := tt.Dial(t, "127.0.0.3")
	require.EqualValues(t, 1, dup.CreateAccount("Other", "secret1", "val"), "handles are unique")
}

// TestOneAccountForBothTitles: an account made in Return to Arms signs in to
// Champions of Norrath, which otherwise signs in anonymously with foo/bar.
func TestOneAccountForBothTitles(t *testing.T) {
	titles := titletest.Start(t, titletest.Options{}, norrath.Definition(), arms.Definition())
	a := titles["arms"].Dial(t, "127.0.0.2")
	require.EqualValues(t, 0, a.CreateAccount("Valeria", "secret1", "Val"))
	n := titles["norrath"].Dial(t, "127.0.0.3")
	require.EqualValues(t, 0, n.Login("Valeria", "secret1"))
	anon := titles["norrath"].Dial(t, "127.0.0.4")
	require.EqualValues(t, 0, anon.Login("foo", "bar"))
	bad := titles["norrath"].Dial(t, "127.0.0.4")
	require.EqualValues(t, 4, bad.Login("Valeria", "nope"))
	create := titles["norrath"].Dial(t, "127.0.0.4")
	require.EqualValues(t, 1, create.CreateAccount("Other", "secret1", "Oth"), "Norrath does not create accounts")
}

func TestSocial(t *testing.T) {
	tt := start(t, nil)
	a := account(t, tt, "127.0.0.2", "Aria", "Aria")
	b := account(t, tt, "127.0.0.3", "Brom", "Brom")
	handle := func(s string) func(*realm.Writer) {
		return func(w *realm.Writer) {
			w.EncryptedUTF16("")
			w.UTF16(s)
		}
	}
	reply, _ := a.lobby.Call(0x01, handle("brom"))
	require.EqualValues(t, 0, reply)
	reply, _ = a.lobby.Call(0x01, handle("Brom"))
	require.EqualValues(t, 21, reply, "duplicate friend")
	reply, _ = a.lobby.Call(0x01, handle("Nobody"))
	require.EqualValues(t, 20, reply, "offline or unknown")
	reply, _ = a.lobby.Call(0x02, handle("Brom"))
	require.EqualValues(t, 24, reply, "cannot ignore a friend")
	reply, body := a.lobby.Call(0x61, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 1, body.U32())
	require.Equal(t, "Brom", body.UTF16())

	reply, _ = a.lobby.Call(0x21, func(w *realm.Writer) {
		w.EncryptedUTF16("")
		w.UTF16("Brom")
		w.UTF16("well met")
	})
	require.EqualValues(t, 0, reply)
	m := b.lobby.Expect(0x30)
	m.Body.U32()
	require.Equal(t, "Aria", m.Body.UTF16())
	require.Equal(t, "well met", m.Body.UTF16())

	reply, _ = b.lobby.Call(0x02, handle("Aria"))
	require.EqualValues(t, 0, reply)
	reply, _ = a.lobby.Call(0x21, func(w *realm.Writer) {
		w.EncryptedUTF16("")
		w.UTF16("Brom")
		w.UTF16("hello?")
	})
	require.EqualValues(t, 19, reply, "ignored")

	b.lobby.Close()
	m = a.lobby.Expect(0x2F)
	m.Body.U32()
	require.Equal(t, "Brom", m.Body.UTF16())
	require.EqualValues(t, 0, m.Body.U8(), "friend went offline")

	b = &player{lobby: tt.Dial(t, "127.0.0.3")}
	require.EqualValues(t, 0, b.lobby.Login("Brom", "secret1"))
	reply, body = b.lobby.Call(0x62, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 0, body.U32())
	require.EqualValues(t, 1, body.U32(), "the ignore was stored")
	require.Equal(t, "Aria", body.UTF16())
}

func TestRooms(t *testing.T) {
	tt := start(t, nil)
	a := account(t, tt, "127.0.0.2", "Aria", "Aria")
	b := account(t, tt, "127.0.0.3", "Brom", "Brom")
	room := func(name string) func(*realm.Writer) {
		return func(w *realm.Writer) {
			w.EncryptedUTF16("")
			w.UTF16(name)
		}
	}
	reply, body := a.lobby.Call(0x0E, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, len(arms.PublicRooms), body.U32())
	require.Equal(t, arms.PublicRooms[0], body.UTF16())

	reply, body = a.lobby.Call(0x0C, room("Epic"))
	require.EqualValues(t, 0, reply)
	require.Equal(t, "Epic", body.UTF16())
	body.UTF16()
	require.EqualValues(t, 1, body.U32())
	reply, _ = a.lobby.Call(0x0C, room("Legendary"))
	require.EqualValues(t, 0, reply)
	reply, body = b.lobby.Call(0x0C, room("Epic"))
	require.EqualValues(t, 0, reply)
	body.UTF16()
	body.UTF16()
	require.EqualValues(t, 1, body.U32(), "moving rooms leaves the previous one")

	reply, _ = a.lobby.Call(0x09, room("Party"))
	require.EqualValues(t, 0, reply)
	reply, _ = b.lobby.Call(0x0C, room("Party"))
	require.EqualValues(t, 0, reply)
	m := a.lobby.Expect(0x3D)
	m.Body.U32()
	require.Equal(t, "Party", m.Body.UTF16())
	require.Equal(t, "", m.Body.UTF16())
	require.Contains(t, m.Body.UTF16(), "Brom")

	reply, _ = b.lobby.Call(0x22, func(w *realm.Writer) {
		w.EncryptedUTF16("")
		w.UTF16("Party")
		w.UTF16("ready")
	})
	require.EqualValues(t, 0, reply)
	m = a.lobby.Expect(0x3D)
	m.Body.U32()
	m.Body.UTF16()
	require.Equal(t, "Brom", m.Body.UTF16())
	require.Equal(t, "ready", m.Body.UTF16())

	reply, _ = a.lobby.Call(0x22, func(w *realm.Writer) {
		w.EncryptedUTF16("")
		w.UTF16("Epic")
		w.UTF16("not a member")
	})
	require.EqualValues(t, 1, reply)
}

// character builds an RLEZ blob that expands to the title's character size,
// behind the 4-byte prefix the client sends.
func character(fill byte) []byte {
	plain := bytes.Repeat([]byte{fill, 0, 0, 0}, arms.CharacterSize/4)
	return append([]byte{1, 2, 3, 4}, realm.Compress(plain)...)
}

func meta(w *realm.Writer, name string) {
	w.U32(2)
	w.UTF16("name")
	w.UTF16("class")
	w.U32(2)
	w.UTF16(name)
	w.UTF16("Shaman")
}

func TestCharacters(t *testing.T) {
	tt := start(t, nil)
	a := account(t, tt, "127.0.0.2", "Aria", "Aria")
	data := character(7)
	send := func(id uint16, first []byte, member string) {
		reply, _ := a.lobby.Call(id, func(w *realm.Writer) {
			a.lobby.Session(w)
			if id == 0x5E {
				w.EncryptedUTF16(member)
				w.U32(0)
			}
			w.U32(0)
			w.U32(0)
			meta(w, "Aria")
			w.U32(uint32(len(first)))
			w.Bytes(first)
		})
		require.EqualValues(t, 0, reply)
		for pos := len(first); pos < len(data); pos += 1000 {
			end := min(pos+1000, len(data))
			reply, _ = a.lobby.Call(0x5D, func(w *realm.Writer) {
				a.lobby.Session(w)
				w.U32(uint32(end - pos))
				w.Bytes(data[pos:end])
				last := uint32(0)
				if end == len(data) {
					last = 1
				}
				w.U32(last)
			})
			require.EqualValues(t, 0, reply)
		}
	}
	send(0x58, data[:1000], "")

	reply, body := a.lobby.Call(0x5B, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 1, body.U32())
	id := body.U32()
	require.EqualValues(t, 2, body.U32())
	require.Equal(t, "name", body.UTF16())
	require.Equal(t, "Aria", body.UTF16())

	load := func() []byte {
		track := a.lobby.Send(0x5C, func(w *realm.Writer) {
			a.lobby.Session(w)
			w.U32(id)
		})
		var got []byte
		for {
			m := a.lobby.Expect(0x5C)
			gotTrack, reply := m.Reply()
			require.Equal(t, track, gotTrack)
			require.EqualValues(t, 0, reply)
			chunk := m.Body.Bytes(int(m.Body.U32()))
			require.Len(t, chunk, 1024)
			got = append(got, chunk...)
			if m.Body.U32() == 1 {
				return got
			}
		}
	}
	got := load()
	require.Equal(t, data, got[:len(data)])
	require.Equal(t, make([]byte, len(got)-len(data)), got[len(data):], "last chunk zero-padded")

	data = character(9)
	send(0x5E, data[:500], a.lobby.SessionID)
	require.Equal(t, data, load()[:len(data)], "saved over the loaded character")

	reply, _ = a.lobby.Call(0x5A, func(w *realm.Writer) {
		a.lobby.Session(w)
		w.U32(id)
	})
	require.EqualValues(t, 0, reply)
	_, body = a.lobby.Call(0x5B, nil)
	require.EqualValues(t, 0, body.U32())
}

func TestSaveForAnotherPlayerNeedsAParty(t *testing.T) {
	tt := start(t, nil)
	a := account(t, tt, "127.0.0.2", "Aria", "Aria")
	b := account(t, tt, "127.0.0.3", "Brom", "Brom")
	reply, _ := a.lobby.Call(0x5E, func(w *realm.Writer) {
		a.lobby.Session(w)
		w.EncryptedUTF16(b.lobby.SessionID)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		meta(w, "Brom")
		w.U32(4)
		w.Bytes([]byte{1, 2, 3, 4})
	})
	require.EqualValues(t, 1, reply)
}

func TestForcedRelayJoin(t *testing.T) {
	tt := start(t, nil)
	h := account(t, tt, "127.0.0.2", "Host", "Host")
	j := account(t, tt, "127.0.0.3", "Guest", "Guest")

	reply, body := h.lobby.Call(0x54, func(w *realm.Writer) {
		h.lobby.Session(w)
		w.U16(0)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		w.UTF16("1,0,0,3,1|Ruins Run")
		w.U32(0)
		w.U32(0)
		w.UTF16(lan)
		w.U32(4001)
	})
	require.EqualValues(t, 0, reply)
	target := endpoint(t, body.UTF8(), body.U32())
	require.Equal(t, titletest.Server, target.Addr())
	h.public = h.console.Send(target, realm.DiscoveryDatagram(h.lobby.SessionID))
	m := h.lobby.Expect(0x3E)
	m.Body.U32()
	hostRelay := endpoint(t, m.Body.UTF8(), m.Body.U32())
	require.Equal(t, target, hostRelay, "own address is the relay endpoint")

	reply, body = j.lobby.Call(0x55, nil)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 1, body.U32())
	require.Equal(t, "1,0,0,3,1|Ruins Run", body.UTF16())
	body.U32()
	body.UTF16()
	body.U32()
	game := body.U32()
	body.U32()
	body.U32()
	body.U32()
	require.Equal(t, titletest.Server.String(), body.UTF16(), "no LAN address is handed out")
	body.U32()
	require.EqualValues(t, hostRelay.Port(), body.U32())
	body.U32()
	require.Equal(t, titletest.Server.String(), body.UTF16())
	body.U32()
	require.EqualValues(t, hostRelay.Port(), body.U32())

	reply, body = j.lobby.Call(0x57, func(w *realm.Writer) {
		j.lobby.Session(w)
		w.UTF16("Ruins Run")
	})
	require.EqualValues(t, 0, reply)
	body.UTF16()
	require.Equal(t, game, body.U32())
	require.Equal(t, hostRelay, endpoint(t, body.UTF16(), body.U32()))

	reply, body = j.lobby.Call(0x66, func(w *realm.Writer) {
		j.lobby.Session(w)
		w.U32(game)
		w.UTF16(lan)
		w.U32(4002)
	})
	require.EqualValues(t, 0, reply)
	require.Equal(t, hostRelay, endpoint(t, body.UTF8(), body.U32()), "the joiner discovers through the host's port")
	j.public = j.console.Send(hostRelay, realm.DiscoveryDatagram(j.lobby.SessionID))
	m = j.lobby.Expect(0x40)
	m.Body.U32()
	joinerRelay := endpoint(t, m.Body.UTF8(), m.Body.U32())
	m = h.lobby.Expect(0x65)
	m.Body.U32()
	require.Equal(t, joinerRelay, endpoint(t, m.Body.UTF8(), m.Body.U32()), "LAN field names the relay")
	require.Equal(t, joinerRelay, endpoint(t, m.Body.UTF8(), m.Body.U32()))

	// The host connects out to the joiner, which waits (docs/games/arms/network.md).
	h.console.Send(joinerRelay, []byte{1})
	got, err := j.console.ReceiveFrom(hostRelay, wait)
	require.NoError(t, err)
	require.Equal(t, []byte{1}, got)
	j.console.Send(hostRelay, []byte("welcome?"))
	got, err = h.console.ReceiveFrom(joinerRelay, wait)
	require.NoError(t, err)
	require.Equal(t, "welcome?", string(got))

	reply, _ = j.lobby.Call(0x5F, func(w *realm.Writer) {
		j.lobby.Session(w)
		w.EncryptedUTF16(h.lobby.SessionID)
	})
	require.EqualValues(t, 0, reply)
	reply, _ = h.lobby.Call(0x23, h.lobby.Session)
	require.EqualValues(t, 0, reply)
	_, body = j.lobby.Call(0x55, nil)
	require.EqualValues(t, 0, body.U32(), "a started game is no longer listed")
}
