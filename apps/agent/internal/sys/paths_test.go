package sys

import (
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServerScopedDataAndService(t *testing.T) {
	t.Setenv("ZAKURA_AGENT_DATA_DIR", "")
	t.Setenv("ZAKURA_AGENT_LEGACY_DATA", "")
	legacy := platformDataDir()
	for _, host := range []string{"one.example", "two.example"} {
		t.Setenv("ZAKURA_AGENT_INSTANCE", host)
		if InstanceService() != "zakura-agent-"+host || DefaultDataDir() != filepath.Join(filepath.Dir(legacy), InstanceService()) {
			t.Fatal("missing instance isolation", host)
		}
	}
	t.Setenv("ZAKURA_AGENT_LEGACY_DATA", "1")
	if DefaultDataDir() != legacy || InstanceService() != "zakura-agent-two.example" {
		t.Fatal("migration changed storage or service name")
	}
}

func TestDefaultDataDirNotHardcodedVarZakura(t *testing.T) {
	d := DefaultDataDir()
	if strings.HasPrefix(d, "/var/zakura") {
		t.Fatalf("数据目录不应写死 /var/zakura，得到 %s", d)
	}
	switch runtime.GOOS {
	case "windows":
		if !strings.Contains(strings.ToLower(d), "zakura") {
			t.Fatalf("Windows 数据目录应含 zakura: %s", d)
		}
	case "darwin":
		if !strings.Contains(d, "Application Support") && !strings.Contains(d, "zakura") {
			t.Fatalf("macOS 数据目录异常: %s", d)
		}
	}
}

func TestLoopbackDetectionAndProxyBypass(t *testing.T) {
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "")
	for _, raw := range []string{"http://localhost:8787/api", "http://127.0.0.1:8787/api", "http://[::1]:8787/api"} {
		if !IsLoopbackURL(raw) {
			t.Fatalf("expected loopback URL: %s", raw)
		}
		u, _ := url.Parse(raw)
		proxyURL, err := LoopbackAwareProxy(&http.Request{URL: u})
		if err != nil || proxyURL != nil {
			t.Fatalf("loopback URL %s routed through proxy: %v %v", raw, proxyURL, err)
		}
	}
	SetServerURL("http://localhost:8787")
	defer SetServerURL("")
	if got := primaryIP(); got != "127.0.0.1" {
		t.Fatalf("expected 127.0.0.1 for loopback server, got %q", got)
	}
}
