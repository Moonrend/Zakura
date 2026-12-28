#!/bin/sh
# zakura-agent 一键安装：Linux systemd / macOS launchd
set +x
set -eu

SERVER="${ZAKURA_AGENT_SERVER:-}"
unset TOKEN
TOKEN="${ZAKURA_AGENT_TOKEN:-}"
unset ZAKURA_AGENT_TOKEN
if [ "${ZAKURA_AGENT_TOKEN_STDIN:-}" = 1 ]; then IFS= read -r TOKEN; fi
KIND="${ZAKURA_AGENT_KIND:-computer}"
VERSION="${ZAKURA_AGENT_VERSION:-latest}"
BASE="${ZAKURA_AGENT_DOWNLOAD_BASE:-${SERVER%/}/api/runtime-nodes/agent-binaries}"
CA_FILE="${ZAKURA_AGENT_CA_FILE:-}"
CERT_FILE="${ZAKURA_AGENT_CERT_FILE:-}"
KEY_FILE="${ZAKURA_AGENT_KEY_FILE:-}"

fail() { printf '%s\n' "$1" >&2; exit 2; }
for endpoint in "$SERVER" "$BASE"; do
  case "$endpoint" in *[[:space:]]*) fail '需要 HTTPS 地址' ;; esac
  printf '%s\n' "$endpoint" | LC_ALL=C grep -Eq '^https://(\[[a-fA-F0-9:]+\]|[a-zA-Z0-9.-]+)(:[0-9]+)?(/[a-zA-Z0-9._~%/-]*)?$' || fail '需要 HTTPS 地址'
done
case "$TOKEN" in rnr_?*|ins_?*) ;; *) fail '需要节点令牌' ;; esac
case "$TOKEN" in *[!a-zA-Z0-9_-]*) fail '无效的节点令牌' ;; esac
case "$VERSION" in *[!a-zA-Z0-9._+-]*) fail '无效的版本' ;; esac
case "$KIND" in computer|server) ;; *) fail '无效的节点类型' ;; esac
case "$TOKEN" in
  ins_*)
    [ -z "$CA_FILE$CERT_FILE$KEY_FILE" ] || fail '检测到手动 TLS 配置，未修改已有身份'
    case "${ZAKURA_INSTALL_NODE:-}" in ''|*[!a-zA-Z0-9_-]*) fail '缺少有效的目标设备' ;; esac ;;
  rnr_*)
    [ -n "$CERT_FILE" ] && [ -n "$KEY_FILE" ] || fail '请从设备页重新获取一次性安装授权' ;;
esac
for path in "$CA_FILE" "$CERT_FILE" "$KEY_FILE"; do
  case "$path" in
    '') continue ;;
    *[[:cntrl:]]*) fail '无效的 TLS 文件路径' ;;
    /*) [ -f "$path" ] && [ -r "$path" ] || fail '无法读取 TLS 文件' ;;
    *) fail 'TLS 文件需要绝对路径' ;;
  esac
done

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

tmp=$(mktemp -d)
pending_token=''
trap 'rm -rf "$tmp"; if [ -n "$pending_token" ]; then rm -f "$pending_token"; fi' EXIT
url="${BASE%/}/$os/$arch"
if [ "$VERSION" != "latest" ]; then
  url="$url?version=$VERSION"
fi
# Public downloads use host trust, never a CA fetched during installation.
status=$(printf 'Authorization: Bearer %s\nX-Zakura-Node: %s\n' "$TOKEN" "${ZAKURA_INSTALL_NODE:-}" | curl -q -fgsS --proto '=https' --tlsv1.2 \
  --noproxy 'localhost,127.0.0.1,::1' --header @- --write-out '%{http_code}' --output "$tmp/zakura-agent" "$url")
[ "$status" = 200 ] && [ -s "$tmp/zakura-agent" ] || fail '下载代理失败；不允许重定向'

config_dir=/etc/zakura
if [ "$(id -u)" -ne 0 ]; then config_dir="$HOME/.config/zakura"; fi
mkdir -p -m 0711 "$config_dir"
token_file="$config_dir/agent.token"
device_dir="$config_dir/device"
case "$TOKEN" in
  ins_*)
    [ ! -e "$token_file" ] && [ ! -L "$token_file" ] || fail '已有手动安装，未修改设备身份'
    if [ "$os" = darwin ] && [ "$(id -u)" -ne 0 ] && [ -e /Library/LaunchDaemons/dev.zakura.agent.plist ]; then fail '已有系统服务，未修改设备身份'; fi
    if [ "$os" = darwin ] && [ "$(id -u)" -eq 0 ] && [ -n "${SUDO_USER:-}" ]; then fail '请以登录用户执行安装命令'; fi
    if [ ! -f "$device_dir/identity.json" ]; then
      case "$os:$(id -u)" in
        linux:0) service=/etc/systemd/system/zakura-agent.service ;;
        linux:*) service="$HOME/.config/systemd/user/zakura-agent.service" ;;
        darwin:0) service=/Library/LaunchDaemons/dev.zakura.agent.plist ;;
        darwin:*) service="$HOME/Library/LaunchAgents/dev.zakura.agent.plist" ;;
      esac
      [ ! -e "$service" ] || fail '已存在其他服务配置，未修改设备身份'
    fi
    mkdir -p -m 0700 "$device_dir"
    chmod 0700 "$tmp/zakura-agent"
    printf '%s\n' "$TOKEN" | "$tmp/zakura-agent" -prepare-device "$device_dir" -node-id "$ZAKURA_INSTALL_NODE" -control "$ZAKURA_INSTALL_CONTROL" -server "$SERVER" -kind "$KIND"
    token_file='' ;;
  *)
    [ ! -e "$device_dir" ] && [ ! -L "$device_dir" ] || fail '已有自动安装，未修改设备身份'
    device_dir=''
    if [ -e "$token_file" ]; then
      [ ! -L "$token_file" ] && [ "$(cat "$token_file")" = "$TOKEN" ] || fail '已有其他设备身份'
    fi ;;
esac

# ZAKURA_AGENT_MESH_SETUP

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
staged=$(mktemp "$(dirname "$bin")/.zakura-agent.new.XXXXXXXX")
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

# Only the agent account reads this file. Unit files and launchd plists hold paths.
if [ -n "$token_file" ] && [ ! -e "$token_file" ]; then
  pending_token=$(mktemp "$config_dir/.agent-token.XXXXXXXX")
  printf '%s' "$TOKEN" > "$pending_token"
  chmod 0600 "$pending_token"
  if [ -n "$darwin_user" ]; then chown "$darwin_user" "$pending_token"; fi
  mv -f "$pending_token" "$token_file"
  pending_token=''
fi
unset TOKEN

if [ "$os" = "linux" ]; then
  systemd_value() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g; s/%/%%/g'; }
  target=multi-user.target
  if [ "$(id -u)" -ne 0 ]; then target=default.target; fi
  unit="[Unit]
Description=Zakura Agent
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
Environment=\"ZAKURA_AGENT_SERVER=$(systemd_value "$SERVER")\"
Environment=\"ZAKURA_AGENT_KIND=$KIND\"
Environment=\"ZAKURA_AGENT_DEVICE_DIR=$(systemd_value "$device_dir")\"
Environment=\"ZAKURA_AGENT_TOKEN_FILE=$(systemd_value "$token_file")\"
Environment=\"ZAKURA_AGENT_CA_FILE=$(systemd_value "$CA_FILE")\"
Environment=\"ZAKURA_AGENT_CERT_FILE=$(systemd_value "$CERT_FILE")\"
Environment=\"ZAKURA_AGENT_KEY_FILE=$(systemd_value "$KEY_FILE")\"
ExecStart=\"$(systemd_value "$bin")\"
Restart=always
RestartSec=3

[Install]
WantedBy=$target
"
  if [ "$(id -u)" -eq 0 ]; then
    printf '%s' "$unit" > /etc/systemd/system/zakura-agent.service
    systemctl daemon-reload
    systemctl enable zakura-agent
    systemctl restart zakura-agent
  else
    mkdir -p "$HOME/.config/systemd/user"
    printf '%s' "$unit" > "$HOME/.config/systemd/user/zakura-agent.service"
    systemctl --user daemon-reload
    systemctl --user enable zakura-agent
    systemctl --user restart zakura-agent
  fi
  echo "已安装 systemd 服务 zakura-agent"
else
  xml_value() { printf '%s' "$1" | sed 's/\&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g'; }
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
    <string>$(xml_value "$bin")</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>ZAKURA_AGENT_SERVER</key><string>$(xml_value "$SERVER")</string>
    <key>ZAKURA_AGENT_KIND</key><string>$KIND</string>
    <key>ZAKURA_AGENT_DEVICE_DIR</key><string>$(xml_value "$device_dir")</string>
    <key>ZAKURA_AGENT_TOKEN_FILE</key><string>$(xml_value "$token_file")</string>
    <key>ZAKURA_AGENT_CA_FILE</key><string>$(xml_value "$CA_FILE")</string>
    <key>ZAKURA_AGENT_CERT_FILE</key><string>$(xml_value "$CERT_FILE")</string>
    <key>ZAKURA_AGENT_KEY_FILE</key><string>$(xml_value "$KEY_FILE")</string>
    <key>HOME</key><string>$(xml_value "$target_home")</string>
    <key>PATH</key><string>$(xml_value "$agent_path")</string>
    <key>NO_PROXY</key><string>localhost,127.0.0.1,::1</string>
    <key>no_proxy</key><string>localhost,127.0.0.1,::1</string>
  </dict>
  <key>StandardOutPath</key><string>$(xml_value "$log_file")</string>
  <key>StandardErrorPath</key><string>$(xml_value "$log_file")</string>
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
