package menubar

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
)

const appName = "Zakura Runner"

type installation struct{ bundle, bin, device, plist, label string }

func paths(home, instance string) installation {
	service := sys.ServiceName + "-" + instance
	bundle := filepath.Join(home, "Applications", "Zakura", service, appName+".app")
	label := sys.LaunchdLabel + "." + instance
	return installation{bundle, filepath.Join(bundle, "Contents", "MacOS", appName), filepath.Join(home, ".config", "zakura", service, "device"), filepath.Join(home, "Library", "LaunchAgents", label+".plist"), fmt.Sprintf("gui/%d/%s", os.Getuid(), label)}
}

// Opening the app in Finder after Quit starts the registered job, including
// its configured identity and paths, without copying secrets into the app.
func Reopen() bool {
	if len(os.Args) != 1 || os.Getenv("ZAKURA_AGENT_DEVICE_DIR") != "" {
		return false
	}
	bin, err := os.Executable()
	if err != nil || filepath.Base(bin) != appName {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	service := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(bin)))))
	instance, ok := strings.CutPrefix(service, sys.ServiceName+"-")
	i := paths(home, instance)
	if !ok || instance == "" || i.bin != bin {
		return false
	}
	if err := exec.Command("/bin/launchctl", "kickstart", i.label).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "无法启动后台服务，请检查登录项或重新安装。")
	}
	return true
}

func New(kind, dir string) (*Menu, error) {
	if kind != "computer" || dir == "" || os.Getenv("ZAKURA_AGENT_MENU") != "1" {
		return nil, nil
	}
	return newMenu(dir)
}

func installed() installation {
	home, _ := os.UserHomeDir()
	return paths(home, os.Getenv("ZAKURA_AGENT_INSTANCE"))
}

func (m *Menu) restart() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(m.dir, "show-setup"), nil, 0600); err != nil {
		return err
	}
	return syscall.Exec(bin, os.Args, os.Environ())
}

func (i installation) validate(dir, bin string) error {
	bad := errors.New("无法核对安装位置，已取消卸载。请重新运行安装命令后重试。")
	if i.device != dir || i.bin != bin || sys.InstanceService() == sys.ServiceName {
		return bad
	}
	raw, err := os.ReadFile(i.plist)
	if err != nil || !strings.Contains(string(raw), "<string>"+bin+"</string>") || !strings.Contains(string(raw), "<string>"+dir+"</string>") {
		return bad
	}
	return nil
}

// Only remove the known files of this installation. Never recursively remove
// an applications directory, the workspace, logs or another Runner's files.
func (i installation) remove() error {
	if err := sys.RemoveMacApp(i.bundle); err != nil {
		return err
	}
	for _, group := range []struct {
		dir   string
		names []string
	}{
		{filepath.Dir(i.plist), []string{filepath.Base(i.plist)}},
		{i.device, []string{"identity.json", preferencesFile, "show-setup", "desktop-request", "desktop-status"}},
	} {
		root, err := statefs.OpenRoot(group.dir)
		if err != nil {
			return err
		}
		for _, name := range group.names {
			if err = root.Remove(name); err != nil && !os.IsNotExist(err) {
				root.Close()
				return err
			}
		}
		root.Close()
	}
	_ = os.Remove(filepath.Dir(i.bundle))
	return nil
}

func (m *Menu) uninstall() error {
	i := installed()
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if err = i.validate(m.dir, bin); err != nil {
		return err
	}
	if err = i.remove(); err != nil {
		return err
	}
	// Booting out our own job can deliver SIGTERM immediately.
	return exec.Command("/bin/launchctl", "bootout", i.label).Run()
}
