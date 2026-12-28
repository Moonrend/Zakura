// Package install embeds the official persistent-service installers.
package install

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

//go:embed install.sh
var Shell string

//go:embed install.ps1
var PowerShell string

var unsafeName = regexp.MustCompile(`[^a-z0-9.-]`)

// The migration helper can recognize an old inline/file credential without
// sending that credential back to the server or publishing its stored hash.
func LegacyProof(id, tokenHash string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("zakura-legacy-install-v1/"+id+"/"+tokenHash)))
}

// Instance is shared by systemd, launchd and Windows. Keep names readable,
// including for long DNS names, IPv6 literals and non-default HTTPS ports.
func Instance(control string) string {
	u, err := url.Parse(control)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if port := u.Port(); port != "" && port != "443" {
		host += ":" + port
	}
	if len(host) <= 64 && !unsafeName.MatchString(host) {
		return host
	}
	sum := sha256.Sum256([]byte(host))
	label := unsafeName.ReplaceAllString(host, "-")
	return fmt.Sprintf("%.48s-%x", label, sum[:8])
}

// Only the short-lived grant belongs in clipboard text. Keep long-lived
// manual credentials out of commands and all credentials out of URLs/argv.
var grant = regexp.MustCompile(`^ins_[0-9]+_[a-zA-Z0-9_-]{43}$`)

func ShellCommand(scriptURL, token string) string {
	source := `token=$ZAKURA_AGENT_TOKEN`
	if grant.MatchString(token) {
		source = `token='` + token + `'`
	}
	return strings.Join([]string{
		`(set +x`, `set -e`, `unset token`, source, `unset ZAKURA_AGENT_TOKEN`, `test -n "$token"`,
		`file=$(mktemp)`, `trap 'rm -f "$file"' EXIT`,
		`status_code=$(printf 'Authorization: Bearer %s\n' "$token" | curl -q -fgsS --proto '=https' --tlsv1.2 --noproxy 'localhost,127.0.0.1,::1' --header @- --output "$file" --write-out '%{http_code}' '` + strings.ReplaceAll(scriptURL, "'", "'\\''") + `')`,
		`[ "$status_code" = 200 ] || exit 1`,
		`if [ "$(id -u)" != 0 ] && [ "$(uname -s)" = Linux ] && command -v sudo >/dev/null; then set -- sudo; else set --; fi`,
		`printf '%s\n' "$token" | "$@" env ZAKURA_AGENT_TOKEN_STDIN=1 ZAKURA_AGENT_CA_FILE="${ZAKURA_AGENT_CA_FILE-}" ZAKURA_AGENT_CERT_FILE="${ZAKURA_AGENT_CERT_FILE-}" ZAKURA_AGENT_KEY_FILE="${ZAKURA_AGENT_KEY_FILE-}" sh "$file")`,
	}, "; ")
}

func PowerShellCommand(scriptURL, token string) string {
	source := `$env:ZAKURA_AGENT_TOKEN`
	if grant.MatchString(token) {
		source = `'` + token + `'`
	}
	return strings.Join([]string{
		`& { $ErrorActionPreference='Stop'`, `$RunnerInstallToken=` + source, `$env:ZAKURA_AGENT_TOKEN=$null`,
		`if (!$RunnerInstallToken) { throw 'Missing install token' }`,
		`$response=Invoke-WebRequest -UseBasicParsing -MaximumRedirection 0 -Headers @{Authorization="Bearer $RunnerInstallToken"} -Uri '` + strings.ReplaceAll(scriptURL, "'", "''") + `'`,
		`if ($response.StatusCode -ne 200) { throw 'Install download failed' }`, `& ([ScriptBlock]::Create($response.Content)) }`,
	}, "; ")
}
