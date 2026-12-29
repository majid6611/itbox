package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"it-platform/transcripts/internal/app"
	"it-platform/transcripts/internal/dbx"
	"it-platform/transcripts/internal/directory"
)

func main() {
	ctx := context.Background()
	pool, err := dbx.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("db connect: %v", err)
	}
	defer pool.Close()
	if err := dbx.Migrate(ctx, pool); err != nil {
		log.Fatalf("db migrate: %v", err)
	}
	dbx.EnableSystemLog(pool, "meeting-transcripts")

	a := &app.App{
		DB: pool, Spool: "/spool", Engine: "http://engine:8000", From: app.FromHost,
		Groups: func(ctx context.Context, user string) ([]string, error) { return directory.GroupsFor(ctx, pool, user) },
	}
	a.Recover(ctx)
	go a.Run(ctx)
	go serve(":9090", a.CaptureHandler()) // audio and names, from the call's servers
	dbx.SystemLog("info", "Started")
	serve(":8080", a.APIHandler()) // pages, behind the platform's proxy
}

func serve(addr string, h http.Handler) {
	s := &http.Server{Addr: addr, Handler: http.NewCrossOriginProtection().Handler(h), ReadHeaderTimeout: 10 * time.Second}
	log.Fatal(s.ListenAndServe())
}
