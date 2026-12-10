package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
)

// Listener names, logged as listener and kept in Session.Listener.
const (
	ListenerGateway = "gateway"
	ListenerLobby   = "lobby"
)

// Session is one TCP connection. Its fields and every service's per-session
// state are guarded by Runtime.Mu.
type Session struct {
	RT *Runtime
	// ID is a short connection identifier, logged as conn on every line.
	ID string
	// Log carries conn, ip and port, and user once the client identifies
	// itself (Identify). See docs/logging.md.
	Log      *slog.Logger
	Peer     netip.Addr
	PeerAddr string
	// Listener is ListenerGateway or ListenerLobby.
	Listener string

	values  map[any]any
	out     *outbox
	conn    net.Conn
	closed  bool
	closing bool
	baseLog *slog.Logger
	opened  time.Time
}

var connections atomic.Uint64

// NextConnID allocates a process-wide connection ID for logs (conn).
func NextConnID() string { return strconv.FormatUint(connections.Add(1), 36) }

// Identify attaches the account name to every later log line of this session.
func (s *Session) Identify(name string) {
	if name != "" {
		s.Log = s.baseLog.With("user", name)
	}
}

// Key identifies one service's per-session state of type T.
type Key[T any] struct{ name string }

func NewKey[T any](name string) *Key[T] { return &Key[T]{name} }

// State returns the session's value for key, creating a zero value first.
func State[T any](s *Session, key *Key[T]) *T {
	if v, ok := s.values[key]; ok {
		return v.(*T)
	}
	v := new(T)
	s.values[key] = v
	return v
}

// Send frames and queues a message. It reports false when the connection is
// closed or was dropped for not reading its replies.
func (s *Session) Send(w *realm.Writer) bool {
	ok, overflow := s.out.push(realm.Frame(w.Body()))
	if overflow {
		s.Log.Warn("send backlog exceeded; disconnecting", "limit", BacklogLimit)
	}
	return ok
}

// Close ends the connection once queued messages are sent; the session's
// close hooks run as for any other end.
func (s *Session) Close() {
	if s.closing || s.closed {
		return
	}
	s.closing = true
	out, conn := s.out, s.conn
	go func() {
		out.close()
		conn.Close()
	}()
}

// Closed reports a session whose connection has ended or is ending.
func (s *Session) Closed() bool { return s.closed || s.closing }

// Unlocked runs op with Runtime.Mu released. State read before the call may
// change while it runs.
func (s *Session) Unlocked(ctx context.Context, op func(context.Context) error) error {
	s.RT.Mu.Unlock()
	defer s.RT.Mu.Lock()
	return op(ctx)
}

// Storage runs a storage operation unlocked and within the access policy's
// hashing slots.
func (s *Session) Storage(ctx context.Context, op func(context.Context) error) error {
	return s.Unlocked(ctx, func(ctx context.Context) error {
		if s.RT.Access != nil {
			release, err := s.RT.Access.HashSlot(ctx)
			if err != nil {
				return err
			}
			defer release()
		}
		return op(ctx)
	})
}

// AllowAuthentication applies the per-IP authentication rate limit.
func (s *Session) AllowAuthentication() bool {
	return s.RT.Access == nil || s.RT.Access.AllowAuthentication(s.Peer.String())
}

// Admit gates a new connection by source IP and returns its release.
type Admit func(ip string) (release func(), ok bool)

// Serve accepts connections on one listener until ctx ends or Accept fails,
// then closes the listener and its sessions and waits for them.
func (rt *Runtime) Serve(ctx context.Context, listener net.Listener, name string, admit Admit) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	var wg sync.WaitGroup
	defer func() {
		stop()
		cancel()
		listener.Close()
		wg.Wait()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return err
		}
		release := func() {}
		if admit != nil {
			r, ok := admit(addrOf(conn.RemoteAddr()).Addr().String())
			if !ok {
				conn.Close()
				continue
			}
			release = r
		}
		wg.Go(func() {
			defer release()
			rt.ServeConn(ctx, conn, name)
		})
	}
}

func addrOf(addr net.Addr) netip.AddrPort {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		ap := tcp.AddrPort()
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	ap, _ := netip.ParseAddrPort(addr.String())
	return ap
}

// ServeConn handles one connection until it closes.
func (rt *Runtime) ServeConn(ctx context.Context, conn net.Conn, listener string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	out := newOutbox(conn)
	go out.run()
	remote := addrOf(conn.RemoteAddr())
	s := &Session{
		RT: rt, ID: NextConnID(), Peer: remote.Addr(), PeerAddr: remote.String(), Listener: listener,
		values: map[any]any{}, out: out, conn: conn, opened: time.Now(),
	}
	s.baseLog = rt.Log.With("conn", s.ID, "ip", s.Peer.String(), "port", int(remote.Port()))
	s.Log = s.baseLog
	rt.Mu.Lock()
	s.Log.Info("connection opened", "listener", listener, "local_port", int(addrOf(conn.LocalAddr()).Port()))
	for _, open := range rt.openers {
		open(s)
	}
	rt.Mu.Unlock()
	reason := "closed"
	for {
		conn.SetReadDeadline(time.Now().Add(rt.Timeout))
		body, err := realm.ReadFrame(conn, realm.MaxFrame)
		if err != nil {
			reason = errorKind(err)
			break
		}
		if len(body) == 0 {
			// Return to Arms sends empty frames as keep-alives; upstream skips them.
			continue
		}
		req, err := realm.ParseRequest(body)
		if err != nil {
			reason = err.Error()
			break
		}
		s.Log.Debug("frame", "type", fmt.Sprintf("0x%02x", req.ID), "size", len(body), "version", req.Version)
		rt.Mu.Lock()
		keep, err := rt.dispatch(ctx, s, req)
		closing := s.closing
		rt.Mu.Unlock()
		if err != nil {
			reason = err.Error()
			s.Log.Info("message rejected", "type", fmt.Sprintf("0x%02x", req.ID), "reason", reason)
		}
		if !keep || closing {
			if keep {
				reason = "server closed"
			}
			break
		}
	}
	rt.Mu.Lock()
	s.Log.Info("connection closed", "reason", reason, "duration_ms", time.Since(s.opened).Milliseconds())
	s.closed = true
	for _, closer := range rt.closers {
		closer(s)
	}
	rt.Mu.Unlock()
	out.close()
	conn.Close()
}

func errorKind(err error) string {
	var ne net.Error
	switch {
	case errors.As(err, &ne) && ne.Timeout():
		return "timeout"
	case errors.Is(err, net.ErrClosed), errors.Is(err, io.EOF):
		return "closed"
	default:
		return err.Error()
	}
}
