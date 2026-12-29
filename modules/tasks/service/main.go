package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"time"

	"it-platform/tasks/internal/app"
	"it-platform/tasks/internal/dbx"
	"it-platform/tasks/internal/directory"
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
	dbx.EnableSystemLog(pool, "tasks")
	a := &app.App{DB: pool, People: func(ctx context.Context) ([]string, error) { return directory.Users(ctx, pool) }}
	dbx.SystemLog("info", "Started")
	s := &http.Server{Addr: ":8080", Handler: http.NewCrossOriginProtection().Handler(a.Handler()), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute}
	log.Fatal(s.ListenAndServe())
}
