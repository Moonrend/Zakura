package menubar

import (
	"context"
	_ "embed"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	host "github.com/Moonrend/Zakura/apps/agent/internal/desktop"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

type application struct {
	*Menu
	app      *core.Scope
	after    func() error
	access   func() (bool, bool)
	probe    func(context.Context) (bool, bool, error)
	tray     *desktop.Tray
	setup    *desktop.Window
	checkNow func()
}

//go:generate rsvg-convert zakuraTemplate.svg -o zakuraTemplate.png
//go:embed zakuraTemplate.png
var trayIcon []byte

func (a *application) permissionsGranted() (bool, bool) {
	if a.access != nil {
		return a.access()
	}
	return host.Access()
}

func (m *Menu) show(ctx context.Context) func() error {
	a := &application{Menu: m, probe: freshAccess}
	nsgo.Run(func(app *core.Scope) { a.start(ctx, app) }, nsgo.HideDock(), nsgo.InstanceKey(sys.InstanceService()))
	return a.after
}

func (a *application) start(ctx context.Context, app *core.Scope) {
	a.app = app
	desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
	stop := context.AfterFunc(ctx, func() { app.Post(app.Quit) })
	app.Cleanup(func() { stop() })
	desktop.OnReopen(app, a.reopen)
	a.ensureTray()
	// Let AppKit finish registering the status item before checking it. On
	// older systems Visible can mean temporarily occluded, so never loop.
	app.AfterFunc(2*time.Second, a.ensureTray)
	if a.pendingSetup() || a.reopenRequested() {
		a.reopen()
	}
	// Launch Services can reopen the bundle while launchd is already starting
	// this process. A kickstart of a running job does not send an AppKit event.
	var checkReopen func()
	checkReopen = func() {
		if a.reopenRequested() && os.Remove(filepath.Join(a.dir, "show-settings")) == nil {
			a.openRequestedWindow()
		}
		app.AfterFunc(2*time.Second, checkReopen)
	}
	app.AfterFunc(2*time.Second, checkReopen)
}

func (a *application) reopenRequested() bool {
	_, err := os.Stat(filepath.Join(a.dir, "show-settings"))
	return err == nil
}

func (a *application) ensureTray() {
	if a.Menu == nil || !sys.MacMenuEnabled() || a.tray.Visible() {
		return
	}
	a.tray.Remove()
	a.tray = desktop.NewTray(a.app, desktop.TrayOptions{Tooltip: appName, Icon: trayIcon, Template: true, Menu: a.items})
}

func (a *application) pendingSetup() bool {
	_, err := os.Stat(filepath.Join(a.dir, "show-setup"))
	if err == nil {
		return true
	}
	// Earlier releases consumed the setup marker before the user decided.
	_, err = os.Stat(filepath.Join(a.dir, preferencesFile))
	return os.IsNotExist(err)
}

func (a *application) reopen() {
	_ = os.Remove(filepath.Join(a.dir, "show-settings"))
	a.openRequestedWindow()
}

func (a *application) openRequestedWindow() {
	a.ensureTray()
	if a.checkNow != nil || a.pendingSetup() {
		a.permissions()
		return
	}
	if a.DesktopEnabled() {
		if screen, input := a.permissionsGranted(); !screen || !input {
			a.permissions()
			return
		}
	}
	a.settings()
}

func display(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(strings.TrimSpace(s)); len(r) > 42 {
		return string(r[:41]) + "…"
	} else {
		return string(r)
	}
}

func (a *application) items() []desktop.MenuItem {
	s := a.read()
	name := display(s.Device)
	if name == "" {
		name = appName
	}
	status, symbol := "正在连接…", "wifi.slash"
	if s.connected {
		status, symbol = "已连接", "checkmark.circle.fill"
	}
	var endpoint string
	if u, err := url.Parse(os.Getenv("ZAKURA_AGENT_SERVER")); err == nil {
		endpoint = u.Host
	}
	account := display(s.Team)
	if account == "" {
		account = "正在获取团队信息…"
	}
	if creator := display(s.CreatedBy); creator != "" {
		account += " · 创建者 " + creator
	}
	permission := "桌面控制未开启"
	if s.Desktop {
		permission = "需要重新授权"
		if screen, input := a.permissionsGranted(); screen && input {
			permission = "桌面控制已开启"
		}
	}
	local := "由云端推送新版本"
	updates := sys.UpdatesAllowed() && s.configured
	if !sys.UpdatesAllowed() {
		local = "本机服务已禁用自更新"
	} else if !s.configured {
		local = "等待云端配置"
	} else if !s.AutoUpdate {
		local = "云端已暂停自动更新"
	} else if s.PauseUpdates {
		local = "已在这台 Mac 上暂停"
	}
	check := map[string]string{"checking": "正在检查…", "downloading": "正在更新…", "busy": "已有更新任务…", "failed": "更新失败，重试…", "current": "已是最新版本，再次检查…", "unavailable": "云端暂无发布版本，再次检查…", "completed": "更新完成，再次检查…"}[s.phase]
	if check == "" || !s.busy() && (s.phase == "checking" || s.phase == "downloading" || s.phase == "busy") {
		check = "检查并安装更新…"
	}
	return []desktop.MenuItem{
		{Label: name + " · " + status, Subtitle: endpoint, Symbol: symbol, Disabled: true},
		{Label: account, Subtitle: "本机账户 · " + display(os.Getenv("USER")), Symbol: "person.crop.circle", Disabled: true},
		{Separator: true},
		{Label: "桌面权限…", Subtitle: permission, Symbol: "lock.shield", OnSelect: a.permissions},
		{Label: "设置…", Symbol: "gearshape", Shortcut: "mod+,", OnSelect: a.settings},
		{Separator: true},
		{Label: "自动更新", Subtitle: local, Checkable: true, Checked: updates && s.AutoUpdate && !s.PauseUpdates, Disabled: !updates || !s.AutoUpdate, OnSelect: func() {
			p := a.read().preferences
			p.PauseUpdates = !p.PauseUpdates
			if err := a.save(p); err != nil {
				showError(a.app, err)
			}
		}},
		{Label: check, Subtitle: "当前版本 " + display(sys.Version), Symbol: "arrow.triangle.2.circlepath", Disabled: !updates || s.busy(), OnSelect: a.manualUpdate},
		{Separator: true},
		{Label: "退出 Zakura Runner", Symbol: "power", Shortcut: "mod+q", OnSelect: a.app.Quit},
	}
}

const (
	background  = "flex-1 p-6 gap-4 bg-neutral-50 dark:bg-neutral-900"
	ink         = "text-neutral-900 dark:text-white"
	muted       = "text-sm text-neutral-600 dark:text-neutral-300"
	buttonStyle = "rounded-lg px-3 py-2 bg-neutral-200 hover:bg-neutral-300 dark:bg-neutral-700 dark:hover:bg-neutral-600"
)

func button(label string, primary bool, press func()) core.Node {
	style, color := buttonStyle, ink
	if primary {
		style = "rounded-lg px-3 py-2 bg-blue-600 hover:bg-blue-700 active:bg-blue-800"
		color = "text-white"
	}
	return base.Button{Label: label, Class: style, OnPress: func(core.PressEvent) { press() }, Children: []core.Node{core.Text{Content: label, Class: "text-sm font-medium " + color}}}
}

func showError(cx *core.Scope, err error) {
	base.ShowAlertDialog(cx, base.AlertDialog{Title: "操作未完成", Description: err.Error()}, nil)
}

func (a *application) window(key, title string, height core.Points, content func(*core.Scope) core.Node) *desktop.Window {
	return desktop.OpenWindow(a.app, desktop.WindowOptions{Key: key, Title: title, Width: 496, Height: height, Constraints: desktop.WindowConstraints{NoResize: true, NoMinimize: true}}, content)
}

func (a *application) permissions() {
	if a.checkNow != nil {
		a.checkNow()
	}
	a.setup = a.window("permissions", appName, 430, a.permissionView)
}

// macOS can cache a preflight denial for the lifetime of the GUI process.
// Ask the same signed executable without opening AppKit or requesting access.
// This result is only a hint to restart, never permission to use the desktop.
func freshAccess(parent context.Context) (screen, input bool, err error) {
	bin, err := os.Executable()
	if err != nil {
		return false, false, err
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, bin, "-check-mac-access").Output()
	if err != nil {
		return false, false, err
	}
	_, err = fmt.Sscan(string(out), &screen, &input)
	return
}

func (a *application) permissionView(cx *core.Scope) core.Node {
	win := desktop.CurrentWindow(cx)
	picker := cx.Env().OSVersion().AtLeast(27, 3)
	screen, input := core.NewSignal(cx, false), core.NewSignal(cx, false)
	screenRestart, inputRestart := core.NewSignal(cx, false), core.NewSignal(cx, false)
	needsRestart := func() bool { return screenRestart.Get() || inputRestart.Get() }
	ready := func() bool { return screen.Get() && input.Get() }
	refresh := func() {
		s, i := a.permissionsGranted()
		screen.Set(s)
		input.Set(i)
		if s {
			screenRestart.Set(false)
		}
		if i {
			inputRestart.Set(false)
		}
	}
	var tick func()
	tick = func() { refresh(); cx.AfterFunc(time.Second, tick) }
	tick()
	ctx := cx.Context()
	checkLabel := core.NewSignal(cx, "重新检测")
	var clearLabel func() bool
	feedback := func(label string) {
		if clearLabel != nil {
			clearLabel()
		}
		checkLabel.Set(label)
		clearLabel = cx.AfterFunc(2*time.Second, func() { checkLabel.Set("重新检测") })
	}
	var cancel context.CancelFunc
	var generation int
	check := func(manual bool) {
		generation++
		if cancel != nil {
			cancel()
		}
		refresh()
		if a.probe == nil || ready() {
			return
		}
		if manual {
			feedback("检测中…")
		}
		id := generation
		var checkCtx context.Context
		checkCtx, cancel = context.WithCancel(ctx)
		go func() {
			s, i, err := a.probe(checkCtx)
			cx.Post(func() {
				if id != generation {
					return
				}
				if err != nil {
					if manual {
						feedback("检测失败，重试")
					}
					return
				}
				refresh()
				screenRestart.Set(s && !screen.Get())
				inputRestart.Set(i && !input.Get())
				if manual {
					feedback("已重新检测")
				}
			})
		}()
	}
	var requesting bool
	var guideID int
	var stopGuide func()
	closeGuide := func() {
		guideID++
		if stopGuide != nil {
			stopGuide()
			stopGuide = nil
		}
	}
	returned := func() {
		closeGuide()
		check(false)
	}
	a.checkNow = returned
	cx.Cleanup(func() { a.checkNow = nil })
	// A background relaunch may leave the first window behind System Settings.
	// Raise it after AppKit has attached it, once, unless the user already
	// started a permission request or switched away from a focused window.
	seenFocus := false
	cx.AfterFunc(350*time.Millisecond, func() {
		if !seenFocus && !requesting && stopGuide == nil && !win.Focused() {
			win.Focus()
		}
	})
	cx.Effect(func() {
		if cx.Env().WindowFocused() {
			seenFocus = true
			cx.Post(returned)
		}
	})
	// The setup window belongs to the app, independent of either settings
	// window. Recover a lost surface during a handoff, but respect Cmd-W, the
	// close button, completion, and an explicit choice to skip setup.
	dismissed := false
	win.OnClosing(cx, func(*desktop.WindowClosing) { dismissed = true })
	if a.app != nil {
		a.app.Run(func() {
			win.OnClose(a.app, func() {
				// AppKit can dispose the guide before reporting the window loss.
				// The pending marker survives both callback orders.
				if !dismissed {
					a.app.Post(func() {
						if a.setup == win && a.pendingSetup() {
							a.permissions()
						}
					})
				}
			})
		})
	}
	row := func(icon *core.SVG, title, detail string, permission core.Permission, allowed, restart *core.Signal[bool]) core.Node {
		guide := func() {
			if requesting {
				return
			}
			refresh()
			if allowed.Get() {
				return
			}
			if err := markWindow(a.dir, "show-setup"); err != nil {
				showError(cx, err)
				return
			}
			closeGuide()
			// Asking first lets macOS add this signed app to the permission list.
			// The prompt can return before the user switches the permission on.
			requesting = true
			cx.RequestPermission(permission, func(status core.PermissionStatus) {
				requesting = false
				if cx.Disposed() {
					return
				}
				refresh()
				if allowed.Get() || restart.Get() || status.Allowed() {
					check(false)
					return
				}
				id := guideID
				stopGuide = desktop.GuidePermission(cx, permission, desktop.GuideOptions{App: installed().bundle, Name: appName}, func(core.PermissionStatus) {
					if cx.Disposed() || id != guideID {
						return
					}
					stopGuide = nil
					check(false)
					// Dismissing just the guide must leave the picker usable.
					if !win.Focused() && desktop.FrontmostApp(cx).ID != "com.apple.systempreferences" {
						win.Focus()
					}
				})
			})
		}
		return core.Box("flex-row items-center gap-3 py-3 px-4",
			core.Icon{SVG: icon, Class: "size-5 " + ink},
			core.Box("flex-1 gap-1", core.Text{Content: title, Class: "text-sm font-semibold " + ink}, core.Text{Content: detail, Class: muted}),
			core.Show{When: allowed.Get, Then: func(*core.Scope) core.Node {
				return core.Box("flex-row gap-1 items-center", core.Icon{SVG: lucide.CircleCheck(), Class: "size-4 text-green-600"}, core.Text{Class: "text-sm text-green-700 dark:text-green-400", Content: "已允许"})
			}, Else: func(*core.Scope) core.Node {
				return core.Show{When: restart.Get, Then: func(*core.Scope) core.Node {
					return core.Text{Class: "text-sm text-amber-700 dark:text-amber-400", Content: "重启后生效"}
				}, Else: func(*core.Scope) core.Node {
					return button("去授权", true, guide)
				}}
			}},
		)
	}
	setDesktop := func(enabled bool) {
		if enabled {
			refresh()
			if !screen.Get() || !input.Get() {
				return
			}
		}
		p := a.read().preferences
		p.Desktop = enabled
		if err := a.save(p); err != nil {
			showError(cx, err)
			return
		}
		if err := os.Remove(filepath.Join(a.dir, "show-setup")); err != nil && !os.IsNotExist(err) {
			showError(cx, err)
			return
		}
		dismissed = true
		win.Close()
	}
	inputTitle := "辅助功能"
	help := "点「去授权」后，在系统设置中打开 Zakura Runner 的开关。若未列出，可从浮窗拖入应用。"
	if picker {
		inputTitle = "系统与 App 保护覆盖"
		help = "点「去授权」后，打开 Zakura Runner 的开关。若未列出，从浮窗复制路径，点「＋」添加。浮窗挡住按钮时可点「×」关闭。"
	} else if cx.Env().OSVersion().Major >= 27 {
		inputTitle = "设备控制与数据访问"
	}
	return core.Box(background,
		core.Box("gap-2", core.Text{Class: "text-xl font-semibold " + ink, Content: "在这台 Mac 上启用桌面控制"},
			core.Text{Class: muted, Content: "获准的空间可用你的账户操作文件和终端。开启桌面控制后，还能看到主屏幕并操作其他应用。"}),
		core.Box("rounded-xl bg-white dark:bg-neutral-800",
			row(lucide.ScreenShare(), "屏幕录制", "共享主屏幕画面，不采集音频。", core.PermissionScreenRecording, screen, screenRestart),
			core.Box("h-px mx-4 bg-neutral-200 dark:bg-neutral-700"),
			row(lucide.MousePointer2(), inputTitle, "允许远程点击、滚动和键盘输入。", core.PermissionAccessibility, input, inputRestart)),
		core.Show{When: ready, Then: func(*core.Scope) core.Node {
			return core.Text{Class: muted, Content: "两项系统权限均已允许。你随时可以从菜单栏的「桌面权限…」关闭桌面控制。"}
		}, Else: func(*core.Scope) core.Node {
			return core.Show{When: needsRestart, Then: func(*core.Scope) core.Node {
				return core.Text{Class: muted, Content: "检测到系统已授权。请退出并重新打开 Zakura Runner，随后会自动回到这里继续设置。"}
			}, Else: func(*core.Scope) core.Node { return core.Text{Class: muted, Content: help} }}
		}},
		core.Box("flex-1"),
		core.Box("flex-row items-center gap-2",
			core.Show{When: func() bool { return !ready() }, Then: func(*core.Scope) core.Node {
				return base.Button{Label: "重新检测", Class: buttonStyle, OnPress: func(core.PressEvent) { check(true) }, Children: []core.Node{core.Text{ContentFunc: checkLabel.Get, Class: "text-sm font-medium " + ink}}}
			}}, core.Box("flex-1"),
			button("仅用文件和终端", false, func() { setDesktop(false) }),
			core.Show{When: ready, Then: func(*core.Scope) core.Node {
				label := "开启桌面控制"
				if a.DesktopEnabled() {
					label = "完成"
				}
				return button(label, true, func() { setDesktop(true) })
			}, Else: func(*core.Scope) core.Node {
				return core.Show{When: needsRestart, Then: func(*core.Scope) core.Node {
					return button("退出并重新打开…", true, func() { a.confirmRestart(cx) })
				}, Else: func(*core.Scope) core.Node { return button("重新启动…", false, func() { a.confirmRestart(cx) }) }}
			}}))
}

func (a *application) confirmRestart(cx *core.Scope) {
	base.ShowAlertDialog(cx, base.AlertDialog{Title: "重新启动 Zakura Runner？", Description: "终端和桌面连接会暂时断开。重新连接后会再次检查权限。", Actions: []core.AlertAction{{Label: "取消", Role: core.AlertCancel}, {Label: "重新启动"}}}, func(label string) {
		if label == "重新启动" {
			if err := markWindow(a.dir, "show-setup"); err != nil {
				showError(cx, err)
				return
			}
			a.after = sys.RestartMacApp
			a.app.Quit()
		}
	})
}

func (a *application) settings() {
	a.window("settings", "Zakura Runner 设置", 345, a.settingsView)
}

func (a *application) settingsView(cx *core.Scope) core.Node {
	return core.Box(background,
		core.Text{Class: "text-xl font-semibold " + ink, Content: "这台 Mac"},
		core.Text{Class: muted, Content: "登录后在后台运行。退出后，双击 Zakura Runner 可以重新连接，也可以等到下次登录。"},
		core.Box("flex-row gap-2", button("桌面权限…", false, a.permissions), button("登录项与扩展…", false, func() { cx.OpenURL("x-apple.systempreferences:com.apple.LoginItems-Settings.extension", nil) })),
		core.Box("flex-row gap-2", button("显示应用", false, func() { desktop.RevealFile(cx, installed().bundle, nil) }), button("显示工作目录", false, func() { desktop.RevealFile(cx, sys.DefaultDataDir(), nil) })),
		core.Box("flex-1"), core.Box("h-px bg-neutral-200 dark:bg-neutral-700"),
		core.Box("flex-row items-center gap-4", core.Text{Class: "flex-1 " + muted, Content: "移除本机连接与登录项，保留工作目录。"}, button("卸载…", false, func() { a.confirmRemoval(cx) })))
}

func (a *application) confirmRemoval(cx *core.Scope) {
	bin, err := os.Executable()
	if err == nil {
		err = installed().validate(a.dir, bin)
	}
	if err != nil {
		showError(cx, err)
		return
	}
	base.ShowAlertDialog(cx, base.AlertDialog{Title: "从这台 Mac 卸载 Zakura Runner？", Description: "将断开所有空间，移除直连应用、登录项、偏好设置和本机连接凭据。工作目录、日志、云端设备记录和 Docker 服务器都会保留。", Actions: []core.AlertAction{{Label: "取消", Role: core.AlertCancel}, {Label: "卸载", Role: core.AlertDestructive}}}, func(label string) {
		if label == "卸载" {
			a.after = a.uninstall
			a.app.Quit()
		}
	})
}
