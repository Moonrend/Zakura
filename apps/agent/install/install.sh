#!/bin/sh
# zakura-agent 一键安装：Linux systemd / macOS launchd
set -eu

SERVER="${ZAKURA_AGENT_SERVER:-}"
TOKEN="${ZAKURA_AGENT_TOKEN:-}"
KIND="${ZAKURA_AGENT_KIND:-computer}"
VERSION="${ZAKURA_AGENT_VERSION:-latest}"
BASE="${ZAKURA_AGENT_DOWNLOAD_BASE:-}"

if [ -z "$SERVER" ] || [ -z "$TOKEN" ]; then
  echo "需要 ZAKURA_AGENT_SERVER 与 ZAKURA_AGENT_TOKEN" >&2
  exit 2
fi

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  aarch64|arm64) arch=arm64 ;;
  *) echo "不支持的架构: $arch" >&2; exit 1 ;;
esac
case "$os" in
  linux|darwin) ;;
  *) echo "请在 Windows 上使用 install.ps1" >&2; exit 1 ;;
esac

if [ -z "$BASE" ]; then
  BASE="${SERVER%/}/api/runtime-nodes/agent-binaries"
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
url="$BASE/$os/$arch"
if [ "$VERSION" != "latest" ]; then
  url="$url?version=$VERSION"
fi
echo "下载 $url"
if command -v curl >/dev/null 2>&1; then
  curl --noproxy 'localhost,127.0.0.1,::1' -fsSL -H "Authorization: Bearer $TOKEN" "$url" -o "$tmp/zakura-agent"
else
  NO_PROXY="localhost,127.0.0.1,::1" no_proxy="localhost,127.0.0.1,::1" wget --header="Authorization: Bearer $TOKEN" -qO "$tmp/zakura-agent" "$url"
fi
chmod +x "$tmp/zakura-agent"

darwin_user=""
darwin_home=""
if [ "$os" = "darwin" ] && [ "$(id -u)" -eq 0 ] && [ -n "${SUDO_USER:-}" ] && [ "$SUDO_USER" != "root" ]; then
  if id "$SUDO_USER" >/dev/null 2>&1; then
    darwin_user="$SUDO_USER"
    darwin_home=$(dscl . -read "/Users/$darwin_user" NFSHomeDirectory 2>/dev/null | awk '{print $2}' || true)
    if [ -z "$darwin_home" ] || [ ! -d "$darwin_home" ]; then
      darwin_home="/Users/$darwin_user"
    fi
  fi
fi

bin=/usr/local/bin/zakura-agent
if [ "$(id -u)" -ne 0 ]; then
  mkdir -p "$HOME/.local/bin"
  bin="$HOME/.local/bin/zakura-agent"
elif [ -n "$darwin_user" ]; then
  mkdir -p /usr/local/libexec/zakura /usr/local/bin
  chown "$darwin_user" /usr/local/libexec/zakura
  bin=/usr/local/libexec/zakura/zakura-agent
fi
mkdir -p "$(dirname "$bin")"
staged="$(dirname "$bin")/.zakura-agent.new.$$"
cp "$tmp/zakura-agent" "$staged"
chmod 0755 "$staged"
if [ -n "$darwin_user" ]; then
  chown "$darwin_user" "$staged"
fi
# Atomic rename avoids overwriting a running Mach-O inode on Apple Silicon.
mv -f "$staged" "$bin"
if [ -n "$darwin_user" ]; then
  ln -sf "$bin" /usr/local/bin/zakura-agent
fi

if [ "$os" = "linux" ]; then
  unit="[Unit]
Description=Zakura Agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
ExecStart=$bin -server $SERVER -token $TOKEN -kind $KIND
Restart=always
RestartSec=3

[Install]
WantedBy=multi-user.target
"
  if [ "$(id -u)" -eq 0 ]; then
    echo "$unit" > /etc/systemd/system/zakura-agent.service
    systemctl daemon-reload
    systemctl enable --now zakura-agent
  else
    mkdir -p "$HOME/.config/systemd/user"
    echo "$unit" > "$HOME/.config/systemd/user/zakura-agent.service"
    systemctl --user daemon-reload
    systemctl --user enable --now zakura-agent
  fi
  echo "已安装 systemd 服务 zakura-agent"
else
  label=dev.zakura.agent
  target_home="${HOME:-/var/root}"
  user_block=""
  log_dir="/Library/Logs"
  if [ "$(id -u)" -ne 0 ]; then
    target_home="$HOME"
    log_dir="$HOME/Library/Logs"
    mkdir -p "$log_dir"
  elif [ -n "$darwin_user" ]; then
    target_home="$darwin_home"
    user_block="  <key>UserName</key><string>$darwin_user</string>
"
    log_dir="$darwin_home/Library/Logs"
    mkdir -p "$log_dir"
    chown "$darwin_user" "$log_dir"
  else
    mkdir -p "$log_dir"
  fi
  agent_path="$target_home/.local/bin:$target_home/.orbstack/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/Applications/OrbStack.app/Contents/MacOS/xbin:/Applications/Docker.app/Contents/Resources/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  log_file="$log_dir/zakura-agent.log"
  plist="<?xml version=\"1.0\" encoding=\"UTF-8\"?>
<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">
<plist version=\"1.0\"><dict>
  <key>Label</key><string>$label</string>
${user_block}  <key>ProgramArguments</key>
  <array>
    <string>$bin</string>
    <string>-server</string><string>$SERVER</string>
    <string>-token</string><string>$TOKEN</string>
    <string>-kind</string><string>$KIND</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key><string>$target_home</string>
    <key>PATH</key><string>$agent_path</string>
    <key>NO_PROXY</key><string>localhost,127.0.0.1,::1</string>
    <key>no_proxy</key><string>localhost,127.0.0.1,::1</string>
  </dict>
  <key>StandardOutPath</key><string>$log_file</string>
  <key>StandardErrorPath</key><string>$log_file</string>
  <key>ThrottleInterval</key><integer>3</integer>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
</dict></plist>
"
  bootout_and_wait() {
    svc_domain="$1"
    svc_plist="$2"
    launchctl bootout "$svc_domain/$label" 2>/dev/null || launchctl bootout "$svc_domain" "$svc_plist" 2>/dev/null || true
    tries=0
    while launchctl print "$svc_domain/$label" >/dev/null 2>&1 && [ "$tries" -lt 25 ]; do
      sleep 0.2
      tries=$((tries + 1))
    done
  }
  if [ "$(id -u)" -eq 0 ]; then
    plist_path="/Library/LaunchDaemons/$label.plist"
    if [ -n "${SUDO_UID:-}" ]; then
      bootout_and_wait "gui/$SUDO_UID" "$target_home/Library/LaunchAgents/$label.plist"
    fi
    bootout_and_wait "system" "$plist_path"
    printf '%s' "$plist" > "$plist_path"
    chown root:wheel "$plist_path"
    chmod 0644 "$plist_path"
    launchctl bootstrap system "$plist_path"
    launchctl enable "system/$label" 2>/dev/null || true
    launchctl kickstart -k "system/$label" 2>/dev/null || true
  else
    mkdir -p "$HOME/Library/LaunchAgents"
    plist_path="$HOME/Library/LaunchAgents/$label.plist"
    gui_domain="gui/$(id -u)"
    bootout_and_wait "$gui_domain" "$plist_path"
    printf '%s' "$plist" > "$plist_path"
    chmod 0644 "$plist_path"
    launchctl bootstrap "$gui_domain" "$plist_path"
    launchctl enable "$gui_domain/$label" 2>/dev/null || true
    launchctl kickstart -k "$gui_domain/$label" 2>/dev/null || true
  fi
  echo "已安装 launchd ${label} (日志: ${log_file})"
fi
