package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"it-platform/email/internal/app"
	"it-platform/email/internal/dbx"
	"it-platform/email/internal/directory"
	"it-platform/email/internal/secret"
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
	dbx.EnableSystemLog(pool, "email")
	box, err := secret.Load("/keys/mail.key")
	if err != nil {
		log.Fatal(err)
	}
	a := &app.App{
		DB: pool, Box: box, Dir: "/messages",
		People: func(ctx context.Context) ([]string, error) { return directory.Users(ctx, pool) },
		API:    &http.Client{Timeout: 30 * time.Second},
	}
	go a.Run(ctx)
	dbx.SystemLog("info", "Started")
	// Long timeouts: sending attachments over a slow office line takes a while.
	s := &http.Server{Addr: ":8080", Handler: http.NewCrossOriginProtection().Handler(a.Handler()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute}
	log.Fatal(s.ListenAndServe())
}
