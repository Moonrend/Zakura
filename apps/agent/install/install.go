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
func ShellCommand(scriptURL string) string {
	return `bash <<'ZAKURA_INSTALL'
set +x
set -e
token=$ZAKURA_AGENT_TOKEN
unset ZAKURA_AGENT_TOKEN
if [ -z "$token" ]; then read -rsp 'Runner token: ' token </dev/tty; printf '\n'; fi
[[ $token =~ ^rnr_[a-zA-Z0-9_-]+$ ]] || exit 1
file=$(mktemp)
trap 'rm -f "$file"' EXIT
status=$(printf 'Authorization: Bearer %s\n' "$token" | curl -q -fgsS --proto '=https' --tlsv1.2 --noproxy 'localhost,127.0.0.1,::1' --header @- --output "$file" --write-out '%{http_code}' '` + strings.ReplaceAll(scriptURL, "'", "'\\''") + `')
[ "$status" = 200 ] || { printf 'Install failed (HTTP %s)\n' "$status" >&2; exit 1; }
as_root=
if (( EUID )) && command -v sudo >/dev/null; then as_root=sudo; fi
printf '%s\n' "$token" | $as_root env ZAKURA_AGENT_TOKEN_STDIN=1 ZAKURA_AGENT_CA_FILE="$ZAKURA_AGENT_CA_FILE" ZAKURA_AGENT_CERT_FILE="$ZAKURA_AGENT_CERT_FILE" ZAKURA_AGENT_KEY_FILE="$ZAKURA_AGENT_KEY_FILE" sh "$file"
ZAKURA_INSTALL`
}

func PowerShellCommand(scriptURL string) string {
	return `& {
  $ErrorActionPreference = 'Stop'
  $RunnerInstallToken = $env:ZAKURA_AGENT_TOKEN
  $env:ZAKURA_AGENT_TOKEN = $null
  if (!$RunnerInstallToken) { $RunnerInstallToken = [Net.NetworkCredential]::new('', (Read-Host 'Runner token' -AsSecureString)).Password }
  if ($RunnerInstallToken -cnotmatch '\Arnr_[a-zA-Z0-9_-]+\z') { throw 'Invalid Runner token' }
  $response = Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -Headers @{Authorization="Bearer $RunnerInstallToken"} -Uri '` + strings.ReplaceAll(scriptURL, "'", "''") + `'
  if ($response.StatusCode -ne 200) { throw 'Install download failed' }
  & ([ScriptBlock]::Create($response.Content))
}`
}
