// support-server is the vendor side of ITBox support: licensed installs send
// it health reports and support files, and the support team reads them in a
// small web page. It is infrastructure we run, separate from the platform.
package main

import (
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"it-platform/support/internal/api"
	"it-platform/support/internal/store"
)

const (
	backupDir  = "/data/backups"
	backupKeep = 14
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "backup" {
		backup()
		return
	}
	pw := os.Getenv("ADMIN_PASSWORD")
	if len(pw) < 12 {
		log.Fatal("ADMIN_PASSWORD is required (at least 12 characters)")
	}
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "/data/support.db"
	}
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8095"
	}
	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	go func() { // keep the database from growing forever
		for {
			if err := st.Prune(time.Now()); err != nil {
				log.Printf("prune: %v", err)
			}
			time.Sleep(6 * time.Hour)
		}
	}()

	go func() { // a safe copy of the database once a day, kept for two weeks
		for {
			if store.BackupDue(backupDir, 24*time.Hour, time.Now()) {
				if path, err := st.Backup(backupDir, backupKeep, time.Now()); err != nil {
					log.Printf("BACKUP FAILED: %v", err)
				} else {
					log.Printf("backup written: %s", path)
				}
			}
			time.Sleep(time.Hour)
		}
	}()

	srv := &http.Server{
		Addr: addr,
		Handler: api.New(st, pw, api.Options{NoRateLimit: os.Getenv("TEST_NO_RATE_LIMIT") == "1", AlertWebhook: os.Getenv("ALERT_WEBHOOK_URL"), RelayToken: os.Getenv("RELAY_TOKEN"), SSHJump: os.Getenv("SUPPORT_SSH_JUMP"),
			StripeKey: os.Getenv("STRIPE_SECRET_KEY"), StripeWebhookSecret: os.Getenv("STRIPE_WEBHOOK_SECRET"),
			PublicURL: os.Getenv("PUBLIC_URL"), Currency: os.Getenv("INVOICE_CURRENCY"), TaxPercent: taxPercent()}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	log.Printf("support-server listening on %s", addr)
	log.Fatal(srv.ListenAndServe())
}

// backup is `server backup [dir]`: one safe copy of the database, made while
// the service runs (docker exec <container> server backup). Prints its path.
func backup() {
	dbPath := os.Getenv("DB_PATH")
	if dbPath == "" {
		dbPath = "/data/support.db"
	}
	dir := backupDir
	if len(os.Args) > 2 {
		dir = os.Args[2]
	}
	st, err := store.Open(dbPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()
	path, err := st.Backup(dir, backupKeep, time.Now())
	if err != nil {
		log.Fatalf("backup failed: %v", err)
	}
	log.Printf("backup written: %s", path)
	os.Stdout.WriteString(path + "\n")
}

// taxPercent is the default tax on new invoices (INVOICE_TAX_PERCENT, 5 = GST).
func taxPercent() float64 {
	if v := os.Getenv("INVOICE_TAX_PERCENT"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f >= 0 && f <= 50 {
			return f
		}
		log.Printf("INVOICE_TAX_PERCENT %q is not a percentage between 0 and 50; using 5", v)
	}
	return 5
}
