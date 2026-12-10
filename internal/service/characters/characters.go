// Package characters stores network characters: the character list, creating,
// loading in chunks, saving (by any party member, for any party member) and
// deleting. docs/services/characters.md describes it.
package characters

import (
	"context"
	"errors"

	"github.com/dead-game-entrepreneurs/sol/internal/protocol/realm"
	"github.com/dead-game-entrepreneurs/sol/internal/service"
	"github.com/dead-game-entrepreneurs/sol/internal/service/login"
	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// Message IDs (Return to Arms).
const (
	MsgCreate = 0x58
	MsgDelete = 0x5A
	MsgList   = 0x5B
	MsgLoad   = 0x5C
	MsgAppend = 0x5D
	MsgSave   = 0x5E
)

// Reply codes (upstream RequestSaveCharacter_RTA.hpp, RequestDeleteCharacter_RTA.hpp).
const (
	ReplySuccess  = 0
	ReplyFatal    = 1
	ReplyTimeout  = 1
	ReplyNotFound = 2
)

const (
	// ChunkSize is the size of each character data chunk sent to the client.
	ChunkSize = 1024
	// MaxMetaPairs bounds slot metadata (upstream CharacterSlotData).
	MaxMetaPairs = 4
)

// Users is the login service as characters uses it.
type Users interface {
	User(*service.Session) *login.User
	BySessionID(string) *login.User
	OnLeave(func(*login.User))
}

// Party reports two users in the same game (the games service).
type Party interface {
	SameParty(a, b *login.User) bool
}

// Options are a title's character rules.
type Options struct {
	// DataSize is the decompressed size a character blob must reach.
	DataSize int
}

type save struct {
	create bool
	target *login.User
	id     uint32
	meta   []byte
	data   []byte
}

type state struct {
	// current is the character the user last loaded or created.
	current uint32
	pending *save
}

// Service is the characters service of one runtime.
type Service struct {
	rt    *service.Runtime
	opts  Options
	users Users
	party Party
	key   *service.Key[state]
}

// New registers the service's handlers.
func New(rt *service.Runtime, users Users, party Party, opts Options) *Service {
	c := &Service{rt: rt, opts: opts, users: users, party: party, key: service.NewKey[state]("characters")}
	rt.Handle(MsgCreate, c.create)
	rt.Handle(MsgDelete, c.delete)
	rt.Handle(MsgList, c.list)
	rt.Handle(MsgLoad, c.load)
	rt.Handle(MsgAppend, c.append)
	rt.Handle(MsgSave, c.save)
	users.OnLeave(func(u *login.User) { service.State(u.Session, c.key).pending = nil })
	return c
}

// Meta is a character slot's key-value metadata.
type Meta [][2]string

// DecodeMeta reads key and value lists; more than MaxMetaPairs keys clear it.
func DecodeMeta(r *realm.Reader) Meta {
	n := r.I32()
	if n < 0 || n > MaxMetaPairs {
		return nil
	}
	m := make(Meta, n)
	for i := range m {
		m[i][0] = r.UTF16()
	}
	r.I32()
	for i := range m {
		m[i][1] = r.UTF16()
	}
	return m
}

// Encode writes the stored form (and the form DecodeMeta reads).
func (m Meta) Encode(w *realm.Writer) {
	w.U32(uint32(len(m)))
	for _, kv := range m {
		w.UTF16(kv[0])
	}
	w.U32(uint32(len(m)))
	for _, kv := range m {
		w.UTF16(kv[1])
	}
}

func encodeMeta(m Meta) []byte {
	w := &realm.Writer{}
	m.Encode(w)
	return w.Body()
}

func reply(s *service.Session, req *realm.Request, code uint32) (service.Outcome, error) {
	s.Send(realm.Result(req, code))
	return service.Keep, nil
}

// begin decodes slot metadata and the first data chunk.
func begin(r *realm.Reader) (Meta, []byte) {
	r.U32()
	r.U32()
	meta := DecodeMeta(r)
	data := r.Bytes(int(r.U32()))
	return meta, data
}

func (c *Service) create(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	meta, data := begin(req.Body)
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := c.users.User(s)
	if u == nil || u.Anonymous() || len(meta) == 0 {
		return reply(s, req, ReplyFatal)
	}
	st := service.State(s, c.key)
	st.pending = &save{create: true, target: u, meta: encodeMeta(meta)}
	c.add(ctx, u, data, false)
	return reply(s, req, ReplySuccess)
}

func (c *Service) save(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	r := req.Body
	sessionID, memberID := r.EncryptedUTF16(), r.EncryptedUTF16()
	r.U32() // target character ID; upstream uses the target's loaded character
	meta, data := begin(r)
	if err := r.Err(); err != nil {
		return service.Close, err
	}
	u := c.users.User(s)
	if u == nil || u.Anonymous() {
		return reply(s, req, ReplyFatal)
	}
	target := u
	if memberID != sessionID && memberID != u.SessionID {
		target = c.users.BySessionID(memberID)
		// Upstream let any session save over any other; Sol requires a party.
		if target == nil || target.Anonymous() || !c.party.SameParty(u, target) {
			s.Log.Info("character save refused", "reason", "not-in-party")
			return reply(s, req, ReplyFatal)
		}
	}
	id := service.State(target.Session, c.key).current
	if id == 0 || len(meta) == 0 {
		s.Log.Info("character save refused", "reason", "no-character")
		return reply(s, req, ReplySuccess)
	}
	service.State(s, c.key).pending = &save{target: target, id: id, meta: encodeMeta(meta)}
	c.add(ctx, u, data, false)
	return reply(s, req, ReplySuccess)
}

func (c *Service) append(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	r := req.Body
	r.EncryptedUTF16()
	data := r.Bytes(int(r.U32()))
	end := r.U32() != 0
	if err := r.Err(); err != nil {
		return service.Close, err
	}
	u := c.users.User(s)
	if u == nil {
		return reply(s, req, ReplyFatal)
	}
	c.add(ctx, u, data, end)
	return reply(s, req, ReplySuccess)
}

// add appends a chunk to u's pending save and commits it at the end.
func (c *Service) add(ctx context.Context, u *login.User, data []byte, end bool) {
	st := service.State(u.Session, c.key)
	p := st.pending
	if p == nil || len(data) == 0 {
		u.Session.Log.Info("character data ignored", "reason", "no-save")
		return
	}
	if len(p.data)+len(data) > storage.MaxCharacterBytes {
		st.pending = nil
		u.Session.Log.Info("character save refused", "reason", "too-large")
		return
	}
	p.data = append(p.data, data...)
	if !end {
		return
	}
	st.pending = nil
	n, ok := realm.CompressedPrefix(p.data, 4, c.opts.DataSize)
	if !ok {
		u.Session.Log.Info("character save refused", "reason", "short-data", "size", len(p.data))
		return
	}
	c.commit(ctx, u, p, p.data[:n])
}

func (c *Service) commit(ctx context.Context, u *login.User, p *save, data []byte) {
	s, target := u.Session, p.target
	title, account := c.rt.Info.Slug, target.Account
	var id uint32
	var saved bool
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		if p.create {
			id, err = c.rt.Store.CreateCharacter(ctx, title, account, p.meta, data)
		} else {
			saved, err = c.rt.Store.SaveCharacter(ctx, title, account, p.id, p.meta, data)
		}
		return err
	})
	switch {
	case errors.Is(err, storage.ErrLimit):
		s.Log.Info("character refused", "reason", "character-limit")
	case err != nil:
		s.Log.Error("character not stored", "err", err)
	case p.create:
		if !target.Session.Closed() {
			service.State(target.Session, c.key).current = id
		}
		s.Log.Info("character created", "character", id)
	case !saved:
		s.Log.Info("character save refused", "reason", "not-found", "character", p.id)
	default:
		s.Log.Info("character saved", "character", p.id, "player", target.Name)
	}
}

func (c *Service) list(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	u := c.users.User(s)
	if u == nil || u.Anonymous() {
		w := realm.Result(req, ReplyFatal)
		w.U32(0)
		s.Send(w)
		return service.Keep, nil
	}
	var slots []storage.CharacterSlot
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		slots, err = c.rt.Store.CharacterSlots(ctx, c.rt.Info.Slug, u.Account)
		return err
	})
	if err != nil {
		s.Log.Error("character list failed", "err", err)
		return reply(s, req, ReplyFatal)
	}
	w := realm.Result(req, ReplySuccess)
	w.U32(uint32(len(slots)))
	for _, slot := range slots {
		meta := DecodeMeta(realm.NewReader(slot.Meta))
		w.U32(slot.ID)
		w.U32(uint32(len(meta)))
		for _, kv := range meta {
			w.UTF16(kv[0])
			w.UTF16(kv[1])
		}
	}
	s.Send(w)
	return service.Keep, nil
}

// load sends the character blob in ChunkSize results; the last is
// zero-padded to ChunkSize and flagged, as upstream SendCharacterData does.
func (c *Service) load(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	req.Body.EncryptedUTF16()
	id := req.Body.U32()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := c.users.User(s)
	if u == nil || u.Anonymous() {
		return reply(s, req, ReplyFatal)
	}
	var ch storage.Character
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		ch, err = c.rt.Store.Character(ctx, c.rt.Info.Slug, u.Account, id)
		return err
	})
	if err != nil || len(ch.Data) == 0 {
		if !errors.Is(err, storage.ErrNotFound) && err != nil {
			s.Log.Error("character load failed", "err", err)
		}
		return reply(s, req, ReplyFatal)
	}
	service.State(s, c.key).current = id
	for pos := 0; pos < len(ch.Data); pos += ChunkSize {
		chunk := ch.Data[pos:min(pos+ChunkSize, len(ch.Data))]
		last := pos+ChunkSize >= len(ch.Data)
		if last && len(chunk) < ChunkSize {
			chunk = append(append([]byte(nil), chunk...), make([]byte, ChunkSize-len(chunk))...)
		}
		w := realm.Result(req, ReplySuccess)
		w.U32(uint32(len(chunk)))
		w.Bytes(chunk)
		end := uint32(0)
		if last {
			end = 1
		}
		w.U32(end)
		s.Send(w)
	}
	s.Log.Info("character loaded", "character", id)
	return service.Keep, nil
}

func (c *Service) delete(ctx context.Context, s *service.Session, req *realm.Request) (service.Outcome, error) {
	sessionID := req.Body.EncryptedUTF16()
	id := req.Body.U32()
	if err := req.Body.Err(); err != nil {
		return service.Close, err
	}
	u := c.users.User(s)
	switch {
	case u == nil:
		return reply(s, req, ReplyTimeout)
	case u.Anonymous() || sessionID != u.SessionID:
		return reply(s, req, ReplyNotFound)
	}
	var ok bool
	err := s.Storage(ctx, func(ctx context.Context) (err error) {
		ok, err = c.rt.Store.DeleteCharacter(ctx, c.rt.Info.Slug, u.Account, id)
		return err
	})
	if err != nil || !ok {
		if err != nil {
			s.Log.Error("character delete failed", "err", err)
		}
		return reply(s, req, ReplyNotFound)
	}
	if st := service.State(s, c.key); st.current == id {
		st.current = 0
	}
	s.Log.Info("character deleted", "character", id)
	return reply(s, req, ReplySuccess)
}
