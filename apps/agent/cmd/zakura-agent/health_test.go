package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func healthState(t *testing.T) string {
	t.Helper()
	// Keep the Unix socket name within the system sockaddr limit on macOS.
	state, err := os.MkdirTemp("", "zh-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(state) })
	return state
}

func TestConnectionHealthExpiry(t *testing.T) {
	var health connectionHealth
	for _, offset := range []time.Duration{-46 * time.Second, time.Minute} {
		at := time.Now().Add(offset)
		health.last.Store(&at)
		if health.live() {
			t.Fatalf("accepted heartbeat with offset %v", offset)
		}
	}
}

func TestHealthHeartbeatDoesNotPersist(t *testing.T) {
	state := healthState(t)
	dir := filepath.Join(state, ".health")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(dir, "connection.json")
	if err := os.WriteFile(legacy, []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(legacy)
	if err != nil {
		t.Fatal(err)
	}
	check := func(want bool) {
		t.Helper()
		if err := checkConnection(t.Context(), state); (err == nil) != want {
			t.Fatalf("want connected=%v, got %v", want, err)
		}
	}
	check(false)
	beat, closeHealth, err := startHealth(state)
	if err != nil {
		t.Fatal(err)
	}
	check(false)
	for range 30 {
		beat(true)
		check(true)
	}
	if _, stop, err := startHealth(state); err == nil {
		stop()
		t.Fatal("another agent took the active socket")
	}
	check(true)
	if err := checkHealth(state, "", ""); err == nil || err.Error() != "workspace volume is not configured" {
		t.Fatalf("volume validation: %v", err)
	}
	beat(false)
	check(false)
	beat(true)
	check(true)
	closeHealth()
	check(false)
	after, err := os.Stat(legacy)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("legacy record modified: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 || entries[0].Name() != "connection.json" || entries[1].Name() != "lock" {
		t.Fatalf("unexpected persistent state %v: %v", entries, err)
	}
}

func TestHealthRecoverStaleSocketOnly(t *testing.T) {
	state := healthState(t)
	dir := filepath.Join(state, ".health")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, healthSocket)
	old, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: path})
	if err != nil {
		t.Fatal(err)
	}
	old.SetUnlinkOnClose(false)
	_ = old.Close()
	_, stop, err := startHealth(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkConnection(context.Background(), state); err == nil {
		t.Fatal("restart inherited a live heartbeat")
	}
	stop()
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, closeHealth, err := startHealth(state); err == nil {
		closeHealth()
		t.Fatal("expected socket path collision")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "keep" {
		t.Fatal("non-socket data changed")
	}
}
