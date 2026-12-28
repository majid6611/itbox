package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	// Built-in timezone data: the runtime image has none, and repeating events
	// need real zones to keep their clock time across daylight saving.
	_ "time/tzdata"

	"it-platform/backend/internal/access"
	"it-platform/backend/internal/api"
	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/config"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/link"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/registryclient"
	"it-platform/backend/internal/servers"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	linkDir := os.Getenv("LINK_DIR")
	if linkDir == "" {
		linkDir = "/app/data/link"
	}
	// The link to second servers runs as its own service, apart from the
	// platform: it needs the host's network, and nothing else.
	if len(os.Args) > 1 && os.Args[1] == "link" {
		if err := link.Run(ctx, linkDir); err != nil {
			log.Fatalf("link: %v", err)
		}
		return
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	pool, err := db.Connect(startup, cfg.DatabaseURL)
	cancel()
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer func() {
		closed := make(chan struct{})
		go func() { pool.Close(); close(closed) }()
		select {
		case <-closed:
		case <-time.After(5 * time.Second):
			log.Print("database pool still busy at shutdown")
		}
	}()

	if err := db.Migrate(ctx, pool, cfg.DatabaseURL, cfg.SnapshotDir); err != nil {
		log.Fatalf("db migrate: %v", err)
	}

	authService := auth.NewService(pool)
	if err := authService.EnsureAdmin(ctx, cfg.AdminEmail, cfg.AdminPassword); err != nil {
		log.Fatalf("seed admin: %v", err)
	}
	employeeService := employee.NewService(pool)

	registry, err := modules.NewRegistry(cfg.ModulesDir)
	if err != nil {
		log.Fatalf("load module registry: %v", err)
	}

	dockerClient := docker.NewClient()
	proxyManager := proxy.NewManager(dockerClient, cfg.NginxConfDir, cfg.NginxContainerName)
	regClient := registryclient.New(cfg.ModuleUpdateRepo)
	moduleManager, err := modules.NewManager(ctx, registry, dockerClient, proxyManager, pool, cfg.DataDir, cfg.BaseDomain, cfg.DatabaseURL, regClient)
	if err != nil {
		log.Fatalf("module manager: %v", err)
	}

	moduleManager.SnapshotDir = cfg.SnapshotDir
	serverList := servers.New(pool, linkDir)
	moduleManager.Servers = serverList
	syslog.Default = syslog.NewService(pool)
	syslog.Info("platform", "Platform started (version %s)", version.Version)
	srv := &api.Server{
		Auth:                 authService,
		Employee:             employeeService,
		Docker:               dockerClient,
		Modules:              moduleManager,
		Servers:              serverList,
		Registry:             registry,
		DB:                   pool,
		Audit:                audit.NewService(pool),
		SystemLog:            syslog.Default,
		DatabaseURL:          cfg.DatabaseURL,
		SnapshotDir:          cfg.SnapshotDir,
		GatewayContainerName: cfg.GatewayContainerName,
		MonitorURL:           cfg.MonitorURL,
		DefaultLanguage:      cfg.DefaultLanguage,
		UpdateRepo:           cfg.ModuleUpdateRepo,
	}
	srv.Access = access.New(pool, srv.ListGroups)
	listener, err := net.Listen("tcp", cfg.ListenAddr)
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	router := api.NewRouter(srv)
	moduleManager.FailInterruptedInstalls(ctx)
	if err := moduleManager.SyncDatabaseAccess(ctx); err != nil {
		syslog.Error("platform", "Couldn't set the modules' database permissions: %v", err)
	}
	// A problem here must not stop the platform: only second servers need it.
	if home, err := os.UserHomeDir(); err != nil {
		syslog.Error("platform", "Couldn't set up access to the other servers: %v", err)
	} else if err := serverList.ConfigureSSH(home); err != nil {
		syslog.Error("platform", "Couldn't set up access to the other servers: %v", err)
	}
	if err := serverList.Publish(ctx); err != nil {
		syslog.Error("platform", "Couldn't set up the link to the other servers: %v", err)
	}
	srv.StartBackground(ctx)

	// Bring nginx in line with the saved settings at every start (the main
	// site's address, and in HTTPS mode every certificate), then once a day:
	// that is what renews a certificate that is getting old.
	go func() {
		apply := func() error {
			// Always the full pass: in either mode every address's nginx
			// config must be current (the Let's Encrypt challenge path, for one).
			err := moduleManager.ApplyHTTPS(ctx)
			if err != nil {
				syslog.Error("platform", "Couldn't apply the web server settings: %v", err)
			}
			return err
		}
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		// After a failure try again soon (the web server may not have been up
		// yet), then less often; an address left unwritten may lack its check.
		retry := time.Minute
		for ctx.Err() == nil {
			var again <-chan time.Time
			if apply() != nil {
				again = time.After(retry)
				retry = min(2*retry, time.Hour)
			} else {
				retry = time.Minute
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-again:
			}
		}
	}()
	// Bring back any module that should be running but isn't (after a reboot
	// or a hand-stop). Off in the dev stack, where a laptop shouldn't start
	// every module on each backend restart.
	if os.Getenv("RECONCILE_MODULES") != "off" {
		go srv.RecoverModules(ctx)
	}
	go srv.SyncGatewayRoutesOnStart(ctx)

	log.Printf("listening on %s", listener.Addr())
	if err := serve(ctx, listener, router, 25*time.Second); err != nil {
		log.Printf("server: %v", err)
	}
	stop()
	wait, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	if err := srv.WaitForTransfers(wait); err != nil {
		log.Printf("backup or restore still stopping: %v", err)
	}
}

// Limit incomplete headers and idle keep-alives without imposing a fixed
// deadline on request bodies, file downloads or long-running operations.
func serve(ctx context.Context, listener net.Listener, handler http.Handler, grace time.Duration) error {
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	log.Print("stopping HTTP server, waiting for active requests")
	drain, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		_ = server.Close()
		return err
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
