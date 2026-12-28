// Package access holds the one rule for which modules a person may use: a
// module is refused only when every group they are in has it unticked.
// Someone in no group gets everything. The platform's own routes and the
// check nginx makes before passing a request to a module both ask here.
package access

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/backend/internal/directory"
)

// Modules are the only ones ever checked. Video is not among them: guests join
// by link without signing in, so a rule for it could not be enforced.
var Modules = []string{"fileshare-webdav", "calendar-radicale", "contacts-radicale", "wiki", "chat", "tasks", "meeting-transcripts", "ai-assistant", "email"}

func Governed(moduleID string) bool { return slices.Contains(Modules, moduleID) }

// Off is one unticked box. Only these are stored.
type Off struct {
	Group  string `json:"group"`
	Module string `json:"module"`
}

type GroupLister func(ctx context.Context) ([]directory.Group, error)

const cacheFor = 30 * time.Second

type snapshot struct {
	off    map[Off]bool
	groups map[string][]string // lowercase username -> groups
	loaded time.Time
}

type Checker struct {
	db     *pgxpool.Pool
	lister GroupLister

	// One lock around loading too: after Invalidate, nobody can be answered
	// from, or put back, what was true before.
	mu    sync.Mutex
	cache *snapshot
}

func New(db *pgxpool.Pool, groups GroupLister) *Checker {
	return &Checker{db: db, lister: groups}
}

func (c *Checker) load(ctx context.Context) (*snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache != nil && time.Since(c.cache.loaded) < cacheFor {
		return c.cache, nil
	}
	rows, err := c.List(ctx)
	if err != nil {
		return nil, err
	}
	snap := &snapshot{off: map[Off]bool{}, groups: map[string][]string{}, loaded: time.Now()}
	for _, o := range rows {
		snap.off[o] = true
	}
	// With nothing unticked the directory is never asked, so an install that
	// doesn't use this behaves as before, even when the directory is down.
	if len(rows) > 0 {
		groups, err := c.lister(ctx)
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			for _, m := range g.Members {
				m = strings.ToLower(m)
				snap.groups[m] = append(snap.groups[m], g.Name)
			}
		}
	}
	c.cache = snap
	return snap, nil
}

func (s *snapshot) denies(username, moduleID string) bool {
	groups := s.groups[strings.ToLower(username)]
	if len(groups) == 0 || !Governed(moduleID) {
		return false
	}
	for _, g := range groups {
		if !s.off[Off{g, moduleID}] {
			return false
		}
	}
	return true
}

// Restricted reports whether anything is unticked at all. While nothing is, no
// request is refused for any reason.
func (c *Checker) Restricted(ctx context.Context) (bool, error) {
	if c == nil {
		return false, nil
	}
	snap, err := c.load(ctx)
	if err != nil {
		return true, err
	}
	return len(snap.off) > 0, nil
}

// Allowed reports whether username may use moduleID. On an error the answer is
// false: something is restricted and it can't be told whether this is it.
func (c *Checker) Allowed(ctx context.Context, username, moduleID string) (bool, error) {
	if c == nil || !Governed(moduleID) {
		return true, nil
	}
	snap, err := c.load(ctx)
	if err != nil {
		return false, err
	}
	return !snap.denies(username, moduleID), nil
}

// Denied lists the modules username may not use, in Modules order.
func (c *Checker) Denied(ctx context.Context, username string) ([]string, error) {
	out := []string{}
	if c == nil {
		return out, nil
	}
	snap, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	for _, m := range Modules {
		if snap.denies(username, m) {
			out = append(out, m)
		}
	}
	return out, nil
}

// DeniedUsers lists who is refused moduleID, sorted.
func (c *Checker) DeniedUsers(ctx context.Context, moduleID string) ([]string, error) {
	if c == nil {
		return nil, nil
	}
	snap, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for user := range snap.groups {
		if snap.denies(user, moduleID) {
			out = append(out, user)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (c *Checker) List(ctx context.Context) ([]Off, error) {
	rows, err := c.db.Query(ctx, `SELECT group_name, module_id FROM module_access_off ORDER BY group_name, module_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Off])
}

// Replace sets the unticked boxes of the named modules; rows of other modules
// (ones not installed right now) are kept.
func (c *Checker) Replace(ctx context.Context, modules []string, off []Off) error {
	err := pgx.BeginFunc(ctx, c.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM module_access_off WHERE module_id = ANY($1)`, modules); err != nil {
			return err
		}
		for _, o := range off {
			if _, err := tx.Exec(ctx, `INSERT INTO module_access_off (group_name, module_id) VALUES ($1, $2) ON CONFLICT DO NOTHING`, o.Group, o.Module); err != nil {
				return err
			}
		}
		return nil
	})
	c.Invalidate()
	return err
}

func (c *Checker) DeleteGroup(ctx context.Context, group string) error {
	if c == nil {
		return nil
	}
	_, err := c.db.Exec(ctx, `DELETE FROM module_access_off WHERE group_name = $1`, group)
	c.Invalidate()
	return err
}

// Invalidate drops the cache; call it after groups or memberships change.
func (c *Checker) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = nil
}
