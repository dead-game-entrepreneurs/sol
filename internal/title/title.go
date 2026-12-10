// Package title composes a title's Definition (internal/games/<slug>) into one
// runtime, in the order of docs/architecture.md#services.
package title

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/characters"
	"github.com/dead-game-entrepreneurs/sol/internal/service/games"
	"github.com/dead-game-entrepreneurs/sol/internal/service/gateway"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/service/relay"
	"github.com/dead-game-entrepreneurs/sol/internal/service/rooms"
	"github.com/dead-game-entrepreneurs/sol/internal/service/social"
	"github.com/dead-game-entrepreneurs/sol/internal/service/stats"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// Env is what a title's Build receives.
type Env struct {
	// Info is the title's identity after configuration overrides.
	Info  game.Info
	Store storage.Store
	Log   *slog.Logger
}

// Services is a title's composition. A nil pointer leaves the service out.
type Services struct {
	Gateway    gateway.Options
	Login      login.Options
	Social     *social.Options
	Rooms      *rooms.Options
	Games      games.Options
	Characters *characters.Options
	// Connectivity is mandatory: how players reach each other's games.
	Connectivity Connectivity
}

// Connectivity is how a title's players reach each other's games; peer-hosted
// titles need a relay codec (docs/services/relay.md#connectivity-and-modes).
type Connectivity struct {
	// Relay is the title's relay codec.
	Relay relay.Codec
}

// Validate requires a relay codec.
func (c Connectivity) Validate() error {
	if c.Relay == nil {
		return errors.New("a peer-hosted title needs a relay codec")
	}
	return nil
}

// Mode resolves SOL_<SLUG>_RELAY_MODE ("" when unset means relay). No title
// declares a direct-connection failure signal, so adaptive is refused.
func (c Connectivity) Mode(slug, requested string) (relay.Mode, error) {
	name := "SOL_" + strings.ToUpper(slug) + "_RELAY_MODE"
	if requested == "" {
		return relay.ModeRelay, nil
	}
	mode, err := relay.ParseMode(requested)
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	if mode == relay.ModeAdaptive {
		return "", fmt.Errorf("%s: %s has no documented direct-connection failure signal; use relay or direct", name, slug)
	}
	return mode, nil
}

// Definition registers a title in cmd/sol.
type Definition struct {
	Info  game.Info
	Build func(Env) (Services, error)
}

// Runtime is an assembled title: the runtime and the services internal/server
// wires to listeners. Absent services are nil.
type Runtime struct {
	RT         *service.Runtime
	Services   Services
	Login      *login.Service
	Social     *social.Service
	Rooms      *rooms.Service
	Games      *games.Service
	Characters *characters.Service
}

// Assemble builds services into rt; the caller attaches the relay
// (Games.AttachRelay) once the operator's mode is known.
func Assemble(rt *service.Runtime, svcs Services) (*Runtime, error) {
	if err := svcs.Connectivity.Validate(); err != nil {
		return nil, fmt.Errorf("title %s: %w", rt.Info.Slug, err)
	}
	out := &Runtime{RT: rt, Services: svcs}
	gateway.New(rt, svcs.Gateway)
	out.Login = login.New(rt, svcs.Login)
	var ignorer rooms.Ignorer
	if svcs.Social != nil {
		out.Social = social.New(rt, out.Login, *svcs.Social)
		ignorer = out.Social
	}
	var chat games.Rooms
	if svcs.Rooms != nil {
		out.Rooms = rooms.New(rt, out.Login, ignorer, *svcs.Rooms)
		chat = out.Rooms
	}
	g, err := games.New(rt, out.Login, chat, svcs.Games)
	if err != nil {
		return nil, fmt.Errorf("title %s: %w", rt.Info.Slug, err)
	}
	out.Games = g
	if svcs.Characters != nil {
		out.Characters = characters.New(rt, out.Login, g, *svcs.Characters)
	}
	return out, nil
}

// Names lists the composed services for the startup log.
func (t *Runtime) Names() []string {
	names := []string{"gateway", "login"}
	if t.Social != nil {
		names = append(names, "social")
	}
	if t.Rooms != nil {
		names = append(names, "rooms")
	}
	names = append(names, "games", "discovery")
	if t.Characters != nil {
		names = append(names, "characters")
	}
	return names
}

// Stats snapshots the title for the stats document: its rooms and games are
// its lobbies. Call it with RT.Mu held.
func (t *Runtime) Stats() stats.Title {
	var sources []stats.Source
	if t.Rooms != nil {
		sources = append(sources, t.Rooms)
	}
	sources = append(sources, t.Games)
	return stats.Collect(t.RT.Info, t.Login, sources...)
}
