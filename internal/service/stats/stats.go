// Package stats is the public, read-only stats document served at
// GET /api/v1/stats (docs/stats-api.md): per enabled title, player counts and
// each lobby's state and settings. It never carries names, addresses, message
// text or character data.
package stats

import (
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
)

// Schema names the document's version.
const Schema = "revival-stats/v1"

// Lobby states.
const (
	Waiting = "waiting"
	Playing = "playing"
)

// maxText bounds game_type and map, in characters.
const maxText = 128

var attributeKey = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

// Document is the whole response.
type Document struct {
	Schema      string  `json:"schema"`
	Service     string  `json:"service"`
	GeneratedAt string  `json:"generated_at"`
	Games       []Title `json:"games"`
}

// Title is one enabled title.
type Title struct {
	Slug             string  `json:"slug"`
	Name             string  `json:"name"`
	Platform         string  `json:"platform"`
	PlayersOnline    int     `json:"players_online"`
	PlayersInLobbies int     `json:"players_in_lobbies"`
	Lobbies          []Lobby `json:"lobbies"`
}

// Lobby is one room or game. ID is opaque and never derived from a name.
type Lobby struct {
	ID         string         `json:"id"`
	State      string         `json:"state"`
	Players    int            `json:"players"`
	MaxPlayers *int           `json:"max_players"`
	GameType   *string        `json:"game_type"`
	Map        *string        `json:"map"`
	Attributes map[string]any `json:"attributes"`
	StartedAt  *string        `json:"started_at"`
}

// Users is the login service as stats uses it.
type Users interface {
	All() []*login.User
}

// Source is a service whose rooms or games are lobbies.
type Source interface {
	Lobbies() []Lobby
	// Occupies reports whether u is in one of the source's lobbies.
	Occupies(u *login.User) bool
}

// Collect snapshots one title. Call it with the title's Runtime.Mu held.
func Collect(info *game.Info, users Users, sources ...Source) Title {
	out := Title{Slug: info.Slug, Name: info.DisplayName, Platform: info.Platform, Lobbies: []Lobby{}}
	for _, s := range sources {
		for _, l := range s.Lobbies() {
			out.Lobbies = append(out.Lobbies, clean(l))
		}
	}
	// Lobbies first: it settles which games are listed before Occupies counts.
	all := users.All()
	out.PlayersOnline = len(all)
	for _, u := range all {
		for _, s := range sources {
			if s.Occupies(u) {
				out.PlayersInLobbies++
				break
			}
		}
	}
	return out
}

// clean holds a lobby to the schema: bounded text, valid attribute keys and
// values, no negative counts.
func clean(l Lobby) Lobby {
	l.Players = max(l.Players, 0)
	if l.MaxPlayers != nil && *l.MaxPlayers < 1 {
		l.MaxPlayers = nil
	}
	l.GameType, l.Map = bound(l.GameType), bound(l.Map)
	attrs := make(map[string]any, len(l.Attributes))
	for k, v := range l.Attributes {
		switch v.(type) {
		case string, bool, int, int64, float64:
			if attributeKey.MatchString(k) {
				attrs[k] = v
			}
		}
	}
	l.Attributes = attrs
	return l
}

func bound(s *string) *string {
	if s == nil {
		return nil
	}
	return Text(*s)
}

// Text is s for a nullable text field: nil when empty, cut to 128 characters.
func Text(s string) *string {
	if !utf8.ValidString(s) {
		return nil
	}
	if r := []rune(s); len(r) > maxText {
		s = string(r[:maxText])
	}
	if s == "" {
		return nil
	}
	return &s
}

// Int is n for a nullable number field.
func Int(n int) *int { return &n }

// Time is t for a nullable time field: UTC RFC 3339, nil when zero.
func Time(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := Timestamp(t)
	return &s
}

// Timestamp formats t as UTC RFC 3339 to the second.
func Timestamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }
