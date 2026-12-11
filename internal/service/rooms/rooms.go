// Package rooms is lobby chat: fixed public rooms and private rooms that game
// hosts open for their party. docs/services/rooms.md describes it.
package rooms

import (
	"context"
	"slices"
	"strconv"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/service/stats"
)

// Message IDs this service owns.
const (
	MsgCreatePrivateRoom = 0x09
	MsgEnterRoom         = 0x0C
	MsgPublicRooms       = 0x0E
	MsgGetRoom           = 0x11
	MsgLeaveRoom         = 0x15
	MsgSendRoomMessage   = 0x22
	MsgRoomMessage       = 0x3D
)

// Reply codes (upstream RequestEnterRoom.hpp).
const (
	ReplySuccess = 0
	ReplyError   = 1
)

// MaxRoomName bounds a private room name, in characters.
const MaxRoomName = 64

// Users is the login service as rooms uses it.
type Users interface {
	User(*service.Session) *login.User
	OnLeave(func(*login.User))
}

// Ignorer reports whether viewer ignores handle (the social service).
type Ignorer interface {
	Ignores(viewer *login.User, handle string) bool
}

// Options are a title's chat rules.
type Options struct {
	// Public are the fixed public room names (upstream ChatRoomManager).
	Public []string
}

// Room is one chat room.
type Room struct {
	Name    string
	Banner  string
	Private bool
	Members []*login.User
	// id identifies the room in the stats document.
	id uint32
}

type membership struct{ public, private *Room }

// Service is the chat service of one runtime.
type Service struct {
	rt      *service.Runtime
	users   Users
	ignorer Ignorer
	rooms   []*Room
	key     *service.Key[membership]
	next    uint32
}

// New registers the service's handlers. ignorer may be nil.
func New(rt *service.Runtime, users Users, ignorer Ignorer, opts Options) *Service {
	r := &Service{rt: rt, users: users, ignorer: ignorer, key: service.NewKey[membership]("rooms")}
	for _, name := range opts.Public {
		r.add(&Room{Name: name})
	}
	users.OnLeave(func(u *login.User) {
		m := service.State(u.Session, r.key)
		if m.public != nil {
			r.leave(u, m.public)
		}
		if m.private != nil {
			r.leave(u, m.private)
		}
	})
	rt.Handle(MsgPublicRooms, r.publicRooms)
	rt.Handle(MsgEnterRoom, r.enter)
	rt.Handle(MsgCreatePrivateRoom, r.create)
	rt.Handle(MsgGetRoom, r.get)
	rt.Handle(MsgLeaveRoom, r.leaveRequest)
	rt.Handle(MsgSendRoomMessage, r.send)
	return r
}

// Find returns the room with name, or nil.
func (r *Service) Find(name string) *Room {
	if name == "" {
		return nil
	}
	for _, room := range r.rooms {
		if room.Name == name {
			return room
		}
	}
	return nil
}

func (r *Service) add(room *Room) {
	r.next++
	room.id = r.next
	r.rooms = append(r.rooms, room)
}

// Lobbies lists the rooms for the stats document: private rooms and the
// occupied public ones (docs/stats-api.md). Call it with Runtime.Mu held.
func (r *Service) Lobbies() []stats.Lobby {
	out := make([]stats.Lobby, 0, len(r.rooms))
	for _, room := range r.rooms {
		if !room.Private && len(room.Members) == 0 {
			continue
		}
		kind := "public_room"
		if room.Private {
			kind = "private_room"
		}
		out = append(out, stats.Lobby{ID: "room-" + strconv.FormatUint(uint64(room.id), 10),
			State: stats.Waiting, Players: len(room.Members), Attributes: map[string]any{"kind": kind}})
	}
	return out
}

// Occupies reports whether u is in a room.
func (r *Service) Occupies(u *login.User) bool {
	m := service.State(u.Session, r.key)
	return m.public != nil || m.private != nil
}

func (r *Service) leave(u *login.User, room *Room) {
	m := service.State(u.Session, r.key)
	room.Members = slices.DeleteFunc(room.Members, func(x *login.User) bool { return x == u })
	if room.Private {
		m.private = nil
		if len(room.Members) == 0 {
			r.remove(room)
		}
	} else {
		m.public = nil
	}
	u.Session.Log.Info("room left", "room", room.Name)
}

func (r *Service) remove(room *Room) {
	r.rooms = slices.DeleteFunc(r.rooms, func(x *Room) bool { return x == room })
	r.rt.Log.Debug("private room removed", "room", room.Name)
}

// LeavePrivate takes u out of its private room, if any.
func (r *Service) LeavePrivate(u *login.User) {
	if m := service.State(u.Session, r.key); m.private != nil {
		r.leave(u, m.private)
	}
}

// ClosePrivate removes a private room (a game that started), if it exists.
func (r *Service) ClosePrivate(name string) {
	room := r.Find(name)
	if room == nil || !room.Private {
		return
	}
	for _, u := range room.Members {
		service.State(u.Session, r.key).private = nil
	}
	r.remove(room)
	r.rt.Log.Info("room closed", "room", name)
}

// Broadcast sends a room message from handle ("" for the server) to every
// member who does not ignore handle.
func (r *Service) Broadcast(room *Room, handle, text string) {
	w := realm.Notify(MsgRoomMessage)
	w.UTF16(room.Name)
	w.UTF16(handle)
	w.UTF16(text)
	for _, m := range room.Members {
		if handle != "" && r.ignorer != nil && r.ignorer.Ignores(m, handle) {
			continue
		}
		m.Session.Send(w)
	}
}

func reply(s *service.Session, req *realm.Request, code uint32) (service.Outcome, error) {
	s.Send(realm.Result(req, code))
	return service.Keep, nil
}

func writeRoom(w *realm.Writer, room *Room) {
	w.UTF16(room.Name)
	w.UTF16(room.Banner)
	w.U32(uint32(len(room.Members)))
	for _, m := range room.Members {
		w.UTF16(m.Handle)
	}
	w.U32(0) // moderators: upstream never adds any
}

// publicRooms lists the public rooms. The second to fourth lists are
// unknown; upstream sends "UNKNOWN", 88 and 99 for each room, kept here.
func (r *Service) publicRooms(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	var public []*Room
	for _, room := range r.rooms {
		if !room.Private {
			public = append(public, room)
		}
	}
	w := realm.Result(req, ReplySuccess)
	n := uint32(len(public))
	w.U32(n)
	for _, room := range public {
		w.UTF16(room.Name)
	}
	w.U32(n)
	for range public {
		w.UTF16("UNKNOWN")
	}
	w.U32(n)
	for range public {
		w.U32(88)
	}
	w.U32(n)
	for range public {
		w.U32(99)
	}
	s.Send(w)
	return service.Keep, nil
}

func (r *Service) enter(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name := req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := r.users.User(s)
	room := r.Find(name)
	if u == nil || room == nil || slices.Contains(room.Members, u) {
		return reply(s, req, ReplyError)
	}
	m := service.State(s, r.key)
	// Upstream left the previous room's membership behind; Sol leaves it.
	if room.Private {
		if m.private != nil {
			r.leave(u, m.private)
		}
		m.private = room
	} else {
		if m.public != nil {
			r.leave(u, m.public)
		}
		m.public = room
	}
	room.Members = append(room.Members, u)
	if room.Private {
		r.Broadcast(room, "", "User '"+u.Handle+"' has joined the room.")
	}
	s.Log.Info("room joined", "room", room.Name)
	w := realm.Result(req, ReplySuccess)
	writeRoom(w, room)
	s.Send(w)
	return service.Keep, nil
}

func (r *Service) create(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name := req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := r.users.User(s)
	// Upstream replies success even when the room is not created.
	if u == nil || name == "" || len([]rune(name)) > MaxRoomName || r.Find(name) != nil {
		s.Log.Info("room refused", "room", name)
		return reply(s, req, ReplySuccess)
	}
	m := service.State(s, r.key)
	if m.private != nil {
		r.leave(u, m.private)
	}
	room := &Room{Name: name, Private: true, Members: []*login.User{u}}
	r.add(room)
	m.private = room
	s.Log.Info("room created", "room", name)
	return reply(s, req, ReplySuccess)
}

// get returns the user's private room for an empty name, else its public
// room, as upstream RequestGetRoom does.
func (r *Service) get(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name := req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := r.users.User(s)
	if u == nil {
		return reply(s, req, ReplyError)
	}
	m := service.State(s, r.key)
	room := m.public
	if name == "" {
		room = m.private
	}
	w := realm.Result(req, ReplySuccess)
	if room != nil {
		writeRoom(w, room)
	}
	s.Send(w)
	return service.Keep, nil
}

func (r *Service) leaveRequest(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name := req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := r.users.User(s)
	room := r.Find(name)
	if u == nil || room == nil || !slices.Contains(room.Members, u) {
		return reply(s, req, ReplyError)
	}
	r.leave(u, room)
	return reply(s, req, ReplySuccess)
}

func (r *Service) send(_ context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	name, text := req.Body.UTF16(), req.Body.UTF16()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := r.users.User(s)
	room := r.Find(name)
	if u == nil || room == nil || !slices.Contains(room.Members, u) {
		return reply(s, req, ReplyError)
	}
	r.Broadcast(room, u.Handle, text)
	s.Log.Debug("room message sent", "room", room.Name)
	return reply(s, req, ReplySuccess)
}
