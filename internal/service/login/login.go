// Package login is the realm sign-in service: the encryption key exchange,
// login and account creation, session IDs, logout, keep-alives, the rules
// screen and realm statistics. It owns the signed-in user records other
// services look up. docs/services/login.md describes it.
package login

import (
	"context"
	"crypto/rand"
	"errors"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// Message IDs this service owns.
const (
	MsgCreateAccount = 0x06
	MsgRealmStats    = 0x0F
	MsgLogin         = 0x16
	MsgLogout        = 0x17
	MsgTouchSession  = 0x24
	MsgEncryptionKey = 0x27
	MsgForcedLogout  = 0x41
	MsgRules         = 0x42
)

// Reply codes (upstream RequestLogin.hpp, RequestCreateAccount.hpp).
const (
	ReplySuccess        = 0
	ReplyFatal          = 1
	ReplyAccountInvalid = 4
)

// Credentials is a fixed name and password pair.
type Credentials struct{ Name, Password string }

// Options are a title's sign-in rules.
type Options struct {
	// Anonymous, when set, signs in a client that sends exactly these
	// credentials without an account (Champions of Norrath sends foo/bar).
	Anonymous *Credentials
	// Accounts verifies other credentials against the shared account store.
	Accounts bool
	// CreateAccounts allows message 0x06; without it the request fails.
	CreateAccounts bool
	// Rules is the rules screen text.
	Rules string
}

// User is a signed-in lobby session.
type User struct {
	Session *service.Session
	// SessionID is the 16-character ID the client echoes in requests and in
	// its discovery datagram.
	SessionID string
	// Account is zero for an anonymous user.
	Account int64
	// Name is the login name; Handle the chat handle (empty when anonymous).
	Name, Handle string
}

// Anonymous reports a user signed in without an account.
func (u *User) Anonymous() bool { return u.Account == 0 }

// Hook runs with Runtime.Mu held; a login hook may use Session.Storage.
type Hook func(ctx context.Context, u *User) error

// Service is the login service of one runtime.
type Service struct {
	rt      *service.Runtime
	opts    Options
	users   map[*service.Session]*User
	onLogin []Hook
	onLeave []func(*User)
}

// New registers the service's handlers.
func New(rt *service.Runtime, opts Options) *Service {
	l := &Service{rt: rt, opts: opts, users: map[*service.Session]*User{}}
	rt.Handle(MsgEncryptionKey, l.encryptionKey)
	rt.Handle(MsgLogin, l.login)
	rt.Handle(MsgCreateAccount, l.createAccount)
	rt.Handle(MsgLogout, l.logout)
	rt.Handle(MsgTouchSession, l.touch)
	rt.Handle(MsgRules, l.rules)
	rt.Handle(MsgRealmStats, l.stats)
	rt.OnClose(func(s *service.Session) {
		if u := l.users[s]; u != nil {
			l.leave(u, "disconnected")
		}
	})
	return l
}

// OnLogin adds a hook run after a successful login, before the reply.
func (l *Service) OnLogin(h Hook) { l.onLogin = append(l.onLogin, h) }

// OnLeave adds a hook run when a user logs out or disconnects.
func (l *Service) OnLeave(fn func(*User)) { l.onLeave = append(l.onLeave, fn) }

// User returns the session's signed-in user, or nil.
func (l *Service) User(s *service.Session) *User { return l.users[s] }

// BySessionID finds a signed-in user by session ID.
func (l *Service) BySessionID(id string) *User {
	for _, u := range l.users {
		if u.SessionID == id {
			return u
		}
	}
	return nil
}

// ByHandle finds a signed-in user by chat handle, ignoring case.
func (l *Service) ByHandle(handle string) *User {
	if handle == "" {
		return nil
	}
	for _, u := range l.users {
		if storage.Key(u.Handle) == storage.Key(handle) {
			return u
		}
	}
	return nil
}

// All lists the signed-in users.
func (l *Service) All() []*User {
	out := make([]*User, 0, len(l.users))
	for _, u := range l.users {
		out = append(out, u)
	}
	return out
}

// Count is the number of signed-in users.
func (l *Service) Count() int { return len(l.users) }

// Kick sends the forced-logout notice and closes the user's connection.
func (l *Service) Kick(u *User, reason string) {
	u.Session.Log.Info("user disconnected", "reason", reason)
	w := realm.Notify(MsgForcedLogout)
	w.U32(0)
	u.Session.Send(w)
	u.Session.Close()
}

func (l *Service) leave(u *User, reason string) {
	delete(l.users, u.Session)
	for _, fn := range l.onLeave {
		fn(u)
	}
	u.Session.Log.Info("user left", "reason", reason)
}

func newSessionID() string {
	const hex = "0123456789ABCDEF"
	b := make([]byte, realm.SessionIDLength)
	rand.Read(b)
	for i := range b {
		b[i] = hex[b[i]&0x0f]
	}
	return string(b)
}

func (l *Service) encryptionKey(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	w := realm.Result(req, ReplySuccess)
	w.EncryptedBytes(realm.DefaultKey[:])
	s.Send(w)
	return service.Keep, nil
}

func (l *Service) signedIn(account int64) bool {
	for _, u := range l.users {
		if account != 0 && u.Account == account {
			return true
		}
	}
	return false
}

func (l *Service) start(ctx context.Context, s *service.Session, u *User) error {
	l.users[s] = u
	s.Identify(u.Name)
	for _, h := range l.onLogin {
		if err := h(ctx, u); err != nil {
			delete(l.users, s)
			return err
		}
	}
	return nil
}

func (l *Service) login(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	name, password := req.Body.EncryptedUTF16(), req.Body.EncryptedUTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	reply := func(code uint32, sessionID string) (service.Outcome, error) {
		w := realm.Result(req, code)
		w.EncryptedUTF16(sessionID)
		w.EncryptedUTF16("UNKNOWN DUMMY STRING")
		s.Send(w)
		return service.Keep, nil
	}
	refuse := func(code uint32, reason string) (service.Outcome, error) {
		s.Log.Info("login rejected", "user", name, "reason", reason)
		return reply(code, "")
	}
	switch {
	case s.Listener != service.ListenerLobby:
		return refuse(ReplyAccountInvalid, "gateway-connection")
	case l.users[s] != nil:
		return refuse(ReplyFatal, "already-signed-in")
	case name == "" || password == "":
		return refuse(ReplyAccountInvalid, "missing-credentials")
	}
	u := &User{Session: s, SessionID: newSessionID(), Name: name}
	if a := l.opts.Anonymous; a != nil && name == a.Name && password == a.Password {
		if err := l.start(ctx, s, u); err != nil {
			return service.Close, err
		}
		s.Log.Info("login accepted", "anonymous", true)
		return reply(ReplySuccess, u.SessionID)
	}
	if !l.opts.Accounts {
		return refuse(ReplyAccountInvalid, "accounts-disabled")
	}
	if !s.AllowAuthentication() {
		s.Log.Warn("authentication throttled", "user", name)
		return reply(ReplyFatal, "")
	}
	var account storage.Account
	var ok bool
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		account, ok, err = l.rt.Store.VerifyAccount(ctx, name, password)
		return err
	})
	switch {
	case err != nil:
		s.Log.Error("login failed", "user", name, "err", err)
		return reply(ReplyFatal, "")
	case s.Closed():
		return service.Close, nil
	case !ok:
		return refuse(ReplyAccountInvalid, "bad-credentials")
	case l.signedIn(account.ID) || l.users[s] != nil:
		return refuse(ReplyFatal, "account-in-use")
	}
	u.Account, u.Name, u.Handle = account.ID, account.Name, account.Handle
	if err := l.start(ctx, s, u); err != nil {
		return service.Close, err
	}
	s.Log.Info("login accepted", "handle", u.Handle)
	return reply(ReplySuccess, u.SessionID)
}

func (l *Service) createAccount(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	r := req.Body
	name, password := r.EncryptedUTF16(), r.EncryptedUTF16()
	email, birth := r.EncryptedUTF16(), r.EncryptedUTF16() // required, not stored
	handle := r.EncryptedUTF16()
	if err := r.Err(); err != nil {
		return service.Close, err
	}
	reply := func(code uint32, sessionID string) (service.Outcome, error) {
		w := realm.Result(req, code)
		w.EncryptedUTF16(sessionID)
		s.Send(w)
		return service.Keep, nil
	}
	refuse := func(reason string) (service.Outcome, error) {
		s.Log.Info("account refused", "user", name, "handle", handle, "reason", reason)
		return reply(ReplyFatal, "")
	}
	switch {
	case !l.opts.CreateAccounts || s.Listener != service.ListenerLobby:
		return refuse("not-offered")
	case l.users[s] != nil:
		return refuse("already-signed-in")
	case name == "" || password == "" || email == "" || birth == "" || handle == "":
		return refuse("missing-field")
	}
	if problem := storage.CreationProblem(name, password, handle); problem != "" {
		return refuse("invalid-" + problem)
	}
	if !s.AllowAuthentication() {
		s.Log.Warn("authentication throttled", "user", name)
		return reply(ReplyFatal, "")
	}
	var account storage.Account
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		account, err = l.rt.Store.CreateAccount(ctx, name, password, handle)
		return err
	})
	switch {
	case errors.Is(err, storage.ErrNameTaken):
		return refuse("name-taken")
	case errors.Is(err, storage.ErrHandleTaken):
		return refuse("handle-taken")
	case err != nil:
		s.Log.Error("account creation failed", "user", name, "err", err)
		return reply(ReplyFatal, "")
	case s.Closed():
		return service.Close, nil
	case l.users[s] != nil:
		return refuse("already-signed-in")
	}
	u := &User{Session: s, SessionID: newSessionID(), Account: account.ID, Name: account.Name, Handle: account.Handle}
	if err := l.start(ctx, s, u); err != nil {
		return service.Close, err
	}
	s.Log.Info("account created", "handle", u.Handle)
	return reply(ReplySuccess, u.SessionID)
}

func (l *Service) logout(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	if u := l.users[s]; u != nil {
		l.leave(u, "logout")
	}
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

func (l *Service) touch(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	s.Send(realm.Result(req, ReplySuccess))
	return service.Keep, nil
}

func (l *Service) rules(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	w := realm.Result(req, ReplySuccess)
	if s.Listener != service.ListenerLobby {
		w.UTF16("")
	} else {
		w.UTF16(l.opts.Rules)
	}
	s.Send(w)
	return service.Keep, nil
}

// stats reports signed-in users; upstream sends zero for the other seven
// counters, which the game does not appear to show.
func (l *Service) stats(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	w := realm.Result(req, ReplySuccess)
	w.U32(uint32(len(l.users)))
	for range 7 {
		w.U32(0)
	}
	s.Send(w)
	return service.Keep, nil
}
