package storage

import (
	"context"
	"slices"
	"sync"
)

// Memory is an in-process Store with the same rules as Postgres.
type Memory struct {
	mu         sync.Mutex
	accounts   []*memAccount
	friends    map[int64][]int64
	ignores    map[int64][]int64
	characters []*memCharacter
	nextChar   uint32
}

type memAccount struct {
	Account
	salt, hash []byte
}

type memCharacter struct {
	Character
	title   string
	account int64
}

var _ Store = (*Memory)(nil)

func NewMemory() *Memory {
	return &Memory{friends: map[int64][]int64{}, ignores: map[int64][]int64{}}
}

func (m *Memory) byKey(match func(*memAccount) bool) *memAccount {
	for _, a := range m.accounts {
		if match(a) {
			return a
		}
	}
	return nil
}

func (m *Memory) byID(id int64) *memAccount {
	return m.byKey(func(a *memAccount) bool { return a.ID == id })
}

func (m *Memory) byHandle(handle string) *memAccount {
	return m.byKey(func(a *memAccount) bool { return Key(a.Handle) == Key(handle) })
}

func (m *Memory) CreateAccount(_ context.Context, name, password, handle string) (Account, error) {
	if CreationProblem(name, password, handle) != "" {
		return Account{}, ErrInvalidAccount
	}
	salt, hash := newCredentials(password)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byKey(func(a *memAccount) bool { return Key(a.Name) == Key(name) }) != nil {
		return Account{}, ErrNameTaken
	}
	if m.byHandle(handle) != nil {
		return Account{}, ErrHandleTaken
	}
	a := &memAccount{Account{ID: int64(len(m.accounts) + 1), Name: name, Handle: handle}, salt, hash}
	m.accounts = append(m.accounts, a)
	return a.Account, nil
}

func (m *Memory) VerifyAccount(_ context.Context, name, password string) (Account, bool, error) {
	if !validLogin(name, password) {
		return Account{}, false, nil
	}
	m.mu.Lock()
	a := m.byKey(func(a *memAccount) bool { return Key(a.Name) == Key(name) })
	var salt, hash []byte
	if a != nil {
		salt, hash = a.salt, a.hash
	}
	m.mu.Unlock()
	if !checkPassword(password, salt, hash, a != nil) {
		return Account{}, false, nil
	}
	return a.Account, true, nil
}

func (m *Memory) handles(ids []int64) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if a := m.byID(id); a != nil {
			out = append(out, a.Handle)
		}
	}
	return out
}

func (m *Memory) Friends(_ context.Context, owner int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handles(m.friends[owner]), nil
}

func (m *Memory) Ignores(_ context.Context, owner int64) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.handles(m.ignores[owner]), nil
}

func (m *Memory) add(lists map[int64][]int64, limit int, owner int64, handle string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	other := m.byHandle(handle)
	if other == nil || m.byID(owner) == nil {
		return ErrNotFound
	}
	if slices.Contains(lists[owner], other.ID) {
		return nil
	}
	if len(lists[owner]) >= limit {
		return ErrLimit
	}
	lists[owner] = append(lists[owner], other.ID)
	return nil
}

func (m *Memory) remove(lists map[int64][]int64, owner int64, handle string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	other := m.byHandle(handle)
	if other == nil {
		return false, nil
	}
	i := slices.Index(lists[owner], other.ID)
	if i < 0 {
		return false, nil
	}
	lists[owner] = slices.Delete(lists[owner], i, i+1)
	return true, nil
}

func (m *Memory) AddFriend(_ context.Context, owner int64, handle string) error {
	return m.add(m.friends, MaxFriends, owner, handle)
}

func (m *Memory) RemoveFriend(_ context.Context, owner int64, handle string) (bool, error) {
	return m.remove(m.friends, owner, handle)
}

func (m *Memory) AddIgnore(_ context.Context, owner int64, handle string) error {
	return m.add(m.ignores, MaxIgnores, owner, handle)
}

func (m *Memory) RemoveIgnore(_ context.Context, owner int64, handle string) (bool, error) {
	return m.remove(m.ignores, owner, handle)
}

func (m *Memory) find(title string, account int64, id uint32) *memCharacter {
	for _, c := range m.characters {
		if c.title == title && c.account == account && c.ID == id {
			return c
		}
	}
	return nil
}

func (m *Memory) CharacterSlots(_ context.Context, title string, account int64) ([]CharacterSlot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []CharacterSlot{}
	for _, c := range m.characters {
		if c.title == title && c.account == account {
			out = append(out, CharacterSlot{ID: c.ID, Meta: slices.Clone(c.Meta)})
		}
	}
	return out, nil
}

func (m *Memory) Character(_ context.Context, title string, account int64, id uint32) (Character, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.find(title, account, id)
	if c == nil {
		return Character{}, ErrNotFound
	}
	return Character{ID: c.ID, Meta: slices.Clone(c.Meta), Data: slices.Clone(c.Data)}, nil
}

func (m *Memory) CreateCharacter(_ context.Context, title string, account int64, meta, data []byte) (uint32, error) {
	if !validCharacter(meta, data) {
		return 0, ErrInvalidAccount
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.byID(account) == nil {
		return 0, ErrNotFound
	}
	count := 0
	for _, c := range m.characters {
		if c.title == title && c.account == account {
			count++
		}
	}
	if count >= MaxCharacters {
		return 0, ErrLimit
	}
	m.nextChar++
	m.characters = append(m.characters, &memCharacter{
		Character{ID: m.nextChar, Meta: slices.Clone(meta), Data: slices.Clone(data)}, title, account})
	return m.nextChar, nil
}

func (m *Memory) SaveCharacter(_ context.Context, title string, account int64, id uint32, meta, data []byte) (bool, error) {
	if !validCharacter(meta, data) {
		return false, ErrInvalidAccount
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.find(title, account, id)
	if c == nil {
		return false, nil
	}
	c.Meta, c.Data = slices.Clone(meta), slices.Clone(data)
	return true, nil
}

func (m *Memory) DeleteCharacter(_ context.Context, title string, account int64, id uint32) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, c := range m.characters {
		if c.title == title && c.account == account && c.ID == id {
			m.characters = slices.Delete(m.characters, i, i+1)
			return true, nil
		}
	}
	return false, nil
}
