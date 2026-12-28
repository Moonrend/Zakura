// Package install embeds the official persistent-service installers.
package install

import (
	_ "embed"
	"strings"
)

//go:embed install.sh
var Shell string

//go:embed install.ps1
var PowerShell string

// Prompt separately: a pasted command may be retained in shell history. Keep the
// header on stdin and check the final status before running any downloaded bytes.
type Target struct {
	Control, Server, ID, Kind string
	Automatic                 bool
}

func (t Target) args(escape string) string {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", escape) + "'" }
	return " -control " + quote(t.Control) + " -server " + quote(t.Server) + " -node-id " + quote(t.ID) + " -kind " + quote(t.Kind)
}
func (t Target) ShellCommand(scriptURL string) string {
	source, prefix := "token=$ZAKURA_AGENT_TOKEN", "(ins|rnr)"
	if t.Automatic {
		prefix = "ins"
		source = `token=
if [[ $ZAKURA_AGENT_TOKEN == ins_* ]]; then token=$ZAKURA_AGENT_TOKEN; fi`
	}
	return `bash <<'ZAKURA_INSTALL'
set +x
set -e
agent="$HOME/.local/bin/zakura-agent"
state="$HOME/.config/zakura/device"
as_root=
if (( ! EUID )) || [[ $(uname -s) == Linux && -d /etc/zakura/device ]]; then
  agent=/usr/local/bin/zakura-agent
  state=/etc/zakura/device
  if (( EUID )); then as_root=sudo; fi
fi
if [[ -d $state && -x $agent ]] && $as_root "$agent" -check-device "$state"` + t.args("'\\''") + `; then
  if [[ $(uname -s) == Darwin ]]; then
    domain="gui/$EUID"; if (( ! EUID )); then domain=system; fi
    launchctl kickstart "$domain/dev.zakura.agent"
  elif [[ $state == /etc/* ]]; then $as_root systemctl start zakura-agent
  else systemctl --user start zakura-agent; fi
  printf '已复用本机设备身份。\n'; exit 0
fi
unset token
` + source + `
unset ZAKURA_AGENT_TOKEN
if [ -z "$token" ]; then read -rsp 'Runner token: ' token </dev/tty; printf '\n'; fi
[[ $token =~ ^` + prefix + `_[a-zA-Z0-9_-]+$ ]] || exit 1
file=$(mktemp)
trap 'rm -f "$file"' EXIT
status=$(printf 'Authorization: Bearer %s\n' "$token" | curl -q -fgsS --proto '=https' --tlsv1.2 --noproxy 'localhost,127.0.0.1,::1' --header @- --output "$file" --write-out '%{http_code}' '` + strings.ReplaceAll(scriptURL, "'", "'\\''") + `')
[ "$status" = 200 ] || { printf 'Install failed (HTTP %s)\n' "$status" >&2; exit 1; }
as_root=
if (( EUID )) && command -v sudo >/dev/null && [[ $token != ins_* || $(uname -s) != Darwin ]]; then as_root=sudo; fi
printf '%s\n' "$token" | $as_root env ZAKURA_AGENT_TOKEN_STDIN=1 ZAKURA_AGENT_CA_FILE="$ZAKURA_AGENT_CA_FILE" ZAKURA_AGENT_CERT_FILE="$ZAKURA_AGENT_CERT_FILE" ZAKURA_AGENT_KEY_FILE="$ZAKURA_AGENT_KEY_FILE" sh "$file"
ZAKURA_INSTALL`
}

func (t Target) PowerShellCommand(scriptURL string) string {
	source, prefix := `$RunnerInstallToken = $env:ZAKURA_AGENT_TOKEN`, "(ins|rnr)"
	if t.Automatic {
		prefix = "ins"
		source = `$RunnerInstallToken = if ($env:ZAKURA_AGENT_TOKEN -clike 'ins_*') { $env:ZAKURA_AGENT_TOKEN } else { $null }`
	}
	return `& {
  $ErrorActionPreference = 'Stop'
  $user = [Security.Principal.WindowsIdentity]::GetCurrent()
  $admin = ([Security.Principal.WindowsPrincipal]$user).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
  $base = if ($admin) { $env:ProgramData } else { $env:LocalAppData }
  $dir = Join-Path $base 'zakura\bin'
  $bin = Join-Path $dir 'zakura-agent.exe'
  $state = Join-Path $dir 'device'
  if ((Test-Path -LiteralPath $bin) -and (Test-Path -LiteralPath $state)) {
    if ($admin) {
      foreach ($path in @((Split-Path $dir),$dir,$bin)) {
        if (((Get-Item -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint) -or (Get-Acl -LiteralPath $path).GetOwner([Security.Principal.SecurityIdentifier]).Value -notin $user.User.Value,'S-1-5-18','S-1-5-32-544') { throw 'Untrusted device directory' }
      }
    }
    & $bin -check-device $state` + t.args("''") + `
    if ($LASTEXITCODE -eq 0) {
      if ($admin) { Start-Service zakura-agent } else { Start-ScheduledTask -TaskName zakura-agent }
      Write-Host 'Existing device identity verified.'; return
    }
  }
  ` + source + `
  $env:ZAKURA_AGENT_TOKEN = $null
  if (!$RunnerInstallToken) { $RunnerInstallToken = [Net.NetworkCredential]::new('', (Read-Host 'Runner token' -AsSecureString)).Password }
  if ($RunnerInstallToken -cnotmatch '\A` + prefix + `_[a-zA-Z0-9_-]+\z') { throw 'Invalid Runner token' }
  $response = Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -Headers @{Authorization="Bearer $RunnerInstallToken"} -Uri '` + strings.ReplaceAll(scriptURL, "'", "''") + `'
  if ($response.StatusCode -ne 200) { throw 'Install download failed' }
  & ([ScriptBlock]::Create($response.Content))
}`
}
