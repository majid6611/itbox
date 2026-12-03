package modules

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// dbCAStore keeps the platform's certificate authority in the database (see
// migration 0024), so it travels with backups.
type dbCAStore struct{ m *Manager }

func (s dbCAStore) Load(ctx context.Context) ([]byte, []byte, error) {
	var cert, key string
	err := s.m.db.QueryRow(ctx, `SELECT cert_pem, key_pem FROM platform_ca WHERE id = true`).Scan(&cert, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return []byte(cert), []byte(key), nil
}

func (s dbCAStore) Save(ctx context.Context, certPEM, keyPEM []byte) error {
	_, err := s.m.db.Exec(ctx, `INSERT INTO platform_ca (id, cert_pem, key_pem) VALUES (true, $1, $2) ON CONFLICT (id) DO NOTHING`, string(certPEM), string(keyPEM))
	return err
}

// initHTTPS loads the saved HTTPS setting into the proxy at start-up.
func (m *Manager) initHTTPS(ctx context.Context) error {
	m.proxy.SetCAStore(dbCAStore{m})
	var on bool
	if err := m.db.QueryRow(ctx, `SELECT https_enabled FROM platform_settings WHERE id = true`).Scan(&on); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load https setting: %w", err)
	}
	m.proxy.SetHTTPS(on)
	return nil
}

// HTTPS reports whether the platform is served over HTTPS.
func (m *Manager) HTTPS() bool { return m.proxy.HTTPS() }

// CACertPEM is the certificate to install on devices so they trust the
// platform's HTTPS sites. Creates the authority the first time.
func (m *Manager) CACertPEM(ctx context.Context) ([]byte, error) {
	return m.proxy.CACertPEM(ctx)
}

// SetHTTPS switches HTTPS mode and rewrites the main site and every running
// module's nginx config to match. If rewriting fails part-way the setting is
// still saved: ApplyHTTPS (run at every start) finishes the job.
func (m *Manager) SetHTTPS(ctx context.Context, on bool) error {
	if on {
		// Create the authority before anything depends on it.
		if _, err := m.proxy.CACertPEM(ctx); err != nil {
			return err
		}
	}
	if _, err := m.db.Exec(ctx, `UPDATE platform_settings SET https_enabled = $1 WHERE id = true`, on); err != nil {
		return fmt.Errorf("save https setting: %w", err)
	}
	m.proxy.SetHTTPS(on)
	return m.ApplyHTTPS(ctx)
}

// ApplyHTTPS (re)writes the main site's and all running modules' nginx config
// for the current mode. In HTTPS mode this also renews certificates that are
// close to expiring, which is why it runs at every start.
func (m *Manager) ApplyHTTPS(ctx context.Context) error {
	if err := m.proxy.ApplyMainSite(ctx, m.BaseDomain()); err != nil {
		return err
	}
	rows, err := m.db.Query(ctx, `SELECT module_id FROM installed_modules WHERE status = 'running'`)
	if err != nil {
		return fmt.Errorf("list running modules: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		manifest, ok := m.registry.Get(id)
		if !ok || len(manifest.Routes) == 0 {
			continue
		}
		targets, err := m.routeTargets(ctx, id, manifest.Routes, manifest.NeedsTLS)
		if err != nil {
			return err
		}
		if err := m.proxy.SetRoutes(ctx, id, targets); err != nil {
			return fmt.Errorf("route %s: %w", id, err)
		}
	}
	return nil
}
