package storage

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Postgres is the production Store.
type Postgres struct{ pool *pgxpool.Pool }

var _ Store = (*Postgres)(nil)

// ErrDatabaseURL reports an unparsable connection string. The driver's own
// parse error is dropped because it can quote the password.
var ErrDatabaseURL = errors.New("storage: the database URL is not a valid PostgreSQL connection string")

// OpenPostgres connects, checks the connection and applies pending migrations.
func OpenPostgres(ctx context.Context, url string) (*Postgres, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, ErrDatabaseURL
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("storage: connect: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, err
	}
	return &Postgres{pool: pool}, nil
}

func (p *Postgres) Close() { p.pool.Close() }

// Pool exposes the connection pool to tests and maintenance tools.
func (p *Postgres) Pool() *pgxpool.Pool { return p.pool }

func (p *Postgres) CreateAccount(ctx context.Context, name, password, handle string) (Account, error) {
	if CreationProblem(name, password, handle) != "" {
		return Account{}, ErrInvalidAccount
	}
	salt, hash := newCredentials(password)
	var id int64
	err := p.pool.QueryRow(ctx, `INSERT INTO accounts (name, name_key, handle, handle_key, salt, password_hash)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, name, Key(name), handle, Key(handle), salt, hash).Scan(&id)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "accounts_handle_key_key" {
			return Account{}, ErrHandleTaken
		}
		return Account{}, ErrNameTaken
	}
	if err != nil {
		return Account{}, err
	}
	return Account{ID: id, Name: name, Handle: handle}, nil
}

func (p *Postgres) VerifyAccount(ctx context.Context, name, password string) (Account, bool, error) {
	if !validLogin(name, password) {
		return Account{}, false, nil
	}
	var a Account
	var salt, hash []byte
	err := p.pool.QueryRow(ctx, `SELECT id, name, handle, salt, password_hash FROM accounts WHERE name_key = $1`,
		Key(name)).Scan(&a.ID, &a.Name, &a.Handle, &salt, &hash)
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Account{}, false, err
	}
	if !checkPassword(password, salt, hash, found) {
		return Account{}, false, nil
	}
	if _, err := p.pool.Exec(ctx, `UPDATE accounts SET last_login_at = now() WHERE id = $1`, a.ID); err != nil {
		return Account{}, false, err
	}
	return a, true, nil
}

func (p *Postgres) strings(ctx context.Context, sql string, args ...any) ([]string, error) {
	rows, err := p.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if list == nil && err == nil {
		list = []string{}
	}
	return list, err
}

func (p *Postgres) Friends(ctx context.Context, owner int64) ([]string, error) {
	return p.strings(ctx, `SELECT a.handle FROM friends f JOIN accounts a ON a.id = f.friend
		WHERE f.owner = $1 ORDER BY f.created_at, a.id`, owner)
}

func (p *Postgres) Ignores(ctx context.Context, owner int64) ([]string, error) {
	return p.strings(ctx, `SELECT a.handle FROM ignores i JOIN accounts a ON a.id = i.ignored
		WHERE i.owner = $1 ORDER BY i.created_at, a.id`, owner)
}

// addListed inserts (owner, handle's account) into table under limit. The
// owner's row lock serializes concurrent adds by one owner.
func (p *Postgres) addListed(ctx context.Context, table, column string, limit int, owner int64, handle string) error {
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var locked int64
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR NO KEY UPDATE`, owner).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var other int64
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE handle_key = $1`, Key(handle)).Scan(&other); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	var count int
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(bool_or(`+column+` = $2), false) FROM `+table+
		` WHERE owner = $1`, owner, other).Scan(&count, &exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit(ctx)
	}
	if count >= limit {
		return ErrLimit
	}
	if _, err := tx.Exec(ctx, `INSERT INTO `+table+` (owner, `+column+`) VALUES ($1, $2)`, owner, other); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (p *Postgres) removeListed(ctx context.Context, table, column string, owner int64, handle string) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM `+table+` WHERE owner = $1 AND `+column+
		` = (SELECT id FROM accounts WHERE handle_key = $2)`, owner, Key(handle))
	return tag.RowsAffected() > 0, err
}

func (p *Postgres) AddFriend(ctx context.Context, owner int64, handle string) error {
	return p.addListed(ctx, "friends", "friend", MaxFriends, owner, handle)
}

func (p *Postgres) RemoveFriend(ctx context.Context, owner int64, handle string) (bool, error) {
	return p.removeListed(ctx, "friends", "friend", owner, handle)
}

func (p *Postgres) AddIgnore(ctx context.Context, owner int64, handle string) error {
	return p.addListed(ctx, "ignores", "ignored", MaxIgnores, owner, handle)
}

func (p *Postgres) RemoveIgnore(ctx context.Context, owner int64, handle string) (bool, error) {
	return p.removeListed(ctx, "ignores", "ignored", owner, handle)
}

func (p *Postgres) CharacterSlots(ctx context.Context, title string, account int64) ([]CharacterSlot, error) {
	rows, err := p.pool.Query(ctx, `SELECT id, meta FROM characters WHERE title = $1 AND account_id = $2 ORDER BY id`,
		title, account)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (CharacterSlot, error) {
		var s CharacterSlot
		var id int64
		err := row.Scan(&id, &s.Meta)
		s.ID = uint32(id)
		return s, err
	})
	if list == nil && err == nil {
		list = []CharacterSlot{}
	}
	return list, err
}

func (p *Postgres) Character(ctx context.Context, title string, account int64, id uint32) (Character, error) {
	c := Character{ID: id}
	err := p.pool.QueryRow(ctx, `SELECT meta, data FROM characters WHERE title = $1 AND account_id = $2 AND id = $3`,
		title, account, int64(id)).Scan(&c.Meta, &c.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return Character{}, ErrNotFound
	}
	return c, err
}

func (p *Postgres) CreateCharacter(ctx context.Context, title string, account int64, meta, data []byte) (uint32, error) {
	if !validCharacter(meta, data) {
		return 0, ErrInvalidAccount
	}
	tx, err := p.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	var locked int64
	if err := tx.QueryRow(ctx, `SELECT id FROM accounts WHERE id = $1 FOR NO KEY UPDATE`, account).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM characters WHERE title = $1 AND account_id = $2`,
		title, account).Scan(&count); err != nil {
		return 0, err
	}
	if count >= MaxCharacters {
		return 0, ErrLimit
	}
	var id int64
	if err := tx.QueryRow(ctx, `INSERT INTO characters (title, account_id, meta, data) VALUES ($1, $2, $3, $4)
		RETURNING id`, title, account, meta, data).Scan(&id); err != nil {
		return 0, err
	}
	return uint32(id), tx.Commit(ctx)
}

func (p *Postgres) SaveCharacter(ctx context.Context, title string, account int64, id uint32, meta, data []byte) (bool, error) {
	if !validCharacter(meta, data) {
		return false, ErrInvalidAccount
	}
	tag, err := p.pool.Exec(ctx, `UPDATE characters SET meta = $4, data = $5, updated_at = now()
		WHERE title = $1 AND account_id = $2 AND id = $3`, title, account, int64(id), meta, data)
	return tag.RowsAffected() == 1, err
}

func (p *Postgres) DeleteCharacter(ctx context.Context, title string, account int64, id uint32) (bool, error) {
	tag, err := p.pool.Exec(ctx, `DELETE FROM characters WHERE title = $1 AND account_id = $2 AND id = $3`,
		title, account, int64(id))
	return tag.RowsAffected() == 1, err
}
