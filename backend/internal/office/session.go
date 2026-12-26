package office

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/filebrowser"
	"it-platform/backend/internal/webdavfs"
)

// ErrNoSession means the key isn't one of ours any more.
var ErrNoSession = errors.New("no such editor session")

// Session is one open document. Target is where saves go, and Size and
// Modified are that file as the editor last knew it: if it looks different,
// someone else changed it and must not be overwritten. Users is who opened or
// last saved it, the most recent last.
type Session struct {
	Key, Path, Target string
	Size              int64
	Modified          time.Time
	Users             []string
}

// Store keeps sessions in the database, so they outlive a backend restart.
// One per process: its locks are what keep two saves of a document apart.
type Store struct {
	db    *pgxpool.Pool
	open  sync.Mutex
	saves sync.Map // key -> *sync.Mutex
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

const columns = "key, path, target, size, modified, users"

func scan(row pgx.Row) (s Session, err error) {
	err = row.Scan(&s.Key, &s.Path, &s.Target, &s.Size, &s.Modified, &s.Users)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNoSession
	}
	return s, err
}

// Open returns the session for this version of the file, starting one if
// nobody has it open. ONLYOFFICE puts everyone with the same key in the same
// document.
func (s *Store) Open(ctx context.Context, path string, size int64, modified time.Time) (Session, error) {
	s.open.Lock()
	defer s.open.Unlock()
	if _, err := s.db.Exec(ctx, `DELETE FROM office_sessions WHERE pending IS NULL AND created < now() - interval '30 days'`); err != nil {
		return Session{}, err
	}
	found, err := scan(s.db.QueryRow(ctx, `SELECT `+columns+` FROM office_sessions
		WHERE target = $1 AND size = $2 AND modified = $3 AND pending IS NULL ORDER BY created LIMIT 1`, path, size, modified))
	if !errors.Is(err, ErrNoSession) {
		return found, err
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, err
	}
	return scan(s.db.QueryRow(ctx, `INSERT INTO office_sessions (key, path, target, size, modified)
		VALUES ($1, $2, $2, $3, $4) RETURNING `+columns, hex.EncodeToString(raw), path, size, modified))
}

func (s *Store) Get(ctx context.Context, key string) (Session, error) {
	return scan(s.db.QueryRow(ctx, `SELECT `+columns+` FROM office_sessions WHERE key = $1`, key))
}

// Join records that user has the document open.
func (s *Store) Join(ctx context.Context, key, user string) error {
	_, err := s.db.Exec(ctx, `UPDATE office_sessions SET users = array_append(array_remove(users, $2), $2) WHERE key = $1`, key, user)
	return err
}

// Live lists the documents that are open.
func (s *Store) Live(ctx context.Context) ([]Session, error) {
	rows, err := s.db.Query(ctx, `SELECT `+columns+` FROM office_sessions WHERE pending IS NULL ORDER BY created`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Session, error) { return scan(r) })
}

// Hold keeps a finished document that couldn't be written yet. A session we
// no longer know gets a row that matches no file, so it is saved as a copy.
func (s *Store) Hold(ctx context.Context, key, path, user string, data []byte) error {
	_, err := s.db.Exec(ctx, `INSERT INTO office_sessions (key, path, target, size, modified, users, pending)
		VALUES ($1, $2, $2, -1, 'epoch', ARRAY[$3], $4)
		ON CONFLICT (key) DO UPDATE SET pending = EXCLUDED.pending,
			users = array_append(array_remove(office_sessions.users, $3), $3)`, key, path, user, data)
	return err
}

// Held lists the documents still waiting to be written.
func (s *Store) Held(ctx context.Context) ([]string, error) {
	rows, err := s.db.Query(ctx, `SELECT key FROM office_sessions WHERE pending IS NOT NULL ORDER BY created`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func (s *Store) HeldData(ctx context.Context, key string) (data []byte, err error) {
	err = s.db.QueryRow(ctx, `SELECT pending FROM office_sessions WHERE key = $1 AND pending IS NOT NULL`, key).Scan(&data)
	return data, err
}

func (s *Store) Close(ctx context.Context, key string) error {
	s.saves.Delete(key)
	_, err := s.db.Exec(ctx, `DELETE FROM office_sessions WHERE key = $1`, key)
	return err
}

// Save writes the editor's version: over the file if it is still the one the
// editor started from, otherwise into a copy beside it, which then becomes
// this session's file. It returns where it went.
func (s *Store) Save(ctx context.Context, b *filebrowser.Browser, key string, body io.Reader) (string, error) {
	lock, _ := s.saves.LoadOrStore(key, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()

	sess, err := s.Get(ctx, key)
	if err != nil {
		return "", err
	}
	target := sess.Target
	_, e, err := b.Stat(ctx, target)
	switch {
	case err == nil && e.Size == sess.Size && e.Modified.Equal(sess.Modified):
		err = b.Replace(ctx, target, body)
	case err == nil, errors.Is(err, webdavfs.ErrMissing), errors.Is(err, webdavfs.ErrNotAllowed):
		target, err = b.SaveCopy(ctx, target, body)
	}
	if err != nil {
		return "", err
	}
	// The file is written. If it can't be described now, the next save will
	// see a mismatch and make a copy, which loses nothing.
	_, e, err = b.Stat(ctx, target)
	if err != nil {
		e = webdavfs.Entry{Size: -1}
	}
	_, err = s.db.Exec(ctx, `UPDATE office_sessions SET target = $2, size = $3, modified = $4 WHERE key = $1`, key, target, e.Size, e.Modified)
	return target, err
}
