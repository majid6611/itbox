package db

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"it-platform/backend/internal/testdb"
)

func TestSnapshotPublication(t *testing.T) {
	dir, bin := t.TempDir(), t.TempDir()
	t.Setenv("PATH", bin)
	// pg_dump writes to the -f argument. Simulate a dump that fails mid-write.
	if err := os.WriteFile(filepath.Join(bin, "pg_dump"), []byte(`#!/bin/sh
printf '%s' "$6" > "$5"
test "$6" != broken
`), 0700); err != nil {
		t.Fatal(err)
	}
	// The test restore: refuses a dump that says so.
	real := verify
	defer func() { verify = real }()
	verify = func(_ context.Context, _, path string) error {
		if data, err := os.ReadFile(path); err != nil || string(data) == "damaged" {
			return errors.New("does not restore")
		}
		return nil
	}
	other := filepath.Join(dir, "manual.dump")
	if err := os.WriteFile(other, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < keepSnapshots+2; i++ {
		path, err := Snapshot(t.Context(), "complete", dir, "before-upgrade")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Snapshot(t.Context(), "broken", dir, "before-upgrade"); err == nil {
			t.Fatal("accepted a failed dump")
		}
		if _, err := Snapshot(t.Context(), "damaged", dir, "before-upgrade"); err == nil {
			t.Fatal("kept a dump that doesn't restore")
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "complete" {
			t.Fatalf("lost last successful snapshot: %q %v", data, err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != keepSnapshots+1 {
		t.Fatalf("expected five snapshots plus manual dump, got %d: %v", len(files), err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationSafety(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir()) // no pg_dump
	for i := 0; i < 2; i++ {
		if err := Migrate(ctx, pool, "", dir); err != nil {
			t.Fatalf("fresh install or repeat migration: %v", err)
		}
	}
	if _, err := pool.Exec(ctx, "DELETE FROM schema_migrations WHERE filename='0001_init.sql'"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, "", dir); err == nil || !strings.Contains(err.Error(), "safety snapshot") {
		t.Fatalf("expected snapshot failure before SQL execution, got %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE core_schema_version SET version='9999_future.sql'"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, "", dir); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Fatalf("expected downgrade refusal, got %v", err)
	}
	if _, err := pool.Exec(ctx, "ALTER TABLE core_schema_version RENAME COLUMN version TO unknown_version"); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, "", dir); err == nil || !strings.Contains(err.Error(), "read schema version") {
		t.Fatalf("expected invalid version metadata to block migration, got %v", err)
	}
}

func TestMigrationRecordFailureRollsBackDDL(t *testing.T) {
	ctx, pool := t.Context(), testdb.New(t)
	// Fail the bookkeeping INSERT after the first migration created its tables.
	if _, err := pool.Exec(ctx, `CREATE TABLE schema_migrations (
		filename text PRIMARY KEY CHECK (false), applied_at timestamptz DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, "", t.TempDir()); err == nil || !strings.Contains(err.Error(), "record migration") {
		t.Fatalf("expected migration record failure, got %v", err)
	}
	var clean bool
	if err := pool.QueryRow(ctx, `SELECT to_regclass('admin_users') IS NULL
		AND NOT EXISTS (SELECT FROM schema_migrations)`).Scan(&clean); err != nil || !clean {
		t.Fatalf("migration left partial state: %v", err)
	}
}
