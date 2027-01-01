#!/bin/sh
# Parse the whole bootstrap before running it, including when piped into sh.
zakura_setup() {
  set +x
  set -eu
  unset token
  token=${ZAKURA_AGENT_TOKEN:?Missing installation grant}
  unset ZAKURA_AGENT_TOKEN
  case "$token" in *[!a-zA-Z0-9_-]*) exit 2 ;; ins_*) ;; *) exit 2 ;; esac
  file=$(mktemp)
  trap 'rm -f "$file"' EXIT
  status_code=$(printf 'Authorization: Bearer %s\n' "$token" | curl -q -fgsS --proto '=https' --tlsv1.2 \
    --noproxy 'localhost,127.0.0.1,::1' --header @- --output "$file" --write-out '%{http_code}' __INSTALL_URL__)
  [ "$status_code" = 200 ] && [ -s "$file" ] || { echo '安装文件下载失败，请重新获取安装命令。' >&2; exit 1; }
  set --
  if [ __KIND__ = server ] && [ "$(id -u)" != 0 ] && [ "$(uname -s)" = Linux ] && command -v sudo >/dev/null; then set -- sudo; fi
  printf '%s\n' "$token" | "$@" env ZAKURA_AGENT_TOKEN_STDIN=1 ZAKURA_AGENT_CA_FILE="${ZAKURA_AGENT_CA_FILE-}" \
    ZAKURA_AGENT_CERT_FILE="${ZAKURA_AGENT_CERT_FILE-}" ZAKURA_AGENT_KEY_FILE="${ZAKURA_AGENT_KEY_FILE-}" sh "$file"
}
zakura_setup
