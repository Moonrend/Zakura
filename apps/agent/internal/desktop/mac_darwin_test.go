package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMacConsentAndRevocation(t *testing.T) {
	if !load() {
		t.Fatal("CoreGraphics unavailable")
	}
	original := cg
	t.Cleanup(func() { cg = original })
	var screen, events bool
	var prompts int
	cg.CGPreflightScreenCaptureAccess = func() bool { return screen }
	cg.CGPreflightPostEventAccess = func() bool { return events }
	cg.CGRequestScreenCaptureAccess = func() bool { prompts++; return screen }
	cg.CGRequestPostEventAccess = func() bool { prompts++; return events }
	dir := t.TempDir()
	t.Setenv("ZAKURA_AGENT_DEVICE_DIR", dir)
	t.Setenv("ZAKURA_AGENT_DESKTOP", "0")
	if c := Initialize(); c != nil || c.Ready() || prompts != 0 {
		t.Fatal("skipped desktop prompted")
	}
	t.Setenv("ZAKURA_AGENT_DESKTOP", "1")
	for i, want := range []string{"screen\n", "accessibility\n"} {
		if err := os.WriteFile(filepath.Join(dir, "desktop-request"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		c := Initialize()
		status, err := os.ReadFile(filepath.Join(dir, "desktop-status"))
		if err != nil || string(status) != want || c.Ready() || prompts != i+1 {
			t.Fatalf("permission step %d: %q, %d prompts: %v", i, status, prompts, err)
		}
		if Initialize().Ready() || prompts != i+1 {
			t.Fatal("restart repeated a consumed permission request")
		}
		screen = true
	}
	c := Initialize()
	events = true
	if !c.Ready() {
		t.Fatal("late grant ignored")
	}
	for _, permission := range []*bool{&events, &screen} {
		*permission = false
		if _, err := c.Run(t.Context(), nil); !errors.Is(err, ErrDenied) || prompts != 2 {
			t.Fatal("revocation did not stop desktop without prompting", err)
		}
		*permission = true
	}
}

func TestMacFrameworkAndInputMapping(t *testing.T) {
	// Resolve symbols without requesting TCC access, capturing or posting events.
	if !load() {
		t.Fatal("unable to resolve CoreGraphics")
	}
	if w, h := geometry(point{2560, 1440}); w != 1280 || h != 720 {
		t.Fatal(w, h)
	}
	if code, flags, ok := keyCode("cmd+Shift+a"); !ok || code != 0 || flags != 1<<20|1<<17 {
		t.Fatal(code, flags, ok)
	}
	if _, _, ok := keyCode("cmd+unknown"); ok {
		t.Fatal("unknown key")
	}
}

func TestMacClickUsesScreenshotCoordinates(t *testing.T) {
	if !load() {
		t.Fatal("CoreGraphics unavailable")
	}
	original := cg
	t.Cleanup(func() { cg = original })
	cg.CGPreflightScreenCaptureAccess = func() bool { return true }
	cg.CGPreflightPostEventAccess = func() bool { return true }
	cg.CGMainDisplayID = func() uint32 { return 1 }
	cg.CGDisplayBounds = func(uint32) rect { return rect{Size: point{2560, 1600}} }
	var events, released []uintptr
	var counts []int64
	cg.CGEventCreateMouseEvent = func(_ uintptr, kind uint32, pos point, button uint32) uintptr {
		if pos != (point{400, 200}) || button != 1 {
			t.Fatalf("unexpected click: %v button %d", pos, button)
		}
		return uintptr(kind)
	}
	cg.CGEventSetIntegerValueField = func(_ uintptr, field uint32, count int64) {
		if field != 1 {
			t.Fatal("expected click state")
		}
		counts = append(counts, count)
	}
	cg.CGEventPost = func(_ uint32, event uintptr) { events = append(events, event) }
	cg.CFRelease = func(event uintptr) { released = append(released, event) }
	c := &Controller{}
	if _, err := c.Run(t.Context(), []byte(`{"action":"computer_click","x":1280,"y":0}`)); err == nil {
		t.Fatal("accepted a click outside the screenshot")
	}
	if _, err := c.Run(t.Context(), []byte(`{"action":"computer_click","x":200,"y":100,"button":"right","count":2}`)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(events, []uintptr{3, 4, 3, 4}) || !slices.Equal(released, events) || !slices.Equal(counts, []int64{1, 1, 2, 2}) {
		t.Fatalf("unexpected double click: %v, released %v, counts %v", events, released, counts)
	}
}
