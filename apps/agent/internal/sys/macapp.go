package sys

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
)

// The ic09 payload is apps/web/public/icons/icon-512.png.
//
//go:embed runner.icns
var appIcon []byte

const macInfo = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>dev.zakura.runner</string>
  <key>CFBundleName</key><string>Zakura Runner</string>
  <key>CFBundleExecutable</key><string>Zakura Runner</string>
  <key>CFBundleIconFile</key><string>Runner.icns</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSUIElement</key><true/>
  <key>NSLocalNetworkUsageDescription</key><string>连接你指定的局域网控制面。</string>
  <key>NSScreenCaptureUsageDescription</key><string>在你开启桌面控制后，向获准的空间共享主屏幕。</string>
</dict></plist>`

const macExecutable = "Contents/MacOS/Zakura Runner"
const macSigningFile = ".runner-signing.json"

// The installed LaunchAgent has KeepAlive.SuccessfulExit=false. EX_TEMPFAIL
// requests a new process with fresh TCC and AppKit state. A normal Quit exits 0.
func RestartMacApp() error {
	os.Exit(75)
	return nil
}

// MacMenuEnabled checks the LaunchAgent configuration, including on restart.
// A server must stay headless even if it inherited the menu flag.
func MacMenuEnabled() bool {
	kind := strings.TrimSpace(os.Getenv("ZAKURA_AGENT_KIND"))
	return runtime.GOOS == "darwin" && (kind == "" || kind == "computer") && os.Getenv("ZAKURA_AGENT_MENU") == "1"
}

func menuBundle(bin string) string {
	if MacMenuEnabled() && strings.HasSuffix(bin, "/Zakura Runner.app/"+macExecutable) {
		return strings.TrimSuffix(bin, "/"+macExecutable)
	}
	return ""
}

func codesign(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("Zakura Runner 签名检查失败: %w %s", err, out)
	}
	return nil
}

// The original artifact's digest is sealed as a resource. The signed Mach-O
// has a different digest, which is checked independently after restart.
func installedRelease(bin, running string) string {
	bundle := menuBundle(bin)
	if bundle == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if codesign(ctx, "--verify", "--strict", bundle) != nil {
		return ""
	}
	if disk, err := fileSHA256(bin); err != nil || !equalFoldHex(disk, running) {
		return ""
	}
	digest, _ := os.ReadFile(filepath.Join(bundle, "Contents/Resources/Release"))
	return string(digest)
}

func InstallMacApp(path string) error {
	bin, err := executablePath()
	if err != nil {
		return err
	}
	digest, err := fileSHA256(bin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	_, err = installBundle(ctx, path, bin, digest)
	return err
}

// Stage and verify the entire bundle on its destination filesystem before
// publishing it. Never sign a running binary or write through a symlink.
func installBundle(ctx context.Context, path, src, digest string) (string, error) {
	parent := filepath.Dir(path)
	if !validAppPath(path) {
		return "", errors.New("unexpected Runner app path")
	}
	root, err := statefs.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer root.Close()
	_, err = root.Lstat(filepath.Base(path))
	firstInstall := os.IsNotExist(err)
	if !firstInstall {
		if err = checkBundle(path); err != nil {
			return "", err
		}
	}
	stage, err := os.MkdirTemp(parent, ".install-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stage)
	bundle := filepath.Join(stage, filepath.Base(path))
	for _, dir := range []string{"Contents/MacOS", "Contents/Resources"} {
		if err = os.MkdirAll(filepath.Join(bundle, dir), 0755); err != nil {
			return "", err
		}
	}
	for name, data := range map[string][]byte{"Contents/Info.plist": []byte(macInfo), "Contents/Resources/Runner.icns": appIcon, "Contents/Resources/Release": []byte(digest)} {
		if err = os.WriteFile(filepath.Join(bundle, name), data, 0644); err != nil {
			return "", err
		}
	}
	bin := filepath.Join(bundle, macExecutable)
	if err = copyBinary(src, bin); err != nil {
		return "", err
	}
	if actual, err := fileSHA256(bin); err != nil || !equalFoldHex(actual, digest) {
		return "", errors.New("安装包摘要不一致")
	}
	if err = signMacBundle(ctx, root, bundle, path, firstInstall); err != nil {
		return "", err
	}
	signed, err := fileSHA256(bin)
	if err != nil {
		return "", err
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if firstInstall {
		return signed, os.Rename(bundle, path)
	}
	if err = checkBundle(path); err != nil {
		return "", err
	}
	if err = removeBundle(path + ".bak"); err != nil {
		return "", err
	}
	if err = swapBundle(bundle, path); err != nil {
		return "", err
	}
	if err = os.Rename(bundle, path+".bak"); err != nil {
		_ = swapBundle(bundle, path)
		return "", err
	}
	return signed, nil
}

func validAppPath(path string) bool {
	parent := filepath.Base(filepath.Dir(path))
	instance, ok := strings.CutPrefix(parent, ServiceName+"-")
	return ok && instanceName.MatchString(instance) && filepath.Base(path) == "Zakura Runner.app"
}

func checkBundle(path string) error {
	root, err := statefs.OpenRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	plist, err := root.ReadFile("Contents/Info.plist")
	if err != nil || !strings.Contains(string(plist), "<string>dev.zakura.runner</string>") {
		return errors.New("无法确认 Zakura Runner 应用归属")
	}
	return nil
}

func RemoveMacApp(path string) error {
	home, err := os.UserHomeDir()
	if err != nil || !validAppPath(path) || filepath.Dir(filepath.Dir(path)) != filepath.Join(home, "Applications", "Zakura") {
		return errors.New("安装路径不匹配")
	}
	if err = checkBundle(path); err != nil {
		return err
	}
	if err = removeBundle(path + ".bak"); err != nil {
		return err
	}
	if err = removeBundle(path); err != nil {
		return err
	}
	root, err := statefs.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(macSigningFile); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func removeBundle(path string) error {
	if err := checkBundle(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	root, err := statefs.OpenRoot(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{macExecutable, macExecutable + ".bak", "Contents/Resources/Runner.icns", "Contents/Resources/Release", "Contents/_CodeSignature/CodeResources", "Contents/Info.plist", "Contents/_CodeSignature", "Contents/MacOS", "Contents/Resources", "Contents"} {
		if err = root.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Remove(path)
}
