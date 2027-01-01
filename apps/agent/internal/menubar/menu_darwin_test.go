package menubar

import (
	"bytes"
	"context"
	"image/png"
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

func testApp(t *testing.T, a *application) *nsgotest.App {
	t.Helper()
	t.Setenv("ZAKURA_AGENT_KIND", "computer")
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	if nsgotest.Target() != "" {
		t.Skip("simulate LaunchAgent starts and permission changes headless")
	}
	return nsgotest.StartApp(t, func(cx *core.Scope) { a.start(t.Context(), cx) }, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, OSVersion: core.OSVersion{Major: 27, Minor: 3}}))
}

func TestPickerReturnAndRestart(t *testing.T) {
	dir := t.TempDir()
	if err := markWindow(dir, "show-setup"); err != nil {
		t.Fatal(err)
	}
	load := func(t *testing.T) *Menu {
		t.Helper()
		m, err := newMenu(dir)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	t.Run("ask first then show the picker guide until return", func(t *testing.T) {
		input := false
		a := &application{Menu: load(t), access: func() (bool, bool) { return true, input }}
		app := testApp(t, a)
		win := app.Surface("title:" + appName)
		win.Find("text:系统与 App 保护覆盖")
		p := core.PermissionAccessibility
		if app.Permissions[p] != core.PermissionNotAsked || app.Guide != "" {
			t.Fatal("requested on launch")
		}
		app.PermissionAnswers[p] = core.PermissionDenied
		win.Press("role:button 去授权")
		if app.Permissions[p] != core.PermissionDenied || app.Guide != p || len(app.PermissionSettings) != 0 {
			t.Fatal("expected system request followed by one guide", app.Permissions, app.Guide, app.PermissionSettings)
		}
		app.CloseGuide()
		win.Press("role:button 去授权")
		if app.Guide != p {
			t.Fatal("guide did not reopen")
		}
		win.BlurWindow()
		input = true
		win.FocusWindow()
		if app.Guide != "" {
			t.Fatal("guide remained after returning to Runner")
		}
		win.Find("role:button 开启桌面控制")
		input = false
		win.Press("role:button 开启桌面控制")
		win.Find("role:button 去授权")
		input = true
		app.Advance(time.Second)
		win.Find("role:button 开启桌面控制")
		if a.DesktopEnabled() || !a.pendingSetup() {
			t.Fatal("consumed setup before confirmation")
		}
		app.Launch(nsgotest.Launch{})
		if len(app.Surfaces()) != 1 {
			t.Fatal("reopen duplicated windows")
		}
		app.RequestQuit(false)
	})
	t.Run("stale preflight needs a new process", func(t *testing.T) {
		a := &application{Menu: load(t), access: func() (bool, bool) { return false, true }, probe: func(context.Context) (bool, bool, error) { return true, true, nil }}
		app := testApp(t, a)
		win := app.Surface("title:" + appName)
		win.Press("role:button 重新检测")
		win.WaitFor("text:重启后生效", time.Second)
		if win.Exists("role:button 开启桌面控制") {
			t.Fatal("probe was treated as runtime access")
		}
		win.Press("role:button 退出并重新打开…")
		app.Answer(1)
		if a.after == nil || !a.pendingSetup() {
			t.Fatal("restart did not retain setup")
		}
	})
	t.Run("resume and finish", func(t *testing.T) {
		a := &application{Menu: load(t), access: func() (bool, bool) { return true, true }}
		app := testApp(t, a)
		app.Surface("title:" + appName).Press("role:button 开启桌面控制")
		if !a.DesktopEnabled() || a.pendingSetup() {
			t.Fatal("completion did not clear setup")
		}
	})
	t.Run("login and explicit reopen", func(t *testing.T) {
		a := &application{Menu: load(t), access: func() (bool, bool) { return true, true }}
		app := testApp(t, a)
		if len(app.Surfaces()) != 0 {
			t.Fatal("ordinary login should be silent")
		}
		app.Launch(nsgotest.Launch{})
		app.Surface("title:Zakura Runner 设置").Find("role:button 桌面权限…")
	})
	t.Run("Finder after Quit", func(t *testing.T) {
		if err := markWindow(dir, "show-settings"); err != nil {
			t.Fatal(err)
		}
		a := &application{Menu: load(t), access: func() (bool, bool) { return true, true }}
		app := testApp(t, a)
		app.Surface("title:Zakura Runner 设置").Find("role:button 桌面权限…")
		if _, err := os.Stat(filepath.Join(dir, "show-settings")); !os.IsNotExist(err) {
			t.Fatal("Finder request must be consumed once")
		}
	})
}

func TestSkipAndResumeSetup(t *testing.T) {
	dir := t.TempDir()
	start := func(t *testing.T) (*application, *nsgotest.App) {
		t.Helper()
		m, err := newMenu(dir)
		if err != nil {
			t.Fatal(err)
		}
		a := &application{Menu: m, access: func() (bool, bool) { return false, true }}
		return a, testApp(t, a)
	}
	t.Run("upgrade without a prior decision", func(t *testing.T) {
		a, app := start(t)
		app.Surface("title:" + appName).Press("role:button 仅用文件和终端")
		if a.pendingSetup() || a.checkNow != nil || a.DesktopEnabled() {
			t.Fatal("skip did not finish setup")
		}
	})
	t.Run("silent login then return to settings", func(t *testing.T) {
		a, app := start(t)
		if len(app.Surfaces()) != 0 {
			t.Fatal("skip lost on login")
		}
		app.Launch(nsgotest.Launch{})
		app.Surface("title:Zakura Runner 设置").Press("role:button 桌面权限…")
		win := app.Surface("title:" + appName)
		app.Surface("title:Zakura Runner 设置").Close()
		if len(app.Surfaces()) != 1 || a.setup.Closed() {
			t.Fatal("closing settings also closed permissions")
		}
		win.Press("role:button 重新启动…")
		app.Answer(0)
		if a.pendingSetup() || a.after != nil {
			t.Fatal("cancel changed startup")
		}
		app.PermissionAnswers[core.PermissionScreenRecording] = core.PermissionDenied
		win.Press("role:button 去授权")
		if !a.pendingSetup() || app.Guide != core.PermissionScreenRecording || app.Permissions[core.PermissionScreenRecording] != core.PermissionDenied {
			t.Fatal("missing setup marker or screen recording guide")
		}
		app.RequestQuit(false)
	})
	t.Run("system quit during authorization", func(t *testing.T) {
		a, app := start(t)
		app.Surface("title:" + appName).Find("role:button 重新检测")
		if a.DesktopEnabled() || len(app.Trays()) != 1 {
			t.Fatal("invalid resumed session")
		}
	})
}

func TestPermissionPromptGrantSkipsGuide(t *testing.T) {
	for _, p := range []core.Permission{core.PermissionScreenRecording, core.PermissionAccessibility} {
		t.Run(string(p), func(t *testing.T) {
			var app *nsgotest.App
			a := &application{Menu: &Menu{dir: t.TempDir()}, access: func() (bool, bool) {
				allowed := app != nil && app.Permissions[p] == core.PermissionGranted
				return p != core.PermissionScreenRecording || allowed, p != core.PermissionAccessibility || allowed
			}}
			app = testApp(t, a)
			win := app.Surface("title:" + appName)
			app.PermissionAnswers[p] = core.PermissionGranted
			app.Clipboard = "keep"
			win.Press("role:button 去授权")
			win.Find("role:button 开启桌面控制")
			if app.Permissions[p] != core.PermissionGranted || app.Guide != "" || len(app.PermissionSettings) > 0 || app.Clipboard != "keep" || a.DesktopEnabled() {
				t.Fatal("unexpected side effect after system grant", app.Permissions, app.Guide)
			}
		})
	}
}

func TestSetupWindowHandoff(t *testing.T) {
	if !macLaunchArgs([]string{"-psn_0_123", "-ApplePersistenceIgnoreState", "YES"}) || macLaunchArgs([]string{"-kind", "server"}) {
		t.Fatal("unexpected launch argument handling")
	}
	dir := t.TempDir()
	m, err := newMenu(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.save(preferences{}); err != nil {
		t.Fatal(err)
	}
	a := &application{Menu: m, access: func() (bool, bool) { return true, false }}
	app := testApp(t, a)
	// Simulate a system relaunch forwarded to an already running job.
	app.Advance(5 * time.Second)
	if err := markWindow(dir, "show-setup"); err != nil {
		t.Fatal(err)
	}
	if err := markWindow(dir, "show-settings"); err != nil {
		t.Fatal(err)
	}
	app.Advance(2 * time.Second)
	win := app.Surface("title:" + appName)
	if a.reopenRequested() || !a.pendingSetup() {
		t.Fatal("relaunch markers lost")
	}
	app.PermissionAnswers[core.PermissionAccessibility] = core.PermissionDenied
	win.Press("role:button 去授权")
	win.BlurWindow()
	app.CloseGuide()
	if cmds := win.Window(); len(cmds) == 0 || cmds[len(cmds)-1].Action != nsgotest.WindowOrderFront || len(app.Surfaces()) != 1 {
		t.Fatalf("lost setup after closing System Settings: %+v", cmds)
	}
	app.Post(a.setup.Close)
	app.Settle()
	if a.setup.Closed() || app.Surface("title:"+appName) == win {
		t.Fatal("lost window after guide teardown")
	}
	win = app.Surface("title:" + appName)
	win.FocusWindow()
	win.Press("role:button 去授权")
	win.BlurWindow()
	app.Post(a.setup.Close)
	app.Settle()
	if a.setup.Closed() || app.Surface("title:"+appName) == win {
		t.Fatal("lost window during handoff")
	}
	win = app.Surface("title:" + appName)
	win.Press("role:button 去授权")
	if !win.Close() {
		t.Fatal("user close was blocked")
	}
	app.Advance(3 * time.Second)
	if len(app.Surfaces()) != 0 || app.Guide != "" || !a.pendingSetup() {
		t.Fatal("reopened after intentional close")
	}
}

func TestTrayRecovery(t *testing.T) {
	a := &application{Menu: &Menu{dir: t.TempDir()}, access: func() (bool, bool) { return false, false }}
	app := testApp(t, a)
	tray := app.Tray("index:0")
	if _, err := png.Decode(bytes.NewReader(tray.Icon)); err != nil || !tray.Template || tray.HasView {
		t.Fatal("expected native template icon", err)
	}
	app.SetTrayVisible("index:0", false)
	app.Advance(3 * time.Second)
	if trays := app.Trays(); len(trays) != 1 || !trays[0].Visible || trays[0].ID == tray.ID {
		t.Fatal("status item not restored")
	}
	app.ClickTray("index:0", core.MouseButtonLeft)
	app.ChoosePopup("桌面权限…")
	if len(app.Surfaces()) != 1 {
		t.Fatal("duplicate permission window")
	}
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
		if app.Permissions[p] != core.PermissionDenied || app.Guide != p {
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

func TestServerNeverRegistersTray(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_AGENT_KIND", "computer")
	if server, err := New("server", dir); err != nil || server != nil {
		t.Fatal("explicit server mode launched a menu", err)
	}
	t.Setenv("ZAKURA_AGENT_KIND", "server")
	if menu, err := New("computer", dir); err != nil || menu != nil {
		t.Fatal("server LaunchAgent launched a menu", err)
	}
	if nsgotest.Target() != "" {
		return
	}
	// Exercise the actual status item registration even with a stale Menu.
	a := &application{Menu: &Menu{dir: dir}}
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		a.app = cx
		a.ensureTray()
		cx.AfterFunc(2*time.Second, a.ensureTray)
	})
	app.Advance(3 * time.Second)
	if len(app.Trays()) != 0 || a.tray != nil {
		t.Fatal("server registered a status item")
	}
}

func TestMenuAndSetup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZAKURA_AGENT_KIND", "computer")
	t.Setenv("ZAKURA_AGENT_MENU", "1")
	t.Setenv("ZAKURA_DISABLE_SELF_UPDATE", "")
	t.Setenv("ZAKURA_AGENT_SERVER", "https://runner.example:9443")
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
