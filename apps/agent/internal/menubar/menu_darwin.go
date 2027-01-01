package menubar

import (
	"context"
	"net/url"
	"os"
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
	app    *core.Scope
	after  func() error
	access func() (bool, bool)
}

func (a *application) permissionsGranted() (bool, bool) {
	if a.access != nil {
		return a.access()
	}
	return host.Access()
}

func (m *Menu) show(ctx context.Context) func() error {
	a := &application{Menu: m}
	nsgo.Run(func(app *core.Scope) { a.start(ctx, app) }, nsgo.HideDock(), nsgo.InstanceKey(sys.InstanceService()))
	return a.after
}

func (a *application) start(ctx context.Context, app *core.Scope) {
	a.app = app
	desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
	stop := context.AfterFunc(ctx, func() { app.Post(app.Quit) })
	app.Cleanup(func() { stop() })
	desktop.OnReopen(app, a.settings)
	desktop.NewTray(app, desktop.TrayOptions{Tooltip: appName, Menu: a.items, View: func(*core.Scope) core.Node {
		return core.Box("h-full items-center justify-center", core.Icon{SVG: lucide.MonitorDot(), Class: "size-4 text-black dark:text-white"})
	}})
	if os.Remove(filepath.Join(a.dir, "show-setup")) == nil {
		a.permissions()
	}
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

func (a *application) window(key, title string, height core.Points, content func(*core.Scope) core.Node) {
	desktop.OpenWindow(a.app, desktop.WindowOptions{Key: key, Title: title, Width: 496, Height: height, Constraints: desktop.WindowConstraints{NoResize: true, NoMinimize: true}}, content)
}

func (a *application) permissions() {
	a.window("permissions", appName, 430, a.permissionView)
}

func (a *application) permissionView(cx *core.Scope) core.Node {
	win := desktop.CurrentWindow(cx)
	screen, input := core.NewSignal(cx, false), core.NewSignal(cx, false)
	refresh := func() { s, i := a.permissionsGranted(); screen.Set(s); input.Set(i) }
	var probe func()
	probe = func() { refresh(); cx.AfterFunc(1500*time.Millisecond, probe) }
	probe()
	row := func(icon *core.SVG, title, detail string, permission core.Permission, allowed *core.Signal[bool]) core.Node {
		guide := func() {
			cx.RequestPermission(permission, func(core.PermissionStatus) {
				refresh()
				if !allowed.Get() {
					desktop.GuidePermission(cx, permission, desktop.GuideOptions{App: installed().bundle, Name: appName}, func(core.PermissionStatus) { refresh() })
				}
			})
		}
		return core.Box("flex-row items-center gap-3 py-3 px-4",
			core.Icon{SVG: icon, Class: "size-5 " + ink},
			core.Box("flex-1 gap-1", core.Text{Content: title, Class: "text-sm font-semibold " + ink}, core.Text{Content: detail, Class: muted}),
			core.Show{When: allowed.Get, Then: func(*core.Scope) core.Node {
				return core.Box("flex-row gap-1 items-center", core.Icon{SVG: lucide.CircleCheck(), Class: "size-4 text-green-600"}, core.Text{Class: "text-sm text-green-700 dark:text-green-400", Content: "已允许"})
			}, Else: func(*core.Scope) core.Node { return button("去授权", true, guide) }},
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
		win.Close()
	}
	return core.Box(background,
		core.Box("gap-2", core.Text{Class: "text-xl font-semibold " + ink, Content: "在这台 Mac 上启用桌面控制"},
			core.Text{Class: muted, Content: "获准的空间可用你的账户操作文件和终端。开启桌面控制后，还能看到主屏幕并操作其他应用。"}),
		core.Box("rounded-xl bg-white dark:bg-neutral-800",
			row(lucide.ScreenShare(), "屏幕录制", "共享主屏幕画面，不采集音频。", core.PermissionScreenRecording, screen),
			core.Box("h-px mx-4 bg-neutral-200 dark:bg-neutral-700"),
			row(lucide.MousePointer2(), "辅助功能", "允许远程点击、滚动和键盘输入。", core.PermissionAccessibility, input)),
		core.Show{When: func() bool { return screen.Get() && input.Get() }, Then: func(*core.Scope) core.Node {
			return core.Text{Class: muted, Content: "两项系统权限均已允许。你随时可以从菜单栏的「桌面权限…」关闭桌面控制。"}
		}, Else: func(*core.Scope) core.Node {
			return core.Text{Class: muted, Content: "将浮窗中的 Zakura Runner 拖入系统设置列表，或点「＋」添加，再打开开关。已授权但状态没变时，请重新启动。"}
		}},
		core.Box("flex-1"),
		core.Box("flex-row items-center gap-2",
			button("重新启动…", false, func() { a.confirmRestart(cx) }), core.Box("flex-1"),
			button("仅用文件和终端", false, func() { setDesktop(false) }),
			core.Show{When: func() bool { return screen.Get() && input.Get() }, Then: func(*core.Scope) core.Node {
				label := "开启桌面控制"
				if a.DesktopEnabled() {
					label = "完成"
				}
				return button(label, true, func() { setDesktop(true) })
			}}))
}

func (a *application) confirmRestart(cx *core.Scope) {
	base.ShowAlertDialog(cx, base.AlertDialog{Title: "重新启动 Zakura Runner？", Description: "终端和桌面连接会暂时断开。重新连接后会再次检查权限。", Actions: []core.AlertAction{{Label: "取消", Role: core.AlertCancel}, {Label: "重新启动"}}}, func(label string) {
		if label == "重新启动" {
			a.after = a.restart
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
