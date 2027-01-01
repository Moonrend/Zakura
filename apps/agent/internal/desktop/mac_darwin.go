package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type point struct{ X, Y float64 }
type rect struct{ Origin, Size point }

// Agent releases are cross-compiled with CGO disabled. Load the system framework
// only for an explicitly enabled desktop, leaving headless agents independent.
var cg struct {
	CGPreflightScreenCaptureAccess, CGRequestScreenCaptureAccess     func() bool
	CGPreflightPostEventAccess, CGRequestPostEventAccess             func() bool
	CGMainDisplayID                                                  func() uint32
	CGDisplayBounds                                                  func(uint32) rect
	CGDisplayCreateImage                                             func(uint32) uintptr
	CGColorSpaceCreateDeviceRGB                                      func() uintptr
	CGBitmapContextCreate                                            func(*byte, uintptr, uintptr, uintptr, uintptr, uintptr, uint32) uintptr
	CGContextDrawImage                                               func(uintptr, rect, uintptr)
	CGImageRelease, CGColorSpaceRelease, CGContextRelease, CFRelease func(uintptr)
	CGEventCreateMouseEvent                                          func(uintptr, uint32, point, uint32) uintptr
	CGEventCreateKeyboardEvent                                       func(uintptr, uint16, bool) uintptr
	CGEventCreateScrollWheelEvent2                                   func(uintptr, uint32, uint32, int32, int32, int32) uintptr
	CGEventSetIntegerValueField                                      func(uintptr, uint32, int64)
	CGEventSetFlags                                                  func(uintptr, uint64)
	CGEventKeyboardSetUnicodeString                                  func(uintptr, uintptr, *uint16)
	CGEventPost                                                      func(uint32, uintptr)
	CGEventCreate                                                    func(uintptr) uintptr
	CGEventGetLocation                                               func(uintptr) point
}

var load = sync.OnceValue(func() bool {
	lib, err := purego.Dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return false
	}
	return bindFramework(lib, &cg)
})

func bindFramework(lib uintptr, functions any) bool {
	fields := reflect.ValueOf(functions).Elem()
	for i := 0; i < fields.NumField(); i++ {
		addr, err := purego.Dlsym(lib, fields.Type().Field(i).Name)
		if err != nil {
			return false
		}
		purego.RegisterFunc(fields.Field(i).Addr().Interface(), addr)
	}
	return true
}

func Access() (screen, input bool) {
	if !load() {
		return false, false
	}
	return cg.CGPreflightScreenCaptureAccess(), cg.CGPreflightPostEventAccess()
}

func permissions(request bool) string {
	if !load() {
		return "unsupported"
	}
	if !cg.CGPreflightScreenCaptureAccess() && !(request && cg.CGRequestScreenCaptureAccess()) {
		return "screen"
	}
	if !cg.CGPreflightPostEventAccess() && !(request && cg.CGRequestPostEventAccess()) {
		return "accessibility"
	}
	return "ready"
}

func geometry(size point) (int, int) {
	scale := min(1.0, 1280/size.X, 1280/size.Y)
	return int(size.X * scale), int(size.Y * scale)
}

// CGDisplayCreateImage can return an opaque black surface on modern macOS.
// macOS 15.2+ offers a single-shot capture in global display coordinates.
var screenshotManager = sync.OnceValue(func() objc.ID {
	if _, err := purego.Dlopen("/System/Library/Frameworks/ScreenCaptureKit.framework/ScreenCaptureKit", purego.RTLD_LAZY|purego.RTLD_LOCAL); err != nil {
		return 0
	}
	manager := objc.ID(objc.GetClass("SCScreenshotManager"))
	if manager == 0 || !objc.Send[bool](manager, objc.RegisterName("respondsToSelector:"), objc.RegisterName("captureImageInRect:completionHandler:")) {
		return 0
	}
	return manager
})

var errBlankFrame = errors.New("Mac 主屏幕返回全黑画面，请唤醒并解锁电脑，确认已为 Agent 开启屏幕录制权限")

func captureScreenKit(ctx context.Context, manager objc.ID, bounds rect, w, h int) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	// The image is borrowed for the duration of the completion handler. Finish
	// drawing before returning. Late callbacks never block on a canceled RPC.
	completion := objc.NewBlock(func(_ objc.Block, source, failure uintptr) {
		if source == 0 || failure != 0 {
			done <- result{err: errors.New("ScreenCaptureKit capture failed")}
			return
		}
		data, err := encodeFrame(source, w, h)
		done <- result{data, err}
	})
	defer completion.Release()
	func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		pool := objc.ID(objc.GetClass("NSAutoreleasePool")).Send(objc.RegisterName("new"))
		defer pool.Send(objc.RegisterName("drain"))
		manager.Send(objc.RegisterName("captureImageInRect:completionHandler:"), bounds, completion)
	}()
	select {
	case r := <-done:
		return r.data, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(3 * time.Second):
		return nil, errors.New("ScreenCaptureKit capture timed out")
	}
}

func capture(ctx context.Context, id uint32, bounds rect, w, h int) ([]byte, error) {
	if manager := screenshotManager(); manager != 0 {
		if frame, err := captureScreenKit(ctx, manager, bounds, w, h); err == nil {
			return frame, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if permissions(false) != "ready" {
			return nil, ErrDenied
		}
	}
	source := cg.CGDisplayCreateImage(id)
	if source == 0 {
		return nil, errors.New("无法捕获当前屏幕，请确认 Mac 已解锁且允许屏幕录制")
	}
	defer cg.CGImageRelease(source)
	return encodeFrame(source, w, h)
}

func encodeFrame(source uintptr, w, h int) ([]byte, error) {
	space := cg.CGColorSpaceCreateDeviceRGB()
	if space == 0 {
		return nil, errors.New("display color space unavailable")
	}
	defer cg.CGColorSpaceRelease(space)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	// kCGImageAlphaPremultipliedLast, RGBA byte order.
	bitmap := cg.CGBitmapContextCreate(&img.Pix[0], uintptr(w), uintptr(h), 8, uintptr(img.Stride), space, 1)
	if bitmap == 0 {
		return nil, errors.New("display bitmap unavailable")
	}
	cg.CGContextDrawImage(bitmap, rect{Size: point{float64(w), float64(h)}}, source)
	cg.CGContextRelease(bitmap)
	runtime.KeepAlive(img)
	// Ignore alpha. An opaque but empty surface also encodes as a valid JPEG.
	if blankFrame(img.Pix) {
		return nil, errBlankFrame
	}
	var buf bytes.Buffer
	err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 76})
	return buf.Bytes(), err
}

func blankFrame(rgba []byte) bool {
	for i := 0; i+3 < len(rgba); i += 4 {
		if rgba[i]|rgba[i+1]|rgba[i+2] != 0 {
			return false
		}
	}
	return true
}

var keys = map[string]uint16{
	"a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14, "r": 15, "y": 16, "t": 17,
	"1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "9": 25, "7": 26, "8": 28, "0": 29, "o": 31, "u": 32, "i": 34, "p": 35, "return": 36, "enter": 36, "l": 37, "j": 38, "k": 40, "n": 45, "m": 46,
	"tab": 48, "space": 49, "backspace": 51, "escape": 53, "home": 115, "pageup": 116, "delete": 117, "end": 119, "pagedown": 121, "left": 123, "right": 124, "down": 125, "up": 126,
	"f1": 122, "f2": 120, "f3": 99, "f4": 118, "f5": 96, "f6": 97, "f7": 98, "f8": 100, "f9": 101, "f10": 109, "f11": 103, "f12": 111,
}

func keyCode(key string) (uint16, uint64, bool) {
	parts := strings.Split(strings.ToLower(key), "+")
	var flags uint64
	for _, mod := range parts[:len(parts)-1] {
		switch mod {
		case "shift":
			flags |= 1 << 17
		case "ctrl", "control":
			flags |= 1 << 18
		case "alt", "option":
			flags |= 1 << 19
		case "cmd", "command", "meta", "super":
			flags |= 1 << 20
		default:
			return 0, 0, false
		}
	}
	code, ok := keys[parts[len(parts)-1]]
	return code, flags, ok
}

func post(event uintptr) {
	cg.CGEventPost(0, event)
	cg.CFRelease(event)
}

func press(code uint16, flags uint64, text []uint16) error {
	for _, down := range []bool{true, false} {
		e := cg.CGEventCreateKeyboardEvent(0, code, down)
		if e == 0 {
			return ErrDenied
		}
		cg.CGEventSetFlags(e, flags)
		if len(text) > 0 {
			cg.CGEventKeyboardSetUnicodeString(e, uintptr(len(text)), &text[0])
		}
		post(e)
	}
	return nil
}

func perform(ctx context.Context, p request) (any, error) {
	id := cg.CGMainDisplayID()
	b := cg.CGDisplayBounds(id)
	w, h := geometry(b.Size)
	if w < 1 || h < 1 {
		return nil, errors.New("没有可用的主显示器")
	}
	switch p.Action {
	case "desktop_info":
		return map[string]any{"geometry": fmt.Sprintf("%d %d", w, h), "display": "macOS", "focusedWindow": nil, "uptime": nil}, nil
	case "frame":
		return capture(ctx, id, b, w, h)
	case "computer_key":
		code, flags, ok := keyCode(p.Key)
		if !ok {
			return nil, errors.New("unsupported Mac key")
		}
		return map[string]any{"ok": true, "key": p.Key}, press(code, flags, nil)
	case "computer_type":
		for i, r := range p.Text {
			if i > 0 && p.Delay > 0 {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(time.Duration(p.Delay) * time.Millisecond):
				}
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if err := press(0, 0, utf16.Encode([]rune{r})); err != nil {
				return nil, err
			}
		}
		return map[string]any{"ok": true, "typed": len(p.Text)}, nil
	case "scroll":
		e := cg.CGEventCreateScrollWheelEvent2(0, 1, 1, int32(p.Scroll), 0, 0)
		if e == 0 {
			return nil, ErrDenied
		}
		post(e)
		return true, nil
	case "computer_click":
		if p.X == nil || p.Y == nil || *p.X < 0 || *p.Y < 0 || *p.X >= w || *p.Y >= h {
			return nil, errors.New("coordinates outside main display")
		}
		pos := point{b.Origin.X + float64(*p.X)*b.Size.X/float64(w), b.Origin.Y + float64(*p.Y)*b.Size.Y/float64(h)}
		button, ok := map[string]uint32{"left": 0, "right": 1, "middle": 2}[p.Button]
		if !ok {
			return nil, errors.New("invalid mouse button")
		}
		if !p.MoveFirst {
			e := cg.CGEventCreate(0)
			if e == 0 {
				return nil, ErrDenied
			}
			pos = cg.CGEventGetLocation(e)
			cg.CFRelease(e)
		}
		down := []uint32{1, 3, 25}[button]
		for i := 1; i <= p.Count; i++ {
			for _, kind := range []uint32{down, down + 1} {
				e := cg.CGEventCreateMouseEvent(0, kind, pos, button)
				if e == 0 {
					return nil, ErrDenied
				}
				cg.CGEventSetIntegerValueField(e, 1, int64(i))
				post(e)
			}
		}
		return map[string]any{"ok": true, "x": *p.X, "y": *p.Y}, nil
	}
	return nil, errors.New("unsupported action")
}
