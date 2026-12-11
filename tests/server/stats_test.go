package server_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/games/arms"
	"github.com/dead-game-entrepreneurs/sol/internal/games/norrath"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service/stats"
	"github.com/dead-game-entrepreneurs/sol/tests/support/realmtest"
	"github.com/dead-game-entrepreneurs/sol/tests/support/titletest"
)

// lan is a documentation address standing in for a console's LAN address.
const lan = "192.0.2.50"

// private is every synthetic name, ID and address the busy lobby uses; none
// may appear in the stats document (docs/stats-api.md#privacy).
var private = []string{
	"Aria", "Brom", "aria-login", "brom-login", "foo", // accounts and handles
	"Ruins Run", "Wanderers", "Den of Brom", "Kelethin", // games, a stage, rooms
	"Thalindra", "Shaman", // a network character's name and class
	"127.0.0.", lan, "4001", // client and relay addresses, LAN port
	"Epic", "Legendary", // public room names
}

func start(t *testing.T) map[string]*titletest.Title {
	return titletest.Start(t, titletest.Options{}, norrath.Definition(), arms.Definition())
}

func schema(t *testing.T) *jsonschema.Schema {
	raw, err := os.ReadFile("testdata/stats-v1.schema.json")
	require.NoError(t, err)
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	require.NoError(t, err)
	c := jsonschema.NewCompiler()
	c.AssertFormat()
	require.NoError(t, c.AddResource("stats-v1.schema.json", doc))
	s, err := c.Compile("stats-v1.schema.json")
	require.NoError(t, err)
	return s
}

// fetch gets the document, checks its headers and the schema, and decodes it.
func fetch(t *testing.T, tt *titletest.Title) (stats.Document, string) {
	t.Helper()
	resp, body := tt.Get(t, "/api/v1/stats")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Equal(t, "application/json", resp.Header.Get("Content-Type"))
	require.Equal(t, "no-store", resp.Header.Get("Cache-Control"))
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(body))
	require.NoError(t, err)
	require.NoError(t, schema(t).Validate(inst), string(body))
	var doc stats.Document
	require.NoError(t, json.Unmarshal(body, &doc))
	return doc, string(body)
}

func account(t *testing.T, tt *titletest.Title, ip, name, handle string) *realmtest.Client {
	c := tt.Dial(t, ip)
	require.EqualValues(t, 0, c.CreateAccount(name, "secret1", handle))
	return c
}

func room(name string) func(*realm.Writer) {
	return func(w *realm.Writer) {
		w.EncryptedUTF16("")
		w.UTF16(name)
	}
}

// saveCharacter creates a network character named name, in 1000-byte chunks
// as the client sends them.
func saveCharacter(t *testing.T, c *realmtest.Client, name string) {
	plain := bytes.Repeat([]byte{7, 0, 0, 0}, arms.CharacterSize/4)
	data := append([]byte{1, 2, 3, 4}, realm.Compress(plain)...)
	reply, _ := c.Call(0x58, func(w *realm.Writer) {
		c.Session(w)
		w.U32(0)
		w.U32(0)
		w.U32(2)
		w.UTF16("name")
		w.UTF16("class")
		w.U32(2)
		w.UTF16(name)
		w.UTF16("Shaman")
		w.U32(1000)
		w.Bytes(data[:1000])
	})
	require.EqualValues(t, 0, reply)
	for pos := 1000; pos < len(data); pos += 1000 {
		end := min(pos+1000, len(data))
		reply, _ = c.Call(0x5D, func(w *realm.Writer) {
			c.Session(w)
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

// busy fills both titles: Return to Arms has a host with a public game in a
// public room and a player with a network character in a private room;
// Champions of Norrath has an anonymous host and an idle anonymous player.
func busy(t *testing.T, titles map[string]*titletest.Title) (host *realmtest.Client, sessions []string) {
	a := titles["arms"]
	host = account(t, a, "127.0.0.2", "aria-login", "Aria")
	reply, _ := host.Call(0x0C, room("Epic"))
	require.EqualValues(t, 0, reply)
	reply, _ = host.Call(0x54, func(w *realm.Writer) {
		host.Session(w)
		w.U16(0)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		w.UTF16("1,2,5,3,1|Ruins Run")
		w.U32(0)
		w.U32(0)
		w.UTF16(lan)
		w.U32(4001)
	})
	require.EqualValues(t, 0, reply)
	brom := account(t, a, "127.0.0.3", "brom-login", "Brom")
	reply, _ = brom.Call(0x09, room("Den of Brom"))
	require.EqualValues(t, 0, reply)
	saveCharacter(t, brom, "Thalindra")

	n := titles["norrath"]
	nh := n.Dial(t, "127.0.0.4")
	require.EqualValues(t, 0, nh.Login("foo", "bar"))
	reply, _ = nh.Call(0x0A, func(w *realm.Writer) {
		nh.Session(w)
		w.U16(0)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		w.UTF16("Wanderers [Kelethin]")
	})
	require.EqualValues(t, 0, reply)
	idle := n.Dial(t, "127.0.0.5")
	require.EqualValues(t, 0, idle.Login("foo", "bar"))
	return host, []string{host.SessionID, brom.SessionID, nh.SessionID, idle.SessionID}
}

func lobbies(g stats.Title, kind string) []stats.Lobby {
	var out []stats.Lobby
	for _, l := range g.Lobbies {
		if l.Attributes["kind"] == kind {
			out = append(out, l)
		}
	}
	return out
}

func TestStatsDocument(t *testing.T) {
	titles := start(t)
	host, _ := busy(t, titles)
	doc, _ := fetch(t, titles["arms"])
	require.Equal(t, stats.Schema, doc.Schema)
	require.Equal(t, "sol", doc.Service)
	generated, err := time.Parse(time.RFC3339, doc.GeneratedAt)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now(), generated, time.Minute)
	require.Len(t, doc.Games, 2)

	n, a := doc.Games[0], doc.Games[1]
	require.Equal(t, []string{"norrath", "Champions of Norrath", "PS2"}, []string{n.Slug, n.Name, n.Platform})
	require.Equal(t, []string{"arms", "Champions: Return to Arms", "PS2"}, []string{a.Slug, a.Name, a.Platform})

	require.Equal(t, 2, a.PlayersOnline)
	require.Equal(t, 2, a.PlayersInLobbies, "one in a public room and a game, one in a private room")
	require.Len(t, lobbies(a, "public_room"), len(arms.PublicRooms))
	private := lobbies(a, "private_room")
	require.Len(t, private, 1)
	require.Equal(t, 1, private[0].Players)
	games := lobbies(a, "game")
	require.Len(t, games, 1)
	g := games[0]
	require.Equal(t, stats.Waiting, g.State)
	require.Equal(t, 1, g.Players)
	require.Equal(t, 4, *g.MaxPlayers)
	require.Equal(t, "mode 2", *g.GameType)
	require.Equal(t, "mission 3", *g.Map)
	require.Equal(t, map[string]any{"kind": "game", "private": false, "difficulty": 1.0,
		"arena_kill_count": 5.0, "network_save": 1.0}, g.Attributes)
	require.Nil(t, g.StartedAt)

	require.Equal(t, 2, n.PlayersOnline)
	require.Equal(t, 1, n.PlayersInLobbies, "the idle player is only signed in")
	games = lobbies(n, "game")
	require.Len(t, games, 1)
	require.Nil(t, games[0].Map, "the stage may be player text")
	require.Nil(t, games[0].GameType)

	reply, _ := host.Call(0x23, host.Session)
	require.EqualValues(t, 0, reply)
	doc, _ = fetch(t, titles["arms"])
	games = lobbies(doc.Games[1], "game")
	require.Len(t, games, 1, "a started game stays while its players are signed in")
	require.Equal(t, stats.Playing, games[0].State)
	require.NotNil(t, games[0].StartedAt)
	require.Equal(t, g.ID, games[0].ID)

	host.Close()
	require.Eventually(t, func() bool {
		doc, _ = fetch(t, titles["arms"])
		return len(lobbies(doc.Games[1], "game")) == 0 && doc.Games[1].PlayersOnline == 1
	}, 5*time.Second, 50*time.Millisecond, "the game goes once nobody in it is signed in")
}

func TestStatsCarryNoNamesOrAddresses(t *testing.T) {
	titles := start(t)
	_, sessions := busy(t, titles)
	_, body := fetch(t, titles["norrath"])
	for _, s := range append(private, sessions...) {
		require.NotContains(t, body, s)
	}
	require.NotContains(t, strings.ToLower(body), "thalindra")
}

func TestStatsListTitlesWithNobodyOnline(t *testing.T) {
	titles := start(t)
	doc, _ := fetch(t, titles["norrath"])
	require.Len(t, doc.Games, 2)
	for i, slug := range []string{"norrath", "arms"} {
		g := doc.Games[i]
		require.Equal(t, slug, g.Slug)
		require.Zero(t, g.PlayersOnline)
		require.Zero(t, g.PlayersInLobbies)
		require.Len(t, g.Lobbies, 6, "only the empty public rooms")
		for _, l := range g.Lobbies {
			require.Equal(t, stats.Waiting, l.State)
			require.Zero(t, l.Players)
			require.Equal(t, map[string]any{"kind": "public_room"}, l.Attributes)
		}
	}
}

// The validator is not vacuous: a lobby name, a bad time and a missing field
// are refused.
func TestStatsSchemaRefusesNamesAndBadFields(t *testing.T) {
	s := schema(t)
	lobby := `{"id":"game-1","state":"waiting","players":1,"max_players":4,"game_type":null,"map":null,"attributes":{},"started_at":null%s}`
	doc := `{"schema":"revival-stats/v1","service":"sol","generated_at":%q,"games":[{"slug":"arms","name":"A","platform":"PS2","players_online":1,"players_in_lobbies":1,"lobbies":[` + lobby + `]}]}`
	valid := func(body string) error {
		inst, err := jsonschema.UnmarshalJSON(strings.NewReader(body))
		require.NoError(t, err)
		return s.Validate(inst)
	}
	require.NoError(t, valid(fmt.Sprintf(doc, "2026-12-10T15:43:00Z", "")))
	require.Error(t, valid(fmt.Sprintf(doc, "2026-12-10T15:43:00Z", `,"name":"Ruins Run"`)))
	require.Error(t, valid(fmt.Sprintf(doc, "yesterday", "")))
	require.Error(t, valid(strings.Replace(fmt.Sprintf(doc, "2026-12-10T15:43:00Z", ""), `"players":1,`, "", 1)))
}

func createArmsGame(t *testing.T, c *realmtest.Client, info string) {
	reply, _ := c.Call(0x54, func(w *realm.Writer) {
		c.Session(w)
		w.U16(0)
		w.U32(0)
		w.U32(0)
		w.U32(0)
		w.UTF16(info)
		w.U32(0)
		w.U32(0)
		w.UTF16(lan)
		w.U32(4001)
	})
	require.EqualValues(t, 0, reply)
}

// A logout and a new login on the same connection is a new player: the old
// started game goes, and the new one counts its host.
func TestStatsAfterReloginOnOneConnection(t *testing.T) {
	titles := start(t)
	a := titles["arms"]
	c := account(t, a, "127.0.0.2", "aria-login", "Aria")
	createArmsGame(t, c, "1,2,5,3,1|Ruins Run")
	reply, _ := c.Call(0x23, c.Session)
	require.EqualValues(t, 0, reply)
	reply, _ = c.Call(0x17, c.Session)
	require.EqualValues(t, 0, reply)
	require.EqualValues(t, 0, c.Login("aria-login", "secret1"))
	createArmsGame(t, c, "0,1,0,2,0|Second Run")
	reply, _ = c.Call(0x23, c.Session)
	require.EqualValues(t, 0, reply)

	doc, _ := fetch(t, a)
	g := doc.Games[1]
	require.Equal(t, 1, g.PlayersInLobbies)
	games := lobbies(g, "game")
	require.Len(t, games, 1, "only the new login's game")
	require.Equal(t, "game-2", games[0].ID)
	require.Equal(t, stats.Playing, games[0].State)
	require.Equal(t, 1, games[0].Players)
}
