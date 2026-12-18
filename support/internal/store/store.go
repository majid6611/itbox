// Package store keeps what installs report: which licences exist, the latest
// state of each install, their warning/error log lines and uploaded support
// files. One SQLite file — a handful of installs, no database server.
package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

const (
	LogKeepDays    = 90
	FilesPerInst   = 20
	SampleKeepDays = 7
	MaxFileBytes   = 5 << 20
	TimeFmt        = "2006-01-02T15:04:05Z"
)

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // one writer; the data is tiny
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS licences (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	customer TEXT NOT NULL,
	key_hash TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL,
	revoked_at TEXT
);
CREATE TABLE IF NOT EXISTS installs (
	install_id TEXT PRIMARY KEY,
	licence_id INTEGER NOT NULL REFERENCES licences(id),
	platform_version TEXT NOT NULL DEFAULT '',
	first_seen TEXT NOT NULL,
	last_seen TEXT NOT NULL,
	machine TEXT NOT NULL DEFAULT '{}',
	checks TEXT NOT NULL DEFAULT '[]',
	modules TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	install_id TEXT NOT NULL REFERENCES installs(install_id) ON DELETE CASCADE,
	remote_id INTEGER NOT NULL,
	at TEXT NOT NULL,
	level TEXT NOT NULL,
	source TEXT NOT NULL,
	message TEXT NOT NULL,
	UNIQUE (install_id, remote_id)
);
CREATE INDEX IF NOT EXISTS logs_install_at ON logs (install_id, at DESC);
CREATE TABLE IF NOT EXISTS samples (
	install_id TEXT NOT NULL REFERENCES installs(install_id) ON DELETE CASCADE,
	at TEXT NOT NULL,
	cpu REAL NOT NULL,
	mem REAL NOT NULL,
	disk REAL NOT NULL,
	load1 REAL NOT NULL,
	PRIMARY KEY (install_id, at)
);
CREATE TABLE IF NOT EXISTS alert_state (
	install_id TEXT PRIMARY KEY,
	state TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS files (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	install_id TEXT NOT NULL REFERENCES installs(install_id) ON DELETE CASCADE,
	at TEXT NOT NULL,
	body BLOB NOT NULL
);` + accessSchema + billingSchema + ticketSchema)
	if err != nil {
		return nil, fmt.Errorf("create schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Backup writes a consistent copy of the database into dir while the service
// keeps running, checks that the copy is sound, and keeps only the newest
// `keep` copies. It returns the new file's path. The copy appears under its
// final name only once it has passed the check, so a half-written or damaged
// file is never mistaken for a backup.
func (s *Store) Backup(dir string, keep int, now time.Time) (string, error) {
	if keep < 1 {
		keep = 1
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	final := filepath.Join(dir, "support-"+now.UTC().Format("20060102-150405")+".db")
	tmp := final + ".partial"
	_ = os.Remove(tmp)
	if _, err := s.db.Exec(`VACUUM INTO ?`, tmp); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("copy database: %w", err)
	}
	if err := checkCopy(tmp); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	old, _ := filepath.Glob(filepath.Join(dir, "support-*.db"))
	sort.Strings(old) // names sort by time
	for len(old) > keep {
		_ = os.Remove(old[0])
		old = old[1:]
	}
	return final, nil
}

// AlertStates returns what each install was last announced as ("problem",
// "fine" or "ignored"). The row "_seeded" marks that alerting has started.
func (s *Store) AlertStates() (map[string]string, error) {
	rows, err := s.db.Query(`SELECT install_id, state FROM alert_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, st string
		if err := rows.Scan(&id, &st); err != nil {
			return nil, err
		}
		out[id] = st
	}
	return out, rows.Err()
}

func (s *Store) SetAlertState(installID, state string) error {
	_, err := s.db.Exec(`INSERT INTO alert_state (install_id, state) VALUES (?, ?)
		ON CONFLICT(install_id) DO UPDATE SET state = excluded.state`, installID, state)
	return err
}

// BackupDue reports whether the newest backup in dir is missing or older than
// maxAge, so a daily job can run hourly and still back up once a day.
func BackupDue(dir string, maxAge time.Duration, now time.Time) bool {
	files, _ := filepath.Glob(filepath.Join(dir, "support-*.db"))
	if len(files) == 0 {
		return true
	}
	sort.Strings(files)
	name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(files[len(files)-1]), "support-"), ".db")
	t, err := time.Parse("20060102-150405", name)
	return err != nil || now.Sub(t) >= maxAge
}

// checkCopy opens a backup on its own and asks SQLite whether it is intact.
func checkCopy(path string) error {
	db, err := sql.Open("sqlite", path+"?mode=ro")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return fmt.Errorf("check backup: %w", err)
	}
	if res != "ok" {
		return fmt.Errorf("backup failed its integrity check: %s", res)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM licences`).Scan(&n); err != nil {
		return fmt.Errorf("backup is missing its tables: %w", err)
	}
	return nil
}

func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// ---- licences ----

type Licence struct {
	ID        int64   `json:"id"`
	Customer  string  `json:"customer"`
	CreatedAt string  `json:"created_at"`
	RevokedAt *string `json:"revoked_at"`
	Installs  int     `json:"installs"`
}

// CreateLicence makes a new key. The key itself is returned once and only its
// hash is kept.
func (s *Store) CreateLicence(customer string, now time.Time) (Licence, string, error) {
	b := make([]byte, 15)
	if _, err := rand.Read(b); err != nil {
		return Licence{}, "", err
	}
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b) // 24 chars
	key := "ITB-" + enc[:6] + "-" + enc[6:12] + "-" + enc[12:18] + "-" + enc[18:]
	at := now.UTC().Format(TimeFmt)
	res, err := s.db.Exec(`INSERT INTO licences (customer, key_hash, created_at) VALUES (?, ?, ?)`, customer, hashKey(key), at)
	if err != nil {
		return Licence{}, "", err
	}
	id, _ := res.LastInsertId()
	return Licence{ID: id, Customer: customer, CreatedAt: at}, key, nil
}

func (s *Store) Licences() ([]Licence, error) {
	rows, err := s.db.Query(`SELECT l.id, l.customer, l.created_at, l.revoked_at, (SELECT COUNT(*) FROM installs i WHERE i.licence_id = l.id) FROM licences l ORDER BY l.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Licence{}
	for rows.Next() {
		var l Licence
		if err := rows.Scan(&l.ID, &l.Customer, &l.CreatedAt, &l.RevokedAt, &l.Installs); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) RevokeLicence(id int64, now time.Time) error {
	res, err := s.db.Exec(`UPDATE licences SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, now.UTC().Format(TimeFmt), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// A revoked licence cannot keep a support door open.
	_, err = s.db.Exec(`UPDATE access_sessions SET closed_at = ?, closed_by = 'revoked', tunnel_secret = '', private_key = ''
		WHERE licence_id = ? AND closed_at IS NULL`, now.UTC().Format(TimeFmt), id)
	return err
}

// CheckKey returns the licence id for a key that exists and is not revoked.
func (s *Store) CheckKey(key string) (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT id FROM licences WHERE key_hash = ? AND revoked_at IS NULL`, hashKey(strings.TrimSpace(key))).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// ---- reports ----

type LogLine struct {
	ID      int64  `json:"id"`
	At      string `json:"at"`
	Level   string `json:"level"`
	Source  string `json:"source"`
	Message string `json:"message"`
}

type Report struct {
	InstallID string
	Version   string
	Machine   string // JSON, stored as sent
	Sample    Sample // the numbers from Machine, kept for the history charts
	Checks    string
	Modules   string
	Logs      []LogLine
}

// TooSoon is returned when an install sends again before the minimum gap has
// passed. Nothing is stored; Wait is how long until it would be accepted.
type TooSoon struct{ Wait time.Duration }

func (e *TooSoon) Error() string { return "sent too soon, wait " + e.Wait.Round(time.Second).String() }

// InUse is returned when another install of the same licence reported within
// the takeover window: one licence runs one live install. Wait is how long
// until that install has been quiet long enough for a new one to take over.
type InUse struct{ Wait time.Duration }

func (e *InUse) Error() string { return "licence in use by another installation" }

// checkLicenceFree reports *InUse while a different install of this licence
// has been heard from within window. An install that has gone quiet (it was
// reinstalled, or the machine was replaced) no longer holds the licence.
func checkLicenceFree(q interface {
	QueryRow(string, ...any) *sql.Row
}, licenceID int64, installID string, now time.Time, window time.Duration) error {
	var last sql.NullString
	if err := q.QueryRow(`SELECT max(last_seen) FROM installs WHERE licence_id = ? AND install_id <> ?`, licenceID, installID).Scan(&last); err != nil {
		return err
	}
	if !last.Valid {
		return nil
	}
	t, err := time.Parse(TimeFmt, last.String)
	if err != nil {
		return nil
	}
	if wait := window - now.Sub(t); wait > 0 {
		return &InUse{Wait: wait}
	}
	return nil
}

// LicenceFree is checkLicenceFree outside a transaction, for the key check.
func (s *Store) LicenceFree(licenceID int64, installID string, now time.Time, window time.Duration) error {
	return checkLicenceFree(s.db, licenceID, installID, now, window)
}

// checkGap reports a *TooSoon when the newest row of table (samples for
// reports, files for support files) is younger than minGap.
func checkGap(tx *sql.Tx, table, installID string, now time.Time, minGap time.Duration) error {
	var last sql.NullString
	if err := tx.QueryRow(`SELECT max(at) FROM `+table+` WHERE install_id = ?`, installID).Scan(&last); err != nil {
		return err
	}
	if !last.Valid {
		return nil
	}
	t, err := time.Parse(TimeFmt, last.String)
	if err != nil {
		return nil
	}
	if wait := minGap - now.Sub(t); wait > 0 {
		return &TooSoon{Wait: wait}
	}
	return nil
}

// SaveReport stores one report, unless the same install reported less than
// minGap ago (then it returns *TooSoon and keeps nothing).
func (s *Store) SaveReport(licenceID int64, r Report, now time.Time, minGap, window time.Duration) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkLicenceFree(tx, licenceID, r.InstallID, now, window); err != nil {
		return err
	}
	if err := checkGap(tx, "samples", r.InstallID, now, minGap); err != nil {
		return err
	}
	at := now.UTC().Format(TimeFmt)
	if _, err := tx.Exec(`
INSERT INTO installs (install_id, licence_id, platform_version, first_seen, last_seen, machine, checks, modules)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(install_id) DO UPDATE SET licence_id = excluded.licence_id, platform_version = excluded.platform_version,
	last_seen = excluded.last_seen, machine = excluded.machine, checks = excluded.checks, modules = excluded.modules`,
		r.InstallID, licenceID, r.Version, at, at, r.Machine, r.Checks, r.Modules); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT OR REPLACE INTO samples (install_id, at, cpu, mem, disk, load1) VALUES (?, ?, ?, ?, ?, ?)`,
		r.InstallID, at, r.Sample.CPU, r.Sample.Mem, r.Sample.Disk, r.Sample.Load1); err != nil {
		return err
	}
	for _, l := range r.Logs {
		if _, err := tx.Exec(`INSERT OR IGNORE INTO logs (install_id, remote_id, at, level, source, message) VALUES (?, ?, ?, ?, ?, ?)`,
			r.InstallID, l.ID, l.At, l.Level, l.Source, l.Message); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// SaveFile stores an uploaded support file and keeps only the newest few.
func (s *Store) SaveFile(licenceID int64, installID string, body []byte, now time.Time, minGap, window time.Duration) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := checkLicenceFree(tx, licenceID, installID, now, window); err != nil {
		return err
	}
	if err := checkGap(tx, "files", installID, now, minGap); err != nil {
		return err
	}
	at := now.UTC().Format(TimeFmt)
	// A file can arrive before the first report: make sure the install exists.
	if _, err := tx.Exec(`INSERT INTO installs (install_id, licence_id, first_seen, last_seen) VALUES (?, ?, ?, ?)
		ON CONFLICT(install_id) DO UPDATE SET licence_id = excluded.licence_id`, installID, licenceID, at, at); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO files (install_id, at, body) VALUES (?, ?, ?)`, installID, at, body); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM files WHERE install_id = ? AND id NOT IN (SELECT id FROM files WHERE install_id = ? ORDER BY id DESC LIMIT ?)`, installID, installID, FilesPerInst); err != nil {
		return err
	}
	return tx.Commit()
}

// Prune drops old log lines and old history samples.
func (s *Store) Prune(now time.Time) error {
	cut := now.AddDate(0, 0, -LogKeepDays).UTC().Format(TimeFmt)
	if _, err := s.db.Exec(`DELETE FROM logs WHERE at < ?`, cut); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM samples WHERE at < ?`, now.AddDate(0, 0, -SampleKeepDays).UTC().Format(TimeFmt))
	return err
}

// Sample is one reading of an install's machine, in percent (load is raw).
type Sample struct {
	At    string  `json:"at,omitempty"`
	CPU   float64 `json:"cpu"`
	Mem   float64 `json:"mem"`
	Disk  float64 `json:"disk"`
	Load1 float64 `json:"load1"`
}

// History returns an install's samples from the last `hours`, oldest first.
func (s *Store) History(installID string, hours int, now time.Time) ([]Sample, error) {
	since := now.Add(-time.Duration(hours) * time.Hour).UTC().Format(TimeFmt)
	rows, err := s.db.Query(`SELECT at, cpu, mem, disk, load1 FROM samples WHERE install_id = ? AND at >= ? ORDER BY at`, installID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Sample{}
	for rows.Next() {
		var x Sample
		if err := rows.Scan(&x.At, &x.CPU, &x.Mem, &x.Disk, &x.Load1); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- reading ----

type Install struct {
	InstallID string `json:"install_id"`
	Customer  string `json:"customer"`
	Revoked   bool   `json:"revoked"`
	Version   string `json:"platform_version"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
	Replaced  bool   `json:"replaced"` // a newer install now holds this licence
	Errors24h int    `json:"errors_24h"`
	Warns24h  int    `json:"warns_24h"`
	Machine   string `json:"-"`
	Checks    string `json:"-"`
	Modules   string `json:"-"`
}

const installCols = `i.install_id, l.customer, l.revoked_at IS NOT NULL, EXISTS(SELECT 1 FROM installs j WHERE j.licence_id = i.licence_id AND j.install_id <> i.install_id AND j.last_seen > i.last_seen), i.platform_version, i.first_seen, i.last_seen, i.machine, i.checks, i.modules,
	(SELECT COUNT(*) FROM logs g WHERE g.install_id = i.install_id AND g.level = 'error' AND g.at >= ?),
	(SELECT COUNT(*) FROM logs g WHERE g.install_id = i.install_id AND g.level = 'warn' AND g.at >= ?)`

func scanInstall(sc interface{ Scan(...any) error }) (Install, error) {
	var x Install
	err := sc.Scan(&x.InstallID, &x.Customer, &x.Revoked, &x.Replaced, &x.Version, &x.FirstSeen, &x.LastSeen, &x.Machine, &x.Checks, &x.Modules, &x.Errors24h, &x.Warns24h)
	return x, err
}

// Installs lists every install, most recently heard from first. q filters by
// customer name or install id.
func (s *Store) Installs(q string, now time.Time) ([]Install, error) {
	since := now.Add(-24 * time.Hour).UTC().Format(TimeFmt)
	rows, err := s.db.Query(`SELECT `+installCols+` FROM installs i JOIN licences l ON l.id = i.licence_id
		WHERE (? = '' OR l.customer LIKE '%' || ? || '%' OR i.install_id LIKE ? || '%') ORDER BY i.last_seen DESC`, since, since, q, q, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Install{}
	for rows.Next() {
		x, err := scanInstall(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) Install(id string, now time.Time) (Install, error) {
	since := now.Add(-24 * time.Hour).UTC().Format(TimeFmt)
	x, err := scanInstall(s.db.QueryRow(`SELECT `+installCols+` FROM installs i JOIN licences l ON l.id = i.licence_id WHERE i.install_id = ?`, since, since, id))
	if errors.Is(err, sql.ErrNoRows) {
		return x, ErrNotFound
	}
	return x, err
}

// Logs returns the newest lines first. level "error" means errors only,
// "warn" means both; q is a case-insensitive substring of source or message.
func (s *Store) Logs(installID, level, q string, limit int) ([]LogLine, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	where := `install_id = ?`
	args := []any{installID}
	if level == "error" {
		where += ` AND level = 'error'`
	}
	if q != "" {
		where += ` AND (message LIKE ? ESCAPE '\' OR source LIKE ? ESCAPE '\')`
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q) + "%"
		args = append(args, like, like)
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT id, at, level, source, message FROM logs WHERE `+where+` ORDER BY at DESC, id DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LogLine{}
	for rows.Next() {
		var l LogLine
		if err := rows.Scan(&l.ID, &l.At, &l.Level, &l.Source, &l.Message); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

type FileInfo struct {
	ID   int64  `json:"id"`
	At   string `json:"at"`
	Size int    `json:"size"`
}

func (s *Store) Files(installID string) ([]FileInfo, error) {
	rows, err := s.db.Query(`SELECT id, at, length(body) FROM files WHERE install_id = ? ORDER BY id DESC`, installID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FileInfo{}
	for rows.Next() {
		var f FileInfo
		if err := rows.Scan(&f.ID, &f.At, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) File(id int64) ([]byte, error) {
	var b []byte
	err := s.db.QueryRow(`SELECT body FROM files WHERE id = ?`, id).Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}
