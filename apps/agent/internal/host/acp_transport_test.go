// SPDX-License-Identifier: AGPL-3.0-or-later
package host

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func TestACPBlockedWriteCancellation(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	var closed atomic.Int32
	s := &LiveStream{In: w, Out: r, Cancel: func() { closed.Add(1) }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.WriteContext(ctx, []byte("partial frame")) }()
	if _, err := io.ReadFull(r, make([]byte, 1)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel did not unblock stream")
	}
	_ = s.Close()
	if closed.Load() != 1 {
		t.Fatal("transport cancelled more than once")
	}
	if err := s.WriteContext(context.Background(), []byte("next")); err == nil {
		t.Fatal("reused a partial frame")
	}
}

func TestACPReadManaged(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "home", "cfg"), []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big"), make([]byte, (2<<20)+1), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fs := PinnedFS{Root: root, HostPath: dir}
	invalid := []string{"/home", "/big", "../outside"}
	if runtime.GOOS != "windows" {
		for link, target := range map[string]string{"link": "home/cfg", "parent": "home", "broken": "missing"} {
			if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
				t.Fatal(err)
			}
		}
		invalid = append(invalid, "/link", "/parent/cfg", "/broken")
	}
	for _, read := range []func(string) (map[string]any, error){fs.ReadManaged, func(name string) (map[string]any, error) { return ReadManaged(dir, name) }} {
		if got, err := read("/home/cfg"); err != nil || got["base64"] != "b2s=" || got["exists"] != true {
			t.Fatal(got, err)
		}
		if got, err := read("/missing/cfg"); err != nil || got["exists"] != false {
			t.Fatal(got, err)
		}
		for _, name := range invalid {
			if _, err := read(name); err == nil {
				t.Errorf("accepted %s", name)
			}
		}
	}
}
