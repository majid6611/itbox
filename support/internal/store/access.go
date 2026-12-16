package store

// Support access sessions: a client's admin lets support in for a while. The
// box connects out to the relay with the tunnel login stored here, and support
// gets in through the relay with the session's key. One live session per
// licence, and every session stays in the table as the record of who was let in
// and when. Secrets (tunnel secret, private key) are wiped when it ends.

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	// Tunnel ports on the relay, one per live session.
	PortFirst = 20001
	PortLast  = 20020

	codeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ" // no 0/O, 1/I/L
	codeWindow   = 15 * time.Minute                  // an unclaimed code stops working after this
)

var (
	ErrNoPort   = errors.New("no free tunnel port")
	ErrTooMany  = errors.New("too many support sessions today")
	ErrBadCode  = errors.New("code not recognised, already used or too old")
	ErrNoActive = errors.New("no active session")
)

const accessSchema = `
CREATE TABLE IF NOT EXISTS access_sessions (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	licence_id INTEGER NOT NULL REFERENCES licences(id),
	install_id TEXT NOT NULL,
	code_hash TEXT NOT NULL,
	port INTEGER NOT NULL,
	tunnel_user TEXT NOT NULL,
	tunnel_secret TEXT NOT NULL,
	public_key TEXT NOT NULL,
	private_key TEXT NOT NULL,
	opened_at TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	claimed_at TEXT,
	closed_at TEXT,
	closed_by TEXT
);
CREATE INDEX IF NOT EXISTS access_licence ON access_sessions (licence_id, opened_at);`

// AccessSession is one session as the box and the dashboard see it. Secrets
// are only filled in where a call says so.
type AccessSession struct {
	ID         int64   `json:"id"`
	LicenceID  int64   `json:"licence_id"`
	Customer   string  `json:"customer,omitempty"`
	InstallID  string  `json:"install_id"`
	Port       int     `json:"port"`
	OpenedAt   string  `json:"opened_at"`
	ExpiresAt  string  `json:"expires_at"`
	ClaimedAt  *string `json:"claimed_at"`
	ClosedAt   *string `json:"closed_at"`
	ClosedBy   *string `json:"closed_by"`
	TunnelUser string  `json:"-"`
	Secret     string  `json:"-"`
	PublicKey  string  `json:"-"`
	PrivateKey string  `json:"-"`
}

// Opened is what a box gets back when it opens a session. The code is shown
// to the client's admin once; only its hash is kept.
type Opened struct {
	Session AccessSession
	Code    string
}

func randString(alphabet string, n int) (string, error) {
	out := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}

func newCode() (string, error) {
	s, err := randString(codeAlphabet, 7)
	if err != nil {
		return "", err
	}
	return s[:3] + "-" + s[3:], nil
}

// NormaliseCode lets support type the code in any case, with or without the dash.
func NormaliseCode(c string) string {
	c = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(c))
	if len(c) != 7 {
		return c
	}
	return c[:3] + "-" + c[3:]
}

// sshString is an SSH wire-format string: a 4-byte length, then the bytes.
func sshString(b []byte, data []byte) []byte {
	b = binary.BigEndian.AppendUint32(b, uint32(len(data)))
	return append(b, data...)
}

// newSSHKey makes a one-session ed25519 key: the public half as an
// authorized_keys line and the private half in OpenSSH's own key format
// (unencrypted), which every OpenSSH reads. PKCS#8 is not an option: Ubuntu's
// OpenSSH refuses it for ed25519.
func newSSHKey() (pub, priv string, err error) {
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	const typ = "ssh-ed25519"
	pubBlob := sshString(sshString(nil, []byte(typ)), pk)

	var check [4]byte
	if _, err := rand.Read(check[:]); err != nil {
		return "", "", err
	}
	var sec []byte
	sec = append(sec, check[:]...)
	sec = append(sec, check[:]...) // the same number twice: how a reader knows the key was not corrupted
	sec = sshString(sec, []byte(typ))
	sec = sshString(sec, pk)
	sec = sshString(sec, sk) // seed followed by the public key, 64 bytes
	sec = sshString(sec, []byte("itbox-support"))
	for i := byte(1); len(sec)%8 != 0; i++ {
		sec = append(sec, i)
	}

	body := []byte("openssh-key-v1\x00")
	body = sshString(body, []byte("none")) // cipher
	body = sshString(body, []byte("none")) // kdf
	body = sshString(body, nil)            // kdf options
	body = binary.BigEndian.AppendUint32(body, 1)
	body = sshString(body, pubBlob)
	body = sshString(body, sec)

	enc := base64.StdEncoding.EncodeToString(body)
	var sb strings.Builder
	sb.WriteString("-----BEGIN OPENSSH PRIVATE KEY-----\n")
	for len(enc) > 70 {
		sb.WriteString(enc[:70] + "\n")
		enc = enc[70:]
	}
	sb.WriteString(enc + "\n-----END OPENSSH PRIVATE KEY-----\n")
	return typ + " " + base64.StdEncoding.EncodeToString(pubBlob) + " itbox-support", sb.String(), nil
}

func scanAccess(sc interface{ Scan(...any) error }) (AccessSession, error) {
	var a AccessSession
	err := sc.Scan(&a.ID, &a.LicenceID, &a.InstallID, &a.Port, &a.TunnelUser, &a.Secret, &a.PublicKey, &a.PrivateKey,
		&a.OpenedAt, &a.ExpiresAt, &a.ClaimedAt, &a.ClosedAt, &a.ClosedBy)
	return a, err
}

const accessCols = `id, licence_id, install_id, port, tunnel_user, tunnel_secret, public_key, private_key, opened_at, expires_at, claimed_at, closed_at, closed_by`

// endExpired closes every session whose time is up and wipes its secrets.
func endExpired(tx *sql.Tx, now time.Time) error {
	_, err := tx.Exec(`UPDATE access_sessions SET closed_at = expires_at, closed_by = 'expired', tunnel_secret = '', private_key = ''
		WHERE closed_at IS NULL AND expires_at <= ?`, now.UTC().Format(TimeFmt))
	return err
}

// OpenAccess starts a session for the licence's live install. Opening again
// replaces the current session. A licence may not open more than once per
// minGap, nor more than perDay in a day.
func (s *Store) OpenAccess(licenceID int64, installID string, now time.Time, ttl, minGap time.Duration, perDay int) (Opened, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Opened{}, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return Opened{}, err
	}
	var last sql.NullString
	if err := tx.QueryRow(`SELECT max(opened_at) FROM access_sessions WHERE licence_id = ?`, licenceID).Scan(&last); err != nil {
		return Opened{}, err
	}
	if last.Valid {
		if t, err := time.Parse(TimeFmt, last.String); err == nil {
			if wait := minGap - now.Sub(t); wait > 0 {
				return Opened{}, &TooSoon{Wait: wait}
			}
		}
	}
	var today int
	if err := tx.QueryRow(`SELECT count(*) FROM access_sessions WHERE licence_id = ? AND opened_at > ?`,
		licenceID, now.Add(-24*time.Hour).UTC().Format(TimeFmt)).Scan(&today); err != nil {
		return Opened{}, err
	}
	if today >= perDay {
		return Opened{}, ErrTooMany
	}
	at := now.UTC().Format(TimeFmt)
	// The old session ends first, which frees its port.
	if _, err := tx.Exec(`UPDATE access_sessions SET closed_at = ?, closed_by = 'replaced', tunnel_secret = '', private_key = ''
		WHERE licence_id = ? AND closed_at IS NULL`, at, licenceID); err != nil {
		return Opened{}, err
	}
	port, err := freePort(tx)
	if err != nil {
		return Opened{}, err
	}
	code, err := newCode()
	if err != nil {
		return Opened{}, err
	}
	secret, err := randString("abcdefghijklmnopqrstuvwxyz0123456789", 32)
	if err != nil {
		return Opened{}, err
	}
	pub, priv, err := newSSHKey()
	if err != nil {
		return Opened{}, err
	}
	exp := now.Add(ttl).UTC().Format(TimeFmt)
	res, err := tx.Exec(`INSERT INTO access_sessions (licence_id, install_id, code_hash, port, tunnel_user, tunnel_secret, public_key, private_key, opened_at, expires_at)
		VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?)`, licenceID, installID, hashKey(code), port, secret, pub, priv, at, exp)
	if err != nil {
		return Opened{}, err
	}
	id, _ := res.LastInsertId()
	user := fmt.Sprintf("s%d", id)
	if _, err := tx.Exec(`UPDATE access_sessions SET tunnel_user = ? WHERE id = ?`, user, id); err != nil {
		return Opened{}, err
	}
	a, err := scanAccess(tx.QueryRow(`SELECT `+accessCols+` FROM access_sessions WHERE id = ?`, id))
	if err != nil {
		return Opened{}, err
	}
	return Opened{Session: a, Code: code}, tx.Commit()
}

func freePort(tx *sql.Tx) (int, error) {
	rows, err := tx.Query(`SELECT port FROM access_sessions WHERE closed_at IS NULL`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	used := map[int]bool{}
	for rows.Next() {
		var p int
		if err := rows.Scan(&p); err != nil {
			return 0, err
		}
		used[p] = true
	}
	for p := PortFirst; p <= PortLast; p++ {
		if !used[p] {
			return p, rows.Err()
		}
	}
	return 0, ErrNoPort
}

// CurrentAccess is the licence's live session, or ErrNoActive. It also ends
// sessions whose time is up, so nothing stays open past expiry.
func (s *Store) CurrentAccess(licenceID int64, now time.Time) (AccessSession, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AccessSession{}, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return AccessSession{}, err
	}
	a, err := scanAccess(tx.QueryRow(`SELECT `+accessCols+` FROM access_sessions WHERE licence_id = ? AND closed_at IS NULL`, licenceID))
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Commit() // keeps the expiry sweep
		return AccessSession{}, ErrNoActive
	}
	if err != nil {
		return AccessSession{}, err
	}
	return a, tx.Commit()
}

// CloseAccess ends the licence's live session. by says who: "client" or "support".
func (s *Store) CloseAccess(licenceID int64, by string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE access_sessions SET closed_at = ?, closed_by = ?, tunnel_secret = '', private_key = ''
		WHERE licence_id = ? AND closed_at IS NULL`, now.UTC().Format(TimeFmt), by, licenceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoActive
	}
	return nil
}

// CloseAccessByID is the support side's way to end a session.
func (s *Store) CloseAccessByID(id int64, by string, now time.Time) error {
	res, err := s.db.Exec(`UPDATE access_sessions SET closed_at = ?, closed_by = ?, tunnel_secret = '', private_key = ''
		WHERE id = ? AND closed_at IS NULL`, now.UTC().Format(TimeFmt), by, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNoActive
	}
	return nil
}

// ClaimAccess is support entering the client's code. A code works once, only
// within codeWindow of being issued, and only while the session is live.
func (s *Store) ClaimAccess(code string, now time.Time) (AccessSession, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AccessSession{}, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return AccessSession{}, err
	}
	rows, err := tx.Query(`SELECT `+accessCols+`, code_hash, (SELECT customer FROM licences WHERE id = licence_id)
		FROM access_sessions WHERE closed_at IS NULL AND claimed_at IS NULL AND opened_at > ?`,
		now.Add(-codeWindow).UTC().Format(TimeFmt))
	if err != nil {
		return AccessSession{}, err
	}
	want := hashKey(NormaliseCode(code))
	var found *AccessSession
	for rows.Next() {
		var a AccessSession
		var hash, cust string
		if err := rows.Scan(&a.ID, &a.LicenceID, &a.InstallID, &a.Port, &a.TunnelUser, &a.Secret, &a.PublicKey, &a.PrivateKey,
			&a.OpenedAt, &a.ExpiresAt, &a.ClaimedAt, &a.ClosedAt, &a.ClosedBy, &hash, &cust); err != nil {
			rows.Close()
			return AccessSession{}, err
		}
		a.Customer = cust
		if subtle.ConstantTimeCompare([]byte(hash), []byte(want)) == 1 {
			c := a
			found = &c
		}
	}
	rows.Close()
	if found == nil {
		return AccessSession{}, ErrBadCode
	}
	at := now.UTC().Format(TimeFmt)
	if _, err := tx.Exec(`UPDATE access_sessions SET claimed_at = ? WHERE id = ?`, at, found.ID); err != nil {
		return AccessSession{}, err
	}
	found.ClaimedAt = &at
	return *found, tx.Commit()
}

// ClaimedAccess is a claimed, still-live session with its key, so support can
// get the connection details again after claiming.
func (s *Store) ClaimedAccess(id int64, now time.Time) (AccessSession, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return AccessSession{}, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return AccessSession{}, err
	}
	a, err := scanAccess(tx.QueryRow(`SELECT `+accessCols+` FROM access_sessions WHERE id = ? AND closed_at IS NULL AND claimed_at IS NOT NULL`, id))
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Commit() // keeps the expiry sweep
		return AccessSession{}, ErrNoActive
	}
	if err != nil {
		return AccessSession{}, err
	}
	var cust string
	_ = tx.QueryRow(`SELECT customer FROM licences WHERE id = ?`, a.LicenceID).Scan(&cust)
	a.Customer = cust
	return a, tx.Commit()
}

// Tunnel is one live session's login for the relay.
type Tunnel struct {
	User      string `json:"user"`
	Secret    string `json:"secret"`
	Port      int    `json:"port"`
	ExpiresAt string `json:"expires_at"`
}

// ActiveTunnels is what the relay should accept right now.
func (s *Store) ActiveTunnels(now time.Time) ([]Tunnel, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT tunnel_user, tunnel_secret, port, expires_at FROM access_sessions WHERE closed_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	out := []Tunnel{}
	for rows.Next() {
		var t Tunnel
		if err := rows.Scan(&t.User, &t.Secret, &t.Port, &t.ExpiresAt); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, t)
	}
	rows.Close()
	return out, tx.Commit()
}

// AccessSessions lists recent sessions, newest first, without secrets.
func (s *Store) AccessSessions(limit int, now time.Time) ([]AccessSession, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := endExpired(tx, now); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT `+accessCols+`, (SELECT customer FROM licences WHERE id = licence_id)
		FROM access_sessions ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	out := []AccessSession{}
	for rows.Next() {
		var a AccessSession
		if err := rows.Scan(&a.ID, &a.LicenceID, &a.InstallID, &a.Port, &a.TunnelUser, &a.Secret, &a.PublicKey, &a.PrivateKey,
			&a.OpenedAt, &a.ExpiresAt, &a.ClaimedAt, &a.ClosedAt, &a.ClosedBy, &a.Customer); err != nil {
			rows.Close()
			return nil, err
		}
		a.Secret, a.PrivateKey, a.PublicKey = "", "", ""
		out = append(out, a)
	}
	rows.Close()
	return out, tx.Commit()
}
