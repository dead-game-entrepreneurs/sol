// Package social is friends, ignores, presence and instant messages between
// signed-in account holders, addressed by chat handle. docs/services/social.md
// describes it.
package social

import (
	"context"
	"errors"
	"slices"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// Message IDs this service owns.
const (
	MsgAddFriend         = 0x01
	MsgAddIgnore         = 0x02
	MsgRemoveFriend      = 0x1C
	MsgRemoveIgnore      = 0x1D
	MsgSendMessage       = 0x21
	MsgFriendStatus      = 0x2F
	MsgInstantMessage    = 0x30
	MsgSocialListInitial = 0x61
	MsgSocialListUpdate  = 0x62
)

// Reply codes (upstream RequestAddFriend.hpp, RequestAddIgnore.hpp,
// RequestSendInstantMessage.hpp).
const (
	ReplySuccess         = 0
	ReplyFatal           = 1
	ReplyDatabase        = 2
	ReplyUserIgnored     = 19 // also "friend is ignoring you"
	ReplyInvalid         = 20
	ReplyFriendDuplicate = 21
	ReplyIgnoreFriend    = 24
	ReplyIgnoreDuplicate = 25
)

// Users is the login service as social uses it.
type Users interface {
	User(*service.Session) *login.User
	ByHandle(string) *login.User
	All() []*login.User
	OnLogin(login.Hook)
	OnLeave(func(*login.User))
}

// Options are a title's social rules.
type Options struct {
	// Lists registers the social list requests (0x61, 0x62).
	Lists bool
}

type lists struct{ friends, ignores []string }

// Service is the social service of one runtime.
type Service struct {
	rt    *service.Runtime
	users Users
	key   *service.Key[lists]
}

// New registers the service's handlers and login hooks.
func New(rt *service.Runtime, users Users, opts Options) *Service {
	so := &Service{rt: rt, users: users, key: service.NewKey[lists]("social")}
	users.OnLogin(so.loaded)
	users.OnLeave(func(u *login.User) { so.announce(u, false) })
	rt.Handle(MsgAddFriend, so.addFriend)
	rt.Handle(MsgAddIgnore, so.addIgnore)
	rt.Handle(MsgRemoveFriend, so.removeFriend)
	rt.Handle(MsgRemoveIgnore, so.removeIgnore)
	rt.Handle(MsgSendMessage, so.message)
	if opts.Lists {
		rt.Handle(MsgSocialListInitial, so.list(true))
		rt.Handle(MsgSocialListUpdate, so.list(false))
	}
	return so
}

func has(list []string, handle string) bool {
	return slices.ContainsFunc(list, func(h string) bool { return storage.Key(h) == storage.Key(handle) })
}

// Ignores reports whether viewer ignores handle.
func (so *Service) Ignores(viewer *login.User, handle string) bool {
	return has(service.State(viewer.Session, so.key).ignores, handle)
}

func (so *Service) loaded(ctx context.Context, u *login.User) error {
	if u.Anonymous() {
		return nil
	}
	var friends, ignores []string
	err := u.Session.Storage(ctx, func(ctx context.Context) (err error) {
		if friends, err = so.rt.Store.Friends(ctx, u.Account); err == nil {
			ignores, err = so.rt.Store.Ignores(ctx, u.Account)
		}
		return err
	})
	if err != nil {
		return err
	}
	*service.State(u.Session, so.key) = lists{friends, ignores}
	so.announce(u, true)
	return nil
}

// announce tells the signed-in players who list u as a friend that u signed
// in or out. Upstream told the players in u's own list instead.
func (so *Service) announce(u *login.User, online bool) {
	if u.Handle == "" {
		return
	}
	w := realm.Notify(MsgFriendStatus)
	w.UTF16(u.Handle)
	status := uint8(0)
	if online {
		status = 1
	}
	w.U8(status)
	for _, f := range so.users.All() {
		if f != u && has(service.State(f.Session, so.key).friends, u.Handle) {
			f.Session.Send(w)
		}
	}
}

// request decodes the session ID and handle every social request carries.
func request(req *realm.Request) (string, error) {
	req.Body.EncryptedUTF16()
	handle := req.Body.UTF16()
	return handle, req.Body.Err()
}

func reply(s *service.Session, req *realm.Request, code uint32) (service.Outcome, error) {
	s.Send(realm.Result(req, code))
	return service.Keep, nil
}

func (so *Service) addFriend(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	handle, err := request(req)
	if err != nil {
		return service.Close, err
	}
	u := so.users.User(s)
	if u == nil || u.Anonymous() {
		return reply(s, req, ReplyFatal)
	}
	st := service.State(s, so.key)
	if has(st.friends, handle) {
		return reply(s, req, ReplyFriendDuplicate)
	}
	target := so.users.ByHandle(handle)
	if target == nil || target == u || target.Anonymous() {
		return reply(s, req, ReplyInvalid)
	}
	if so.Ignores(target, u.Handle) {
		return reply(s, req, ReplyUserIgnored)
	}
	name := target.Handle
	err = s.Storage(ctx, func(ctx context.Context) error { return so.rt.Store.AddFriend(ctx, u.Account, name) })
	if err != nil {
		if !errors.Is(err, storage.ErrLimit) {
			s.Log.Error("friend not saved", "friend", name, "err", err)
		}
		return reply(s, req, ReplyDatabase)
	}
	if !has(st.friends, name) {
		st.friends = append(st.friends, name)
	}
	s.Log.Info("friend added", "friend", name)
	return reply(s, req, ReplySuccess)
}

func (so *Service) addIgnore(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	handle, err := request(req)
	if err != nil {
		return service.Close, err
	}
	u := so.users.User(s)
	if u == nil || u.Anonymous() {
		return reply(s, req, ReplyFatal)
	}
	st := service.State(s, so.key)
	switch {
	case has(st.friends, handle):
		return reply(s, req, ReplyIgnoreFriend)
	case has(st.ignores, handle):
		return reply(s, req, ReplyIgnoreDuplicate)
	}
	target := so.users.ByHandle(handle)
	if target == nil || target == u || target.Anonymous() {
		return reply(s, req, ReplyInvalid)
	}
	name := target.Handle
	err = s.Storage(ctx, func(ctx context.Context) error { return so.rt.Store.AddIgnore(ctx, u.Account, name) })
	if err != nil {
		if !errors.Is(err, storage.ErrLimit) {
			s.Log.Error("ignore not saved", "player", name, "err", err)
		}
		return reply(s, req, ReplyDatabase)
	}
	if !has(st.ignores, name) {
		st.ignores = append(st.ignores, name)
	}
	s.Log.Info("player ignored", "player", name)
	return reply(s, req, ReplySuccess)
}

func (so *Service) remove(ctx context.Context, s *service.Session, req *realm.Request, friends bool) (service.Outcome, error) {
	handle, err := request(req)
	if err != nil {
		return service.Close, err
	}
	u := so.users.User(s)
	if u == nil || u.Anonymous() {
		return reply(s, req, ReplyFatal)
	}
	st := service.State(s, so.key)
	list := &st.ignores
	op := so.rt.Store.RemoveIgnore
	if friends {
		list, op = &st.friends, so.rt.Store.RemoveFriend
	}
	i := slices.IndexFunc(*list, func(h string) bool { return storage.Key(h) == storage.Key(handle) })
	if i < 0 {
		return reply(s, req, ReplyInvalid)
	}
	err = s.Storage(ctx, func(ctx context.Context) error {
		_, err := op(ctx, u.Account, handle)
		return err
	})
	if err != nil {
		s.Log.Error("social list not saved", "player", handle, "err", err)
		return reply(s, req, ReplyDatabase)
	}
	if i = slices.IndexFunc(*list, func(h string) bool { return storage.Key(h) == storage.Key(handle) }); i >= 0 {
		*list = slices.Delete(*list, i, i+1)
	}
	if friends {
		s.Log.Info("friend removed", "friend", handle)
	} else {
		s.Log.Info("player unignored", "player", handle)
	}
	return reply(s, req, ReplySuccess)
}

func (so *Service) removeFriend(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	return so.remove(ctx, s, req, true)
}

func (so *Service) removeIgnore(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	return so.remove(ctx, s, req, false)
}

func (so *Service) message(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	handle, text := req.Body.UTF16(), req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := so.users.User(s)
	target := so.users.ByHandle(handle)
	if u == nil || u.Handle == "" || target == nil {
		return reply(s, req, 1)
	}
	if so.Ignores(target, u.Handle) {
		return reply(s, req, ReplyUserIgnored)
	}
	w := realm.Notify(MsgInstantMessage)
	w.UTF16(u.Handle)
	w.UTF16(text)
	target.Session.Send(w)
	s.Log.Info("message sent", "to", target.Handle)
	return reply(s, req, ReplySuccess)
}

// list answers 0x61 and 0x62. The initial list has a middle list whose use is
// unknown; upstream fills it with one placeholder, which Sol keeps.
func (so *Service) list(initial bool) service.Handler {
	return func(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
		w := realm.Result(req, ReplySuccess)
		var st lists
		if u := so.users.User(s); u != nil {
			st = *service.State(s, so.key)
		}
		w.U32(uint32(len(st.friends)))
		for _, h := range st.friends {
			w.UTF16(h)
		}
		if initial {
			w.U32(1)
			w.UTF16("String_2")
		}
		w.U32(uint32(len(st.ignores)))
		for _, h := range st.ignores {
			w.UTF16(h)
		}
		s.Send(w)
		return service.Keep, nil
	}
}
