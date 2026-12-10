// Package gateway answers the client's first connection: it tells the client
// which address and port the title's lobby listens on. docs/services/gateway.md
// describes it.
package gateway

import (
	"context"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
)

// MsgServerAddress asks for the lobby address (upstream RequestGetServerAddress).
const MsgServerAddress = 0x43

// Options are a title's gateway rules.
type Options struct {
	// AddressForm is how the lobby address string is encoded.
	AddressForm realm.StringForm
}

// New registers the gateway handler. It answers on every listener, as
// upstream did.
func New(rt *service.Runtime, opts Options) {
	rt.Handle(MsgServerAddress, func(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
		w := realm.Result(req, 0)
		w.String(opts.AddressForm, rt.Advertise.String())
		w.U32(uint32(rt.Info.LobbyPort))
		s.Send(w)
		s.Log.Info("lobby address sent", "lobby_port", rt.Info.LobbyPort)
		return service.Keep, nil
	})
}
