package menubar

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestPermissionView(t *testing.T) {
	a := &application{Menu: &Menu{dir: t.TempDir()}}
	app := nsgotest.Start(t, a.permissionView, nsgotest.Size(496, 430))
	app.Find("role:button 仅用文件和终端")
	app.Screenshot("permissions")
}

func TestSettingsView(t *testing.T) {
	a := &application{Menu: &Menu{dir: t.TempDir()}}
	app := nsgotest.Start(t, a.settingsView, nsgotest.Size(496, 345))
	app.Find("role:button 卸载…")
	app.Screenshot("settings")
}

func TestGuideAndConsent(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("simulate permission decisions in the test host only")
	}
	dir := t.TempDir()
	m, err := newMenu(dir)
	if err != nil {
		t.Fatal(err)
	}
	screen, input := false, true
	a := &application{Menu: m, access: func() (bool, bool) { return screen, input }}
	app := nsgotest.StartApp(t, func(cx *core.Scope) { a.start(t.Context(), cx); a.permissions() }, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	win := app.Surface("title:" + appName)
	win.Press("role:button 重新启动…")
	app.Answer(0)
	if a.after != nil {
		t.Fatal("cancel scheduled a restart")
	}
	for _, p := range []core.Permission{core.PermissionScreenRecording, core.PermissionAccessibility} {
		app.PermissionAnswers[p] = core.PermissionDenied
		win.Press("role:button 去授权")
		if app.Guide != p {
			t.Fatalf("want guide for %s, got %s", p, app.Guide)
		}
		screen, input = true, p == core.PermissionAccessibility
		app.GrantPermission(p)
	}
	if m.DesktopEnabled() {
		t.Fatal("system permission implicitly enabled remote control")
	}
	win.Press("role:button 开启桌面控制")
	reloaded, err := newMenu(dir)
	if err != nil || !reloaded.DesktopEnabled() {
		t.Fatal("local opt-in was not persisted", err)
	}
}

func TestMenuAndSetup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	t.Setenv("ZAKURA_AGENT_SERVER", "https://runner.example:9443")
	if server, err := New("server", dir); err != nil || server != nil {
		t.Fatal("server launched a menu")
	}
	m, err := New("computer", dir)
	if err != nil || m == nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "show-setup"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan struct{}, 2)
	m.SetRequest(func() { requests <- struct{}{} })
	m.Receive("runner.settings", "", []byte(`{"autoUpdate":true,"device":"Mac","team":"Team","createdBy":"Alice"}`))
	a := &application{Menu: m}
	ctx := t.Context()
	app := nsgotest.StartApp(t, func(cx *core.Scope) { a.start(ctx, cx) }, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	setup := app.Surface("title:" + appName)
	setup.Find("text:屏幕录制")
	setup.Find("text:辅助功能")
	if nsgotest.Target() != "" {
		setup.Screenshot("setup")
	}
	setup.Press("role:button 仅用文件和终端")
	if m.DesktopEnabled() {
		t.Fatal("skip enabled desktop")
	}
	items := a.items()
	if !strings.Contains(items[0].Label, "已连接") || !strings.Contains(items[1].Label, "Alice") {
		t.Fatal("missing account")
	}
	for _, item := range items {
		if strings.Contains(item.Label, "卸载") {
			t.Fatal("uninstall at top level")
		}
	}
	click := func(label string) { t.Helper(); app.ClickTray("index:0", core.MouseButtonLeft); app.ChoosePopup(label) }
	click("自动更新")
	if m.AllowsAutomatic() {
		t.Fatal("local pause ignored")
	}
	reloaded, err := newMenu(dir)
	if err != nil || reloaded.LocalUpdates() {
		t.Fatal("pause not stored", err)
	}
	click("自动更新")
	if !m.AllowsAutomatic() {
		t.Fatal("automatic updates did not resume")
	}
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "1")
	m.manualUpdate()
	if m.AllowsAutomatic() || m.read().busy() {
		t.Fatal("self-update override ignored")
	}
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	m.Receive("runner.settings", "", []byte(`{"autoUpdate":false}`))
	if m.AllowsAutomatic() {
		t.Fatal("cloud policy ignored")
	}
	click("检查并安装更新…")
	select {
	case <-requests:
	case <-time.After(time.Second):
		t.Fatal("manual request not delivered")
	}
	m.manualUpdate()
	if !m.read().busy() {
		t.Fatal("no pending check")
	}
	m.SetRequest(nil)
	if m.read().connected || m.read().configured || m.read().busy() {
		t.Fatal("disconnect kept stale session")
	}
	click("设置…")
	app.Surface("title:Zakura Runner 设置").Find("role:button 卸载…")
	click("退出 Zakura Runner")
	if a.after != nil {
		t.Fatal("ordinary quit scheduled an installation change")
	}
}

func TestRemoveOnlyThisInstallation(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("ZAKURA_AGENT_INSTANCE", "computer-example")
	i := paths(home, "computer-example")
	other := paths(home, "server-example")
	workspace := filepath.Join(home, "Library/Application Support/zakura-agent-computer-example/computers/keep")
	write := func(name, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{i.bin, i.bin + ".bak", filepath.Join(i.bundle, "Contents/Resources/Runner.icns"), filepath.Join(i.bundle, "Contents/Info.plist"), filepath.Join(i.device, "identity.json"), workspace, other.plist, other.bin} {
		write(file, "test")
	}
	write(i.plist, "<string>"+i.bin+"</string><string>"+i.device+"</string>")
	if i.remove() == nil {
		t.Fatal("removed a foreign bundle")
	}
	write(filepath.Join(i.bundle, "Contents/Info.plist"), "<string>dev.zakura.runner</string>")
	if i.validate(other.device, i.bin) == nil || i.validate(i.device, other.bin) == nil {
		t.Fatal("accepted another installation")
	}
	if err := i.validate(i.device, i.bin); err != nil {
		t.Fatal(err)
	}
	if err := i.remove(); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{i.bundle, i.plist, filepath.Join(i.device, "identity.json")} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatal(file, err)
		}
	}
	for _, file := range []string{workspace, other.plist, other.bin} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(file, err)
		}
	}
}
