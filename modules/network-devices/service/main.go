package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"it-platform/devices/internal/api"
	"it-platform/devices/internal/dbx"
	"it-platform/devices/internal/scan"
)

const scanEvery = 2 * time.Minute

func main() {
	scanFile := os.Getenv("SCAN_FILE")
	if scanFile == "" {
		scanFile = "/scan/scan.json"
	}

	// "scan" is the container on the host's network that looks at the LAN;
	// with no argument this is the web half: the page's API, the device list
	// in the database, and the alert.
	if len(os.Args) > 1 && os.Args[1] == "scan" {
		log.Printf("scanner writing to %s every %s", scanFile, scanEvery)
		scan.Run(scanFile, scanEvery)
		return
	}

	ctx := context.Background()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		log.Fatal("DATABASE_URL is required")
	}
	listenAddr := os.Getenv("LISTEN_ADDR")
	if listenAddr == "" {
		listenAddr = ":8080"
	}

	pool, err := dbx.Connect(ctx, databaseURL)
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer pool.Close()

	if err := dbx.Migrate(ctx, pool); err != nil {
		log.Fatalf("db migrate: %v", err)
	}
	dbx.EnableSystemLog(pool, "network-devices")
	dbx.SystemLog("info", "Started")

	s := &api.Server{DB: pool, ScanFile: scanFile}
	s.StartSync(ctx)

	log.Printf("network-devices module listening on %s", listenAddr)
	if err := http.ListenAndServe(listenAddr, http.NewCrossOriginProtection().Handler(api.NewRouter(s))); err != nil {
		log.Fatalf("server: %v", err)
	}
}
