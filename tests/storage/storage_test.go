package storage_test

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/sol/internal/storage"
)

// stores returns the memory store and, when SOL_TEST_DATABASE_URL is set, a
// freshly migrated PostgreSQL store.
func stores(t *testing.T) map[string]storage.Store {
	out := map[string]storage.Store{"memory": storage.NewMemory()}
	url := os.Getenv("SOL_TEST_DATABASE_URL")
	if url == "" {
		return out
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, url)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DROP TABLE IF EXISTS characters, friends, ignores, accounts, sol_migrations CASCADE`)
	require.NoError(t, err)
	pool.Close()
	pg, err := storage.OpenPostgres(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	out["postgres"] = pg
	return out
}

func TestAccounts(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, err := s.CreateAccount(ctx, "Valeria", "secret1", "Val")
			require.NoError(t, err)
			require.NotZero(t, a.ID)
			_, err = s.CreateAccount(ctx, "VALERIA", "secret1", "Other")
			require.ErrorIs(t, err, storage.ErrNameTaken)
			_, err = s.CreateAccount(ctx, "Another", "secret1", "val")
			require.ErrorIs(t, err, storage.ErrHandleTaken)
			_, err = s.CreateAccount(ctx, "ab", "secret1", "Short")
			require.ErrorIs(t, err, storage.ErrInvalidAccount)

			got, ok, err := s.VerifyAccount(ctx, "valeria", "secret1")
			require.NoError(t, err)
			require.True(t, ok)
			require.Equal(t, a, got)
			_, ok, err = s.VerifyAccount(ctx, "Valeria", "wrong!")
			require.NoError(t, err)
			require.False(t, ok)
			_, ok, err = s.VerifyAccount(ctx, "Nobody", "secret1")
			require.NoError(t, err)
			require.False(t, ok)
		})
	}
}

func TestCreationProblem(t *testing.T) {
	require.Equal(t, "", storage.CreationProblem("Valeria", "secret1", "Val"))
	require.Equal(t, "name", storage.CreationProblem("ab", "secret1", "Val"))
	require.Equal(t, "name", storage.CreationProblem("a\x01bcd", "secret1", "Val"))
	require.Equal(t, "password", storage.CreationProblem("Valeria", "short", "Val"))
	require.Equal(t, "handle", storage.CreationProblem("Valeria", "secret1", ""))
}

func TestSocialLists(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, err := s.CreateAccount(ctx, "Aria", "secret1", "Aria")
			require.NoError(t, err)
			_, err = s.CreateAccount(ctx, "Brom", "secret1", "Brom")
			require.NoError(t, err)
			require.NoError(t, s.AddFriend(ctx, a.ID, "brom"))
			require.NoError(t, s.AddFriend(ctx, a.ID, "Brom"), "adding twice is harmless")
			require.ErrorIs(t, s.AddFriend(ctx, a.ID, "Nobody"), storage.ErrNotFound)
			friends, err := s.Friends(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, []string{"Brom"}, friends)
			ok, err := s.RemoveFriend(ctx, a.ID, "BROM")
			require.NoError(t, err)
			require.True(t, ok)
			friends, err = s.Friends(ctx, a.ID)
			require.NoError(t, err)
			require.Empty(t, friends)

			require.NoError(t, s.AddIgnore(ctx, a.ID, "Brom"))
			ignores, err := s.Ignores(ctx, a.ID)
			require.NoError(t, err)
			require.Equal(t, []string{"Brom"}, ignores)
			ok, err = s.RemoveIgnore(ctx, a.ID, "Brom")
			require.NoError(t, err)
			require.True(t, ok)
		})
	}
}

func TestCharacters(t *testing.T) {
	for name, s := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			a, err := s.CreateAccount(ctx, "Aria", "secret1", "Aria")
			require.NoError(t, err)
			id, err := s.CreateCharacter(ctx, "arms", a.ID, []byte("meta"), []byte("data"))
			require.NoError(t, err)
			slots, err := s.CharacterSlots(ctx, "arms", a.ID)
			require.NoError(t, err)
			require.Equal(t, []storage.CharacterSlot{{ID: id, Meta: []byte("meta")}}, slots)
			other, err := s.CharacterSlots(ctx, "norrath", a.ID)
			require.NoError(t, err)
			require.Empty(t, other, "characters are per title")

			ok, err := s.SaveCharacter(ctx, "arms", a.ID, id, []byte("meta2"), []byte("data2"))
			require.NoError(t, err)
			require.True(t, ok)
			c, err := s.Character(ctx, "arms", a.ID, id)
			require.NoError(t, err)
			require.Equal(t, storage.Character{ID: id, Meta: []byte("meta2"), Data: []byte("data2")}, c)
			_, err = s.Character(ctx, "arms", a.ID+1, id)
			require.ErrorIs(t, err, storage.ErrNotFound, "another account cannot read it")

			for range storage.MaxCharacters - 1 {
				_, err = s.CreateCharacter(ctx, "arms", a.ID, []byte("m"), []byte("d"))
				require.NoError(t, err)
			}
			_, err = s.CreateCharacter(ctx, "arms", a.ID, []byte("m"), []byte("d"))
			require.ErrorIs(t, err, storage.ErrLimit)

			ok, err = s.DeleteCharacter(ctx, "arms", a.ID, id)
			require.NoError(t, err)
			require.True(t, ok)
			ok, err = s.DeleteCharacter(ctx, "arms", a.ID, id)
			require.NoError(t, err)
			require.False(t, ok)
		})
	}
}
