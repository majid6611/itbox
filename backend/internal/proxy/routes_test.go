package proxy

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestReplacingRoutesRemovesOnlyRetiredEntries(t *testing.T) {
	ctx := t.Context()
	m := NewManager(noReload{}, t.TempDir(), "fixture")
	host := RouteTarget{Hostname: "wiki.example.test", Upstream: "wiki:80"}
	legacy := RouteTarget{Name: "legacy", Hostname: "legacy.wiki.example.test", Upstream: "wiki:80"}
	path := PathRouteTarget{Path: "/api/wiki", Upstream: "wiki:80"}
	for _, id := range []string{"wiki", "wiki-other"} {
		if err := m.SetRoutes(ctx, id, []RouteTarget{host, legacy}); err != nil {
			t.Fatal(err)
		}
		if err := m.SetPathRoutes(ctx, id, []PathRouteTarget{path}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(file string, want bool) {
		t.Helper()
		_, err := os.Stat(file)
		if (want && err != nil) || (!want && !os.IsNotExist(err)) {
			t.Fatalf("%s: wanted present=%t, stat returned %v", file, want, err)
		}
	}
	if err := m.SetRoutes(ctx, "wiki", []RouteTarget{host}); err != nil {
		t.Fatal(err)
	}
	check(m.confPath("wiki", ""), true)
	check(m.confPath("wiki", "legacy"), false)
	for range 2 {
		if err := m.SetRoutes(ctx, "wiki", nil); err != nil {
			t.Fatal(err)
		}
		if err := m.SetPathRoutes(ctx, "wiki", nil); err != nil {
			t.Fatal(err)
		}
	}
	check(m.confPath("wiki", ""), false)
	check(m.pathRouteConfPath("wiki"), false)
	check(m.confPath("wiki-other", ""), true)
	check(m.confPath("wiki-other", "legacy"), true)
	check(m.pathRouteConfPath("wiki-other"), true)
}

func TestDiskFullDuringRouteWrite(t *testing.T) {
	root := os.Getenv("TEST_SMALL_DISK")
	if root == "" {
		t.Skip("use scripts/test-resource-recovery.sh")
	}
	dir, err := os.MkdirTemp(root, "routes-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	m := NewManager(noReload{}, dir, "fixture")
	target := RouteTarget{Hostname: "wiki.example.test", Upstream: "wiki:80"}
	if err := m.SetRoutes(t.Context(), "wiki", []RouteTarget{target}); err != nil {
		t.Fatal(err)
	}
	path := m.confPath("wiki", "")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	target.Hostname = strings.Repeat("x", 2<<20)
	if err := m.SetRoutes(t.Context(), "wiki", []RouteTarget{target}); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("expected full disk: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("lost working route")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left: %v %v", entries, err)
	}
}

func TestPathRouteStripPrefix(t *testing.T) {
	m := NewManager(noReload{}, t.TempDir(), "fixture")
	write := func(strip bool) string {
		t.Helper()
		if err := m.SetPathRoutes(t.Context(), "office", []PathRouteTarget{{Path: "/office-editor", Upstream: "x:80", StripPrefix: strip}}); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(m.pathRouteConfPath("office"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	extra := []string{
		"rewrite ^/office-editor/(.*)$ /$1 break;",
		"proxy_set_header X-Forwarded-Host $http_host/office-editor;",
		"client_max_body_size 100m;",
	}
	stripped, plain := write(true), write(false)
	for _, want := range append([]string{"location /office-editor/ {"}, extra...) {
		if !strings.Contains(stripped, want) {
			t.Errorf("stripping route lacks %q:\n%s", want, stripped)
		}
	}
	for _, not := range extra {
		if strings.Contains(plain, not) {
			t.Errorf("plain route must not have %q", not)
		}
	}
}
