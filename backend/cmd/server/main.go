package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"it-platform/backend/internal/api"
	"it-platform/backend/internal/audit"
	"it-platform/backend/internal/auth"
	"it-platform/backend/internal/config"
	"it-platform/backend/internal/db"
	"it-platform/backend/internal/docker"
	"it-platform/backend/internal/employee"
	"it-platform/backend/internal/modules"
	"it-platform/backend/internal/proxy"
	"it-platform/backend/internal/registryclient"
	"it-platform/backend/internal/syslog"
	"it-platform/backend/internal/version"
)

func main() {
	ctx := context.Background()

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}

	pool, err := db.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer pool.Close()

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
	syslog.Default = syslog.NewService(pool)
	syslog.Info("platform", "Platform started (version %s)", version.Version)
	srv := &api.Server{
		Auth:                 authService,
		Employee:             employeeService,
		Docker:               dockerClient,
		Modules:              moduleManager,
		Registry:             registry,
		DB:                   pool,
		Audit:                audit.NewService(pool),
		SystemLog:            syslog.Default,
		DatabaseURL:          cfg.DatabaseURL,
		SnapshotDir:          cfg.SnapshotDir,
		GatewayContainerName: cfg.GatewayContainerName,
		MonitorURL:           cfg.MonitorURL,
	}
	// Bring nginx in line with the saved settings at every start (the main
	// site's address, and in HTTPS mode every certificate), then once a day:
	// that is what renews a certificate that is getting old.
	go func() {
		apply := func() {
			// Always the full pass: in either mode every address's nginx
			// config must be current (the Let's Encrypt challenge path, for one).
			if err := moduleManager.ApplyHTTPS(ctx); err != nil {
				syslog.Error("platform", "Couldn't apply the web server settings: %v", err)
			}
		}
		apply()
		for range time.Tick(24 * time.Hour) {
			apply()
		}
	}()
	// No install can still be running in a freshly started process.
	moduleManager.FailInterruptedInstalls(ctx)
	// Bring back any module that should be running but isn't (after a reboot
	// or a hand-stop). Off in the dev stack, where a laptop shouldn't start
	// every module on each backend restart.
	if os.Getenv("RECONCILE_MODULES") != "off" {
		go moduleManager.ReconcileRunning(ctx)
	}
	go srv.SyncGatewayRoutesOnStart()
	router := api.NewRouter(srv)

	log.Printf("listening on %s", cfg.ListenAddr)
	if err := http.ListenAndServe(cfg.ListenAddr, router); err != nil {
		log.Fatalf("server: %v", err)
	}
}
