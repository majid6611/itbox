package db

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// testDB is the start of the name of the throwaway database a dump is loaded into.
const testDB = "itp_snapshot_test"

// One test at a time, so that whatever carries the name can only be left over
// from a run that was cut off.
var verifying sync.Mutex

// verify is replaced in tests that stand in a fake pg_dump.
var verify = verifyDump

const countTables = `SELECT count(*) FROM information_schema.tables
	WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')`

// verifyDump loads a dump into a database of its own and throws that away. A
// backup nobody has loaded is only a hope; the real database is not touched.
func verifyDump(ctx context.Context, databaseURL, path string) (err error) {
	verifying.Lock()
	defer verifying.Unlock()

	admin, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		return err
	}
	// Also runs when ctx has ended, to leave nothing behind.
	clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
	defer cancel()
	defer admin.Close(clean)
	drop := func(c context.Context) error {
		_, err := admin.Exec(c, "DROP DATABASE IF EXISTS "+testDB+" WITH (FORCE)")
		return err
	}
	if err := drop(ctx); err != nil {
		return err
	}
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+testDB+" TEMPLATE template0"); err != nil {
		return fmt.Errorf("create the test database: %w", err)
	}
	defer func() {
		if dropErr := drop(clean); dropErr != nil && err == nil {
			err = fmt.Errorf("remove the test database: %w", dropErr)
		}
	}()

	u, err := url.Parse(databaseURL)
	if err != nil {
		return errors.New("the database address isn't a URL")
	}
	u.Path = "/" + testDB
	cmd := exec.CommandContext(ctx, "pg_restore", "--no-owner", "--exit-on-error", "-d", u.String(), path)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("pg_restore: %w: %s", err, strings.TrimSpace(string(out)))
	}

	var live, restored int
	if err := admin.QueryRow(ctx, countTables).Scan(&live); err != nil {
		return err
	}
	test, err := pgx.Connect(ctx, u.String())
	if err != nil {
		return err
	}
	defer test.Close(clean)
	if err := test.QueryRow(ctx, countTables).Scan(&restored); err != nil {
		return err
	}
	if live > 0 && restored == 0 {
		return errors.New("the copy holds no tables")
	}
	return nil
}

// VerifyArchive reads a .tar.gz from start to end, which finds a copy that was
// cut off or damaged.
func VerifyArchive(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zipped, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	entries := tar.NewReader(zipped)
	for {
		if _, err := entries.Next(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, entries); err != nil {
			return err
		}
	}
	// The checksum is only compared at the very end of the stream.
	_, err = io.Copy(io.Discard, zipped)
	return err
}
