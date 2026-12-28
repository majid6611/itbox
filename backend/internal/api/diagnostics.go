package api

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/version"
)

type DiagnosticsInput struct {
	SessionToken string `cookie:"itp_session"`
	ClientIP     string `header:"X-Real-IP"`
}

// buildDiagnostics writes the one file an admin sends to support: versions,
// what is running and what isn't, the health list, recent problems and the
// tail of each module's log. Passwords/keys in the logs are masked and email addresses
// replaced, so it is safe to attach to a ticket — but the admin is still
// told to look before sending. Nothing about people's files or messages.
func (s *Server) buildDiagnostics(ctx context.Context) string {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	section := func(title string) { line("\n===== %s =====", title) }

	host, _ := os.Hostname()
	line("IT platform diagnostics")
	line("Created:    %s", time.Now().UTC().Format(time.RFC3339))
	line("Version:    %s", version.Version)
	line("Domain:     %s", s.Modules.BaseDomain())
	line("HTTPS:      %v", s.Modules.HTTPS())
	line("Backend:    %s", host)

	section("Machine")
	if mem, err := memUsedPct(); err == nil {
		line("Memory used: %.0f%%", mem)
	}
	if disk, err := diskUsedPct(s.Modules.DataDir()); err == nil {
		line("Disk used:   %.0f%%", disk)
	}
	if free, err := diskFreeGB(s.Modules.DataDir()); err == nil {
		line("Disk free:   %.1f GB", free)
	}
	if l, err := load1(); err == nil {
		line("Load (1 min): %.2f", l)
	}
	line("Uptime: %d hours", uptimeSecs()/3600)

	section("Health")
	if checks, err := s.healthChecks(ctx); err != nil {
		line("(couldn't read: %v)", err)
	} else {
		for _, c := range checks {
			line("%-5s %s — %s", strings.ToUpper(c.Status), c.Name, c.Detail)
		}
	}

	section("Modules (saved status / what the containers are doing now)")
	statuses, err := s.Modules.ListStatuses(ctx)
	if err != nil {
		line("(couldn't read: %v)", err)
	}
	var installed []string
	for _, st := range statuses {
		if st.Status == "not_installed" {
			continue
		}
		installed = append(installed, st.ModuleID)
		ver := "?"
		if m, ok := s.Registry.Get(st.ModuleID); ok {
			ver = m.Version
		}
		live := "ok"
		if ok, detail, err := s.Modules.Health(ctx, st.ModuleID); err != nil {
			live = "unknown (" + err.Error() + ")"
		} else if !ok {
			live = "PROBLEM: " + detail
		}
		line("%-20s v%-8s saved=%-10s now=%s", st.ModuleID, ver, st.Status, live)
	}

	section("Recent warnings and errors (system log, newest first)")
	if events, _, err := s.SystemLog.List(ctx, syslog.Filter{Level: "warn", Limit: 100}); err != nil {
		line("(couldn't read: %v)", err)
	} else if len(events) == 0 {
		line("(none)")
	} else {
		for _, e := range events {
			line("%s %-5s %-18s %s", e.At.UTC().Format("2006-01-02 15:04"), e.Level, e.Source, e.Message)
		}
	}

	section("Platform log (last 80 lines)")
	if text, err := s.Docker.SelfLogs(ctx, host, 80); err != nil {
		line("(couldn't read: %v)", err)
	} else {
		line("%s", strings.TrimRight(redact(text), "\n"))
	}
	for _, id := range installed {
		section("Module log: " + id + " (last 60 lines)")
		engine, err := s.Modules.DockerFor(ctx, id)
		if err != nil {
			line("(couldn't read: %v)", err)
			continue
		}
		if text, err := engine.ProjectLogs(ctx, s.Modules.ProjectName(id), 60); err != nil {
			line("(couldn't read: %v)", err)
		} else if strings.TrimSpace(text) == "" {
			line("(nothing logged)")
		} else {
			line("%s", strings.TrimRight(redact(text), "\n"))
		}
	}
	return scrub(b.String())
}

func registerDiagnostics(api huma.API, s *Server) {
	huma.Register(api, huma.Operation{
		OperationID: "diagnostics",
		Method:      "GET",
		Path:        "/api/diagnostics",
		Summary:     "A text file for support: versions, health, recent problems and log tails (passwords and email addresses masked)",
	}, func(ctx context.Context, in *DiagnosticsInput) (*huma.StreamResponse, error) {
		email, err := s.requireAuth(ctx, in.SessionToken)
		if err != nil {
			return nil, err
		}
		s.Audit.Record(audit.Entry{Actor: email, ActorKind: "admin", Action: "download-diagnostics", IP: in.ClientIP, Status: 200})
		text := s.buildDiagnostics(ctx)
		name := "it-platform-diagnostics-" + time.Now().UTC().Format("20060102-1504") + ".txt"
		return &huma.StreamResponse{Body: func(hctx huma.Context) {
			hctx.SetHeader("Content-Type", "text/plain; charset=utf-8")
			hctx.SetHeader("Content-Disposition", `attachment; filename="`+name+`"`)
			_, _ = hctx.BodyWriter().Write([]byte(text))
		}}, nil
	})
}
