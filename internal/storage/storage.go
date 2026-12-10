// Package storage holds persistent data: the account directory shared by every
// title, friend and ignore lists, and network characters. PostgreSQL is the
// production store; Memory serves tests and quick local runs.
package storage

import (
	"context"
	"errors"
)

var (
	// ErrNotFound reports a missing account, handle or character.
	ErrNotFound = errors.New("storage: not found")
	// ErrNameTaken reports an account name already in use.
	ErrNameTaken = errors.New("storage: account name taken")
	// ErrHandleTaken reports a chat handle already in use.
	ErrHandleTaken = errors.New("storage: chat handle taken")
	// ErrInvalidAccount reports fields CreationProblem rejects.
	ErrInvalidAccount = errors.New("storage: invalid account fields")
	// ErrLimit reports a list or character count at its limit.
	ErrLimit = errors.New("storage: limit reached")
)

// Account is a verified account.
type Account struct {
	ID int64
	// Name is the login name as created; Handle the chat handle other
	// players see and address friends and messages to.
	Name, Handle string
}

// Accounts is the account directory shared by every title. Names and handles
// are unique without regard to case.
type Accounts interface {
	CreateAccount(ctx context.Context, name, password, handle string) (Account, error)
	// VerifyAccount checks a password and records the login time on success.
	VerifyAccount(ctx context.Context, name, password string) (Account, bool, error)
}

// Social is each account's friend and ignore lists, stored by account and
// returned as chat handles.
type Social interface {
	Friends(ctx context.Context, owner int64) ([]string, error)
	// AddFriend returns ErrNotFound for an unknown handle, ErrLimit when full.
	AddFriend(ctx context.Context, owner int64, handle string) error
	RemoveFriend(ctx context.Context, owner int64, handle string) (bool, error)
	Ignores(ctx context.Context, owner int64) ([]string, error)
	AddIgnore(ctx context.Context, owner int64, handle string) error
	RemoveIgnore(ctx context.Context, owner int64, handle string) (bool, error)
}

// CharacterSlot is a stored character's ID and slot metadata.
type CharacterSlot struct {
	ID   uint32
	Meta []byte
}

// Character is a stored character.
type Character struct {
	ID   uint32
	Meta []byte
	// Data is the RLEZ-compressed character blob as the client sent it.
	Data []byte
}

// Characters is per-title network character storage.
type Characters interface {
	CharacterSlots(ctx context.Context, title string, account int64) ([]CharacterSlot, error)
	Character(ctx context.Context, title string, account int64, id uint32) (Character, error)
	// CreateCharacter returns ErrLimit when the account has MaxCharacters.
	CreateCharacter(ctx context.Context, title string, account int64, meta, data []byte) (uint32, error)
	SaveCharacter(ctx context.Context, title string, account int64, id uint32, meta, data []byte) (bool, error)
	DeleteCharacter(ctx context.Context, title string, account int64, id uint32) (bool, error)
}

// Store is what titles receive.
type Store interface {
	Accounts
	Social
	Characters
}
