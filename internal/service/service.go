// Package service is the framework Sol's services are built on: one Runtime
// per title holds its services, sessions and state lock (Runtime.Mu), released
// only around storage calls. docs/architecture.md describes it.
package service

import (
	"context"
	"fmt"
	"log/slog"
	"net/netip"
	"sync"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/game"
	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// Access is the process-wide resource policy (internal/app.AccessPolicy).
type Access interface {
	AllowAuthentication(ip string) bool
	// HashSlot limits concurrent password hashing.
	HashSlot(ctx context.Context) (release func(), err error)
}

// Runtime is one title's set of services and its shared state lock.
type Runtime struct {
	// Mu guards every service's state in this runtime.
	Mu    sync.Mutex
	Info  *game.Info
	Store storage.Store
	Log   *slog.Logger
	Now   func() time.Time
	// Advertise is the server address given to clients (lobby, discovery).
	Advertise netip.Addr
	// Access is optional (nil in many tests).
	Access Access
	// Timeout is a connection's idle limit.
	Timeout time.Duration

	handlers map[uint16][]Handler
	closers  []func(*Session)
	openers  []func(*Session)
}

// Outcome is a handler's decision.
type Outcome uint8

const (
	// Pass lets the next handler registered for the message try it.
	Pass Outcome = iota
	// Keep marks the message handled; the connection stays open.
	Keep
	// Close marks the message handled and closes the connection once its
	// replies are sent.
	Close
)

// Handler handles one request on a session with Runtime.Mu held. An error
// rejects the message and closes the connection.
type Handler func(ctx context.Context, s *Session, req *realm.Request) (Outcome, error)

// NewRuntime creates an empty runtime; services register into it.
func NewRuntime(info *game.Info, store storage.Store, log *slog.Logger) *Runtime {
	if log == nil {
		log = slog.Default()
	}
	return &Runtime{
		Info: info, Store: store, Log: log, Now: time.Now, Timeout: 30 * time.Second,
		handlers: map[uint16][]Handler{},
	}
}

// Handle registers a handler for one message ID. Handlers for the same ID
// run in registration order until one does not Pass.
func (rt *Runtime) Handle(id uint16, h Handler) { rt.handlers[id] = append(rt.handlers[id], h) }

// Handles reports whether any handler is registered for id.
func (rt *Runtime) Handles(id uint16) bool { return len(rt.handlers[id]) > 0 }

// OnOpen registers a hook run (with Mu held) when a session starts.
func (rt *Runtime) OnOpen(fn func(*Session)) { rt.openers = append(rt.openers, fn) }

// OnClose registers a hook run (with Mu held) when a session ends, in
// registration order: services clean up in the order they were composed.
func (rt *Runtime) OnClose(fn func(*Session)) { rt.closers = append(rt.closers, fn) }

// dispatch runs a request through its handlers. An unknown ID is logged and
// ignored, as upstream LobbyServer::HandleRequest does.
func (rt *Runtime) dispatch(ctx context.Context, s *Session, req *realm.Request) (bool, error) {
	for _, h := range rt.handlers[req.ID] {
		outcome, err := h(ctx, s, req)
		if err != nil {
			return false, err
		}
		switch outcome {
		case Keep:
			return true, nil
		case Close:
			return false, nil
		}
	}
	s.Log.Info("unhandled message", "type", fmt.Sprintf("0x%02x", req.ID), "listener", s.Listener)
	return true, nil
}
