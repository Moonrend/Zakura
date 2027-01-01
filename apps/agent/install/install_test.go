package install

import (
	"os/exec"
	"strings"
	"testing"
)

func TestInstanceName(t *testing.T) {
	for _, origin := range []string{"https://api.example", "https://API.Example.:443/app"} {
		if Instance(origin) != "api.example" {
			t.Fatal("inconsistent default HTTPS instance")
		}
	}
	seen := make(map[string]bool)
	for _, host := range []string{"api.example", "api.example:8443", "[::1]", "[::1]:8443", strings.Repeat("abc.", 20) + "one", strings.Repeat("abc.", 20) + "two"} {
		name := Instance("https://" + host)
		if name == "" || seen[name] || len(name) > 65 || unsafeName.MatchString(name) {
			t.Fatal("unsafe or ambiguous instance", name)
		}
		seen[name] = true
	}
}

func TestNodeInstanceIsolation(t *testing.T) {
	seen := map[string]bool{}
	for _, target := range [][3]string{{"https://api.example", "one", "computer"}, {"https://api.example", "one", "server"}, {"https://api.example", "two", "server"}, {"https://api.example/path", "two", "server"}, {"https://api.example:8443", "two", "server"}} {
		name := NodeInstance(target[0], target[1], target[2])
		if !strings.HasPrefix(name, target[2]+"-api.example") || len(name) > 65 || unsafeName.MatchString(name) || seen[name] {
			t.Fatal(name)
		}
		seen[name] = true
	}
}

func TestPowerShellOneLine(t *testing.T) {
	pwsh, err := exec.LookPath("pwsh")
	if err != nil {
		t.Skip("PowerShell unavailable")
	}
	token := "ins_123_" + strings.Repeat("a", 43)
	command := PowerShellCommand("https://api.example/install.ps1", token)
	stub := `
$ErrorActionPreference = 'Stop'
function Invoke-RestMethod($Uri, $MaximumRedirection, $ErrorAction) {
  if ($MaximumRedirection -ne 0 -or $Uri -ne 'https://api.example/setup.ps1') { throw 'unexpected entry request' }
  return @'
` + strings.Replace(SetupPowerShell, "__INSTALL_URL__", "'https://api.example/install.ps1'", 1) + `
'@
}
function Invoke-WebRequest([switch]$UseBasicParsing, $MaximumRedirection, $Headers, $Uri) {
  if ($MaximumRedirection -ne 0 -or $Headers.Authorization -cne 'Bearer ` + token + `' -or $Uri -ne 'https://api.example/install.ps1') { throw 'unexpected request' }
  return @{ StatusCode=200; Content='if ($RunnerInstallToken -cne ''` + token + `'') { throw ''missing token'' }; Write-Output ''installed''' }
}
`
	cmd := exec.Command(pwsh, "-NonInteractive", "-NoProfile", "-Command", stub+command)
	if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "installed" {
		t.Fatalf("PowerShell bootstrap: %v %s", err, out)
	}
}
