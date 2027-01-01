package sys

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/Moonrend/Zakura/apps/agent/internal/docker"
)

// Version 由 -ldflags 注入。
var Version = "dev"

var configuredServerURL atomic.Value

// SetServerURL records the active control-plane URL so local loopback runs
// bind node-reported endpoints to 127.0.0.1 regardless of Wi-Fi changes.
func SetServerURL(raw string) {
	configuredServerURL.Store(strings.TrimSpace(raw))
}

func IsLoopbackHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]")), ".")
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(h)
	return err == nil && addr.Unmap().IsLoopback()
}

func IsLoopbackURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return false
	}
	return IsLoopbackHost(u.Hostname())
}

// LoopbackAwareProxy bypasses HTTP_PROXY / HTTPS_PROXY / ALL_PROXY when talking
// to a local loopback control plane, avoiding macOS proxy tool interception.
func LoopbackAwareProxy(req *http.Request) (*url.URL, error) {
	if req != nil && req.URL != nil && IsLoopbackHost(req.URL.Hostname()) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(req)
}

type DiskInfo struct {
	TotalBytes uint64 `json:"totalBytes"`
	FreeBytes  uint64 `json:"freeBytes"`
}

type HostInfo struct {
	Hostname    string   `json:"hostname"`
	Platform    string   `json:"platform"`
	Arch        string   `json:"arch"`
	PrimaryIP   string   `json:"primaryIp,omitempty"`
	DockerOK    bool     `json:"-"`
	DockerVer   string   `json:"dockerVersion,omitempty"`
	StorageRoot string   `json:"storageRoot"`
	Disk        DiskInfo `json:"disk"`
}

type InfoResult struct {
	Version      string         `json:"version"`
	Kind         string         `json:"kind"`
	Capabilities map[string]any `json:"capabilities"`
	HostInfo     HostInfo       `json:"hostInfo"`
	StorageRoot  string         `json:"storageRoot"`
	Docker       docker.Ping    `json:"docker"`
	BinPath      string         `json:"binPath"`
	GOOS         string         `json:"goos"`
	GOARCH       string         `json:"goarch"`
	SHA256       string         `json:"sha256,omitempty"`
	StreamOwner  string         `json:"streamOwner,omitempty"`
}

// VersionInfo does not invoke Docker, scan disks or probe the network.
func VersionInfo() map[string]any {
	info := map[string]any{
		"version": Version, "binPath": currentBin(), "sha256": currentSHA256(),
		"goos": runtime.GOOS, "goarch": runtime.GOARCH,
		"updateError": selfUpdater.errorMessage(),
	}
	if needsMacSigningMigration(currentBin(), currentSHA256()) {
		info["macSigningMigration"] = true
	}
	return info
}

func Collect(kind, storageRoot string) InfoResult {
	host, _ := os.Hostname()
	var d docker.Ping
	if kind == "server" {
		d = docker.Probe()
	}
	hi := HostInfo{
		Hostname:    host,
		Platform:    runtime.GOOS,
		Arch:        runtime.GOARCH,
		PrimaryIP:   primaryIP(),
		DockerVer:   d.Version,
		StorageRoot: storageRoot,
		Disk:        diskUsage(storageRoot),
	}
	return InfoResult{
		Version: Version,
		Kind:    kind,
		Capabilities: map[string]any{
			"autoUpdate": InstanceService() != ServiceName && UpdatesAllowed(),
			"host":       true,
			"docker":     d.OK,
			// Windows and Unix both provide a real interactive terminal.
			"pty":                          true,
			"privateAtomicFS":              true,
			"boundedExecOutput":            true,
			"boundedDockerExecInputOutput": kind == "server",
			"filesystemNoFollowStat":       true,
			"filesystemWorkspaceMigration": true,
			"dockerCreateReceipts":         kind == "server",
		},
		HostInfo:    hi,
		StorageRoot: storageRoot,
		Docker:      d,
		BinPath:     currentBin(),
		GOOS:        runtime.GOOS,
		GOARCH:      runtime.GOARCH,
		SHA256:      currentSHA256(),
	}
}

func currentBin() string {
	p, err := executablePath()
	if err != nil {
		return DefaultBinPath()
	}
	return p
}

func primaryIP() string {
	serverURL, _ := configuredServerURL.Load().(string)
	if serverURL == "" {
		serverURL = os.Getenv("ZAKURA_AGENT_SERVER")
	}
	if IsLoopbackURL(serverURL) {
		return "127.0.0.1"
	}
	// UDP 拨号取本机出口地址；Windows 上 Get-NetRoute.NextHop 是网关不是本机 IP。
	if c, err := net.Dial("udp", "1.1.1.1:80"); err == nil {
		defer c.Close()
		if a, ok := c.LocalAddr().(*net.UDPAddr); ok && a.IP != nil && !a.IP.IsUnspecified() {
			return a.IP.String()
		}
	}
	if ip := firstInterfaceUnicastIP(); ip != "" {
		return ip
	}
	return "127.0.0.1"
}

func firstInterfaceUnicastIP() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var fallbackV6 string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch v := addr.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || !ip.IsGlobalUnicast() {
				continue
			}
			if v4 := ip.To4(); v4 != nil {
				return v4.String()
			}
			if fallbackV6 == "" {
				fallbackV6 = ip.String()
			}
		}
	}
	return fallbackV6
}
