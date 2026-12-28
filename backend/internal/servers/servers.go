// Package servers keeps the worker servers: who they are, the keys the link
// and SSH use, and which modules live on them.
package servers

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/link"
	"it-platform/backend/internal/moduledb"
)

// JoinWindow is how long a join command works.
const JoinWindow = 15 * time.Minute

// The link's addresses run out here.
const maxID = 250

// Server is one worker.
type Server struct {
	ID      int
	Name    string
	Address string // on the office network
	Joined  bool
	Modules []string
}

// LinkIP is the worker's address on the link.
func (s Server) LinkIP() string { return linkIP(s.ID) }

func linkIP(id int) string { return fmt.Sprintf("10.77.0.%d", id+1) }

type Service struct {
	db  *pgxpool.Pool
	dir string // keys and link.json, shared with the link service
}

func New(db *pgxpool.Pool, dir string) *Service { return &Service{db: db, dir: dir} }

var nameRule = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)

// ErrInvalid marks a problem the person can fix; its text is for them.
var ErrInvalid = errors.New("invalid")

type invalid string

func (e invalid) Error() string        { return string(e) }
func (e invalid) Is(target error) bool { return target == ErrInvalid }

// Keys are the public halves a worker is given in its join command.
type Keys struct {
	Link string // WireGuard public key
	SSH  string // SSH public key
}

// Keys creates the main server's two key pairs the first time they are needed.
func (s *Service) Keys(ctx context.Context) (Keys, error) {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return Keys{}, err
	}
	c, err := link.Read(s.dir)
	if err != nil {
		return Keys{}, err
	}
	if c.PrivateKey == "" {
		key, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			return Keys{}, err
		}
		c.PrivateKey = base64.StdEncoding.EncodeToString(key.Bytes())
		if err := link.Write(s.dir, c); err != nil {
			return Keys{}, err
		}
	}
	raw, err := base64.StdEncoding.DecodeString(c.PrivateKey)
	if err != nil {
		return Keys{}, err
	}
	private, err := ecdh.X25519().NewPrivateKey(raw)
	if err != nil {
		return Keys{}, err
	}
	sshKey := filepath.Join(s.dir, "ssh_key")
	if _, err := os.Stat(sshKey); errors.Is(err, fs.ErrNotExist) {
		cmd := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "itbox", "-f", sshKey)
		if out, err := cmd.CombinedOutput(); err != nil {
			return Keys{}, fmt.Errorf("ssh-keygen: %w: %s", err, out)
		}
	}
	pub, err := os.ReadFile(sshKey + ".pub")
	if err != nil {
		return Keys{}, err
	}
	return Keys{Link: base64.StdEncoding.EncodeToString(private.PublicKey().Bytes()), SSH: strings.TrimSpace(string(pub))}, nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Add records a new worker and returns the one-time code that joins it.
func (s *Service) Add(ctx context.Context, name string) (Server, string, error) {
	name = strings.TrimSpace(name)
	if !nameRule.MatchString(name) {
		return Server{}, "", invalid("Give the server a short name: letters, numbers and spaces.")
	}
	var id int
	err := s.db.QueryRow(ctx, `
		INSERT INTO servers (id, name)
		SELECT n, $1 FROM generate_series(1, $2) n WHERE NOT EXISTS (SELECT FROM servers WHERE id = n)
		ORDER BY n LIMIT 1
		ON CONFLICT (name) DO NOTHING RETURNING id`, name, maxID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Server{}, "", invalid("A server with that name is already listed.")
	}
	if err != nil {
		return Server{}, "", err
	}
	token, err := s.NewToken(ctx, id)
	return Server{ID: id, Name: name}, token, err
}

// NewToken makes a fresh join code, for a first join or to join again (after
// the main server was restored, or the worker reinstalled).
func (s *Service) NewToken(ctx context.Context, id int) (string, error) {
	token := rand.Text()
	tag, err := s.db.Exec(ctx, `UPDATE servers SET join_hash = $2, join_expires = $3 WHERE id = $1`,
		id, hashToken(token), time.Now().Add(JoinWindow))
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		return "", invalid("That server is not in the list.")
	}
	return token, nil
}

var hostKeyRule = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/=]{60,100}$`)

// Join records what a worker says about itself. The code works once.
func (s *Service) Join(ctx context.Context, token, publicKey, hostKey, address string) (Server, error) {
	if raw, err := base64.StdEncoding.DecodeString(publicKey); err != nil || len(raw) != 32 {
		return Server{}, invalid("bad link key")
	}
	if f := strings.Fields(hostKey); len(f) >= 2 {
		hostKey = f[0] + " " + f[1]
	}
	if !hostKeyRule.MatchString(hostKey) {
		return Server{}, invalid("bad SSH host key")
	}
	ip := net.ParseIP(address)
	if ip == nil || ip.To4() == nil || ip.IsLoopback() {
		return Server{}, invalid("bad address")
	}
	var w Server
	err := s.db.QueryRow(ctx, `
		UPDATE servers SET public_key = $2, host_key = $3, address = $4, joined_at = now(), join_hash = '', join_expires = NULL
		WHERE join_hash = $1 AND join_hash <> '' AND join_expires > now() RETURNING id, name, address`,
		hashToken(token), publicKey, hostKey, ip.String()).Scan(&w.ID, &w.Name, &w.Address)
	if errors.Is(err, pgx.ErrNoRows) {
		return Server{}, invalid("This join command has expired or was already used. Make a new one in ITBox.")
	}
	if err != nil {
		return Server{}, err
	}
	w.Joined = true
	return w, s.Publish(ctx)
}

const selectServers = `
	SELECT s.id, s.name, s.address, s.joined_at IS NOT NULL,
		ARRAY(SELECT module_id FROM module_servers m WHERE m.server_id = s.id ORDER BY module_id)
	FROM servers s`

func scan(row pgx.CollectableRow) (Server, error) {
	var w Server
	err := row.Scan(&w.ID, &w.Name, &w.Address, &w.Joined, &w.Modules)
	return w, err
}

func (s *Service) List(ctx context.Context) ([]Server, error) {
	rows, err := s.db.Query(ctx, selectServers+` ORDER BY s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// Get returns one worker.
func (s *Service) Get(ctx context.Context, id int) (Server, error) {
	rows, err := s.db.Query(ctx, selectServers+` WHERE s.id = $1`, id)
	if err != nil {
		return Server{}, err
	}
	w, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return Server{}, invalid("That server is not in the list.")
	}
	return w, err
}

// Of returns the worker a module is placed on; ok is false for the main server.
func (s *Service) Of(ctx context.Context, moduleID string) (Server, bool, error) {
	rows, err := s.db.Query(ctx, selectServers+` JOIN module_servers ms ON ms.server_id = s.id WHERE ms.module_id = $1`, moduleID)
	if err != nil {
		return Server{}, false, err
	}
	w, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return Server{}, false, nil
	}
	return w, err == nil, err
}

// Place records where a module lives; id 0 is the main server.
func (s *Service) Place(ctx context.Context, moduleID string, id int) error {
	if id == 0 {
		if _, err := s.db.Exec(ctx, `DELETE FROM module_servers WHERE module_id = $1`, moduleID); err != nil {
			return err
		}
	} else if _, err := s.db.Exec(ctx, `
		INSERT INTO module_servers (module_id, server_id) VALUES ($1, $2)
		ON CONFLICT (module_id) DO UPDATE SET server_id = EXCLUDED.server_id`, moduleID, id); err != nil {
		return err
	}
	return s.Publish(ctx)
}

// Remove forgets a worker with nothing installed on it.
func (s *Service) Remove(ctx context.Context, id int) error {
	w, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if len(w.Modules) > 0 {
		return invalid("Uninstall the modules on this server first: " + strings.Join(w.Modules, ", ") + ".")
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM servers WHERE id = $1`, id); err != nil {
		return err
	}
	return s.Publish(ctx)
}

// Publish writes what the link service and SSH need from the database. It is
// repeated at start, since a restored database changes the answer.
func (s *Service) Publish(ctx context.Context) error {
	rows, err := s.db.Query(ctx, `
		SELECT s.id, s.address, s.public_key, s.host_key,
			ARRAY(SELECT module_id FROM module_servers m WHERE m.server_id = s.id ORDER BY module_id)
		FROM servers s WHERE s.joined_at IS NOT NULL ORDER BY s.id`)
	if err != nil {
		return err
	}
	var peers []link.Peer
	var known strings.Builder
	for rows.Next() {
		var id int
		var address, publicKey, hostKey string
		var modules []string
		if err := rows.Scan(&id, &address, &publicKey, &hostKey, &modules); err != nil {
			return err
		}
		logins := []string{}
		for _, m := range modules {
			logins = append(logins, moduledb.Login(m))
		}
		peers = append(peers, link.Peer{PublicKey: publicKey, Endpoint: address, IP: linkIP(id), Logins: logins})
		fmt.Fprintf(&known, "%s %s\n", linkIP(id), hostKey)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(peers) == 0 {
		if _, err := os.Stat(filepath.Join(s.dir, "link.json")); errors.Is(err, fs.ErrNotExist) {
			return nil // workers were never used here
		}
	}
	if _, err := s.Keys(ctx); err != nil {
		return err
	}
	c, err := link.Read(s.dir)
	if err != nil {
		return err
	}
	c.Peers = peers
	if err := os.WriteFile(filepath.Join(s.dir, "known_hosts"), []byte(known.String()), 0o600); err != nil {
		return err
	}
	return link.Write(s.dir, c)
}

// ConfigureSSH tells this process's ssh, which Docker runs to reach workers,
// which key to use and which hosts to trust.
func (s *Service) ConfigureSSH(home string) error {
	dir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config"), []byte(fmt.Sprintf(`Host 10.77.0.*
	User root
	IdentityFile %[1]s/ssh_key
	UserKnownHostsFile %[1]s/known_hosts
	StrictHostKeyChecking yes
	ConnectTimeout 5
	ServerAliveInterval 5
	ServerAliveCountMax 3
	ControlMaster auto
	ControlPath /tmp/ssh-%%C
	ControlPersist 60
`, s.dir)), 0o600)
}
