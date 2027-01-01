package desktop

import (
	"bytes"
	"errors"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// Exercise the real CoreGraphics ABI without requesting access to the screen.
func TestMacFramePixels(t *testing.T) {
	if !load() {
		t.Fatal("CoreGraphics unavailable")
	}
	var createImage func(uintptr) uintptr
	purego.RegisterLibFunc(&createImage, purego.RTLD_DEFAULT, "CGBitmapContextCreateImage")
	space := cg.CGColorSpaceCreateDeviceRGB()
	defer cg.CGColorSpaceRelease(space)
	pixels := bytes.Repeat([]byte{231, 24, 42, 255}, 64*48)
	defer runtime.KeepAlive(pixels)
	bitmap := cg.CGBitmapContextCreate(&pixels[0], 64, 48, 8, 64*4, space, 1)
	if bitmap == 0 {
		t.Fatal("bitmap unavailable")
	}
	defer cg.CGContextRelease(bitmap)
	source := createImage(bitmap)
	if source == 0 {
		t.Fatal("image unavailable")
	}
	defer cg.CGImageRelease(source)
	data, err := encodeFrame(source, 32, 24)
	if err != nil {
		t.Fatal(err)
	}
	image, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := image.At(16, 12).RGBA()
	if r < 50000 || g > 14000 || b > 16000 {
		t.Fatalf("unexpected pixel %d %d %d", r, g, b)
	}
	if !blankFrame(bytes.Repeat([]byte{0, 0, 0, 255}, 128)) || !blankFrame(make([]byte, 128)) || blankFrame([]byte{0, 0, 0, 255, 0, 1, 0, 255}) {
		t.Fatal("blank frame detection must ignore alpha and preserve dark pixels")
	}
}

func TestMacNativeScreenshotCallback(t *testing.T) {
	if !load() {
		t.Fatal("CoreGraphics unavailable")
	}
	if err := exec.Command("xcrun", "--find", "clang").Run(); err != nil {
		t.Skip("requires the macOS SDK")
	}
	lib := filepath.Join(t.TempDir(), "screenshot.dylib")
	if out, err := exec.Command("xcrun", "clang", "-dynamiclib", "-fblocks", "-framework", "Foundation", "-framework", "CoreGraphics", "testdata/screenshot.m", "-o", lib).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if _, err := purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_LOCAL); err != nil {
		t.Fatal(err)
	}
	manager := objc.ID(objc.GetClass("ZakuraScreenshotFixture"))
	if manager == 0 {
		t.Fatal("missing test class")
	}
	for range 3 {
		data, err := captureScreenKit(t.Context(), manager, rect{Origin: point{17, 42}, Size: point{64, 48}}, 32, 24)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		r, g, b, _ := frame.At(16, 12).RGBA()
		if r > 10000 || g < 50000 || b > 10000 {
			t.Fatalf("invalid pixel %d %d %d", r, g, b)
		}
	}
	black := rect{Size: point{64, 48}}
	if _, err := captureScreenKit(t.Context(), manager, black, 32, 24); !errors.Is(err, errBlankFrame) {
		t.Fatalf("black surface accepted: %v", err)
	}
	// Substitute the two native capture sources. No call can access the screen.
	original, originalManager := cg, screenshotManager
	t.Cleanup(func() { cg, screenshotManager = original, originalManager })
	screenshotManager = func() objc.ID { return manager }
	granted := true
	cg.CGPreflightScreenCaptureAccess = func() bool { return granted }
	cg.CGPreflightPostEventAccess = func() bool { return true }
	var createImage func(uintptr) uintptr
	purego.RegisterLibFunc(&createImage, purego.RTLD_DEFAULT, "CGBitmapContextCreateImage")
	space := cg.CGColorSpaceCreateDeviceRGB()
	defer cg.CGColorSpaceRelease(space)
	pixels := bytes.Repeat([]byte{12, 18, 241, 255}, 64*48)
	defer runtime.KeepAlive(pixels)
	bitmap := cg.CGBitmapContextCreate(&pixels[0], 64, 48, 8, 64*4, space, 1)
	if bitmap == 0 {
		t.Fatal("bitmap unavailable")
	}
	defer cg.CGContextRelease(bitmap)
	fallbacks := 0
	cg.CGDisplayCreateImage = func(uint32) uintptr {
		fallbacks++
		return createImage(bitmap)
	}
	for _, bounds := range []rect{black, {Origin: point{1, 1}, Size: point{64, 48}}} {
		data, err := capture(t.Context(), 1, bounds, 32, 24)
		if err != nil {
			t.Fatal(err)
		}
		frame, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, blue, _ := frame.At(16, 12).RGBA(); blue < 50000 {
			t.Fatal("expected fallback pixels")
		}
	}
	granted = false
	if _, err := capture(t.Context(), 1, black, 32, 24); !errors.Is(err, ErrDenied) || fallbacks != 2 {
		t.Fatalf("capture after revocation: %v, fallbacks=%d", err, fallbacks)
	}
}

func TestMacScreenKitFrame(t *testing.T) {
	if !load() || screenshotManager() == 0 {
		t.Skip("ScreenCaptureKit single-shot capture unavailable")
	}
	if os.Getenv("ZAKURA_TEST_SCREEN_CAPTURE") != "1" || !cg.CGPreflightScreenCaptureAccess() {
		t.Skip("requires existing screen recording permission")
	}
	bounds := cg.CGDisplayBounds(cg.CGMainDisplayID())
	w, h := geometry(bounds.Size)
	for range 3 {
		frame, err := captureScreenKit(t.Context(), screenshotManager(), bounds, w, h)
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(frame))
		if err != nil || cfg.Width != w || cfg.Height != h {
			t.Fatal("invalid frame geometry", err)
		}
	}
}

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
