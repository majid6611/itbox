package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"it-platform/voip/internal/dbx"
	"log"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"it-platform/voip/internal/ami"
	"it-platform/voip/internal/auth"
	"it-platform/voip/internal/pbx"
)

type Server struct {
	DB  *pgxpool.Pool
	AMI *ami.Client
	// ConfigDir is the volume shared with the asterisk container, where
	// the generated pjsip/extensions/voicemail files go.
	ConfigDir string
	// SoundsDir is the volume shared with asterisk where the phone-menu
	// greeting lives (asterisk sees it at /var/lib/itp-sounds).
	SoundsDir string
	// CDRFile is Asterisk's call log (cdr_csv's Master.csv), read-only.
	CDRFile string
	// SpoolDir is Asterisk's voicemail folder for the default context
	// (<spool>/voicemail/default), where each mailbox keeps its messages.
	SpoolDir string

	// lastApplied is a fingerprint of the config last written, so Reconcile
	// can tell when the database changed underneath us.
	lastApplied string

	// applyMu serializes regenerate-and-reload, so two saves at once
	// can't interleave writing files from two different DB snapshots.
	applyMu sync.Mutex
}

func NewRouter(s *Server) http.Handler {
	router := chi.NewMux()
	// No $schema links in responses — same as core's apiConfig (see
	// backend/internal/api/api.go for why huma's guess at them is wrong
	// behind this platform's plain-HTTP nginx).
	config := huma.DefaultConfig("Phone Module API", "1.0.0")
	config.CreateHooks = nil
	api := humachi.New(router, config)

	huma.Register(api, huma.Operation{
		OperationID: "voip-health",
		Method:      "GET",
		Path:        "/api/portal/voip/health",
		Summary:     "Health check",
	}, func(ctx context.Context, in *HealthInput) (*HealthOutput, error) {
		out := &HealthOutput{}
		out.Body.OK = true
		return out, nil
	})

	registerExtensions(api, s)
	registerSettings(api, s)
	registerIVR(api, s)
	registerCalls(api, s)
	registerPortal(api, s)
	registerVoicemail(api, s)

	// Audio is served by net/http directly (not a huma operation) so the
	// browser's player can seek: http.ServeContent handles Range requests.
	router.Get("/api/portal/voip/voicemail/{id}/audio", s.handleVoicemailAudio)

	return router
}

// internalError logs the real cause server-side and returns a generic 500
// to the client — the raw error text (a DB/AMI driver message) can reveal
// internal infrastructure details and has no reason to leave this process
// for a failure the caller didn't cause.
func internalError(msg string, err error) huma.StatusError {
	log.Printf("%s: %v", msg, err)
	dbx.SystemLog("error", "%s: %v", msg, err)
	return huma.Error500InternalServerError(msg)
}

func (s *Server) requireAdminAuth(ctx context.Context, sessionToken string) error {
	if _, err := auth.ValidateAdminSession(ctx, s.DB, sessionToken); err != nil {
		return huma.Error401Unauthorized("not authenticated")
	}
	return nil
}

func (s *Server) requireEmployeeAuth(ctx context.Context, sessionToken string) (string, error) {
	username, err := auth.ValidateEmployeeSession(ctx, s.DB, sessionToken)
	if err != nil {
		return "", huma.Error401Unauthorized("not authenticated")
	}
	return username, nil
}

// serverAddress is the LAN IP phones should register to, as Asterisk
// itself detected it (see the asterisk image's entrypoint.sh) — "" if
// Asterisk isn't answering, and the browser falls back to its own idea.
func (s *Server) serverAddress(ctx context.Context) string {
	ip, err := s.AMI.Getvar(ctx, "ENV(SERVER_IP)")
	if err != nil {
		return ""
	}
	return ip
}

func newPassword() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Apply regenerates Asterisk's config from the database and reloads it.
// Asterisk not answering isn't an error here: the files are already
// written, and Asterisk reads them itself whenever it next starts — the
// panel's "PBX offline" status is what tells the admin something's wrong.
func (s *Server) Apply(ctx context.Context) error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()

	exts, err := s.loadExtensions(ctx)
	if err != nil {
		return err
	}
	st, err := s.loadSettings(ctx)
	if err != nil {
		return err
	}
	ivr, err := s.loadIVR(ctx)
	if err != nil {
		return err
	}
	files := pbx.Render(exts, st, ivr)
	if err := pbx.Write(s.ConfigDir, files); err != nil {
		return err
	}
	s.lastApplied = fingerprint(files)
	if err := s.AMI.Command(ctx, "module reload res_pjsip.so", "dialplan reload", "voicemail reload"); err != nil {
		log.Printf("reload asterisk (config written, will apply on its next start): %v", err)
		dbx.SystemLog("warn", "Phone system config saved but Asterisk could not reload it (it will apply on the next restart): %v", err)
	}
	return nil
}

func (s *Server) loadExtensions(ctx context.Context) ([]pbx.Extension, error) {
	rows, err := s.DB.Query(ctx, `SELECT number, name, password, in_main_group, dnd, forward_to FROM voip_extensions ORDER BY number`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var exts []pbx.Extension
	for rows.Next() {
		var e pbx.Extension
		if err := rows.Scan(&e.Number, &e.Name, &e.Password, &e.InMainGroup, &e.DND, &e.ForwardTo); err != nil {
			return nil, err
		}
		exts = append(exts, e)
	}
	return exts, rows.Err()
}

func (s *Server) loadSettings(ctx context.Context) (pbx.Settings, error) {
	var st pbx.Settings
	err := s.DB.QueryRow(ctx, `
		SELECT trunk_enabled, trunk_host, trunk_username, trunk_password, trunk_caller_id, allow_international
		FROM voip_settings WHERE id = true
	`).Scan(&st.TrunkEnabled, &st.TrunkHost, &st.TrunkUsername, &st.TrunkPassword, &st.TrunkCallerID, &st.AllowInternational)
	return st, err
}

// fingerprint identifies a rendered config so two can be compared cheaply.
func fingerprint(files map[string]string) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		h.Write([]byte(files[n]))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Reconcile re-applies the config whenever what the database says no longer
// matches what was last written. Other parts of the platform change phone
// rows directly (signing a leaver's phone out, for one), and this is how
// those changes reach Asterisk without anyone calling this service.
func (s *Server) Reconcile(ctx context.Context) {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		exts, err := s.loadExtensions(ctx)
		if err != nil {
			continue
		}
		st, err := s.loadSettings(ctx)
		if err != nil {
			continue
		}
		ivr, err := s.loadIVR(ctx)
		if err != nil {
			continue
		}
		s.applyMu.Lock()
		same := fingerprint(pbx.Render(exts, st, ivr)) == s.lastApplied
		s.applyMu.Unlock()
		if !same {
			if err := s.Apply(ctx); err != nil {
				log.Printf("reconcile phone config: %v", err)
			}
		}
	}
}
