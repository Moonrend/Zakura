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
install_lock=''
trap 'rm -rf "$tmp"; if [ -n "$pending_token" ]; then rm -f "$pending_token"; fi; if [ -n "$install_lock" ]; then rmdir "$install_lock"; fi' EXIT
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
old_config=$config_dir
instance=${ZAKURA_INSTALL_INSTANCE:-}
printf '节点 %s · %s\n控制面 %s\n连接地址 %s\n' "${ZAKURA_INSTALL_NODE:-}" "$KIND" "${ZAKURA_INSTALL_CONTROL:-}" "$SERVER"
if [ "$os" = darwin ]; then
  [ "$(id -u)" -ne 0 ] || fail '请在 Mac 登录用户的终端中执行，不要使用 sudo。'
  export PATH="$PATH:$HOME/.local/bin:$HOME/.orbstack/bin:/opt/homebrew/bin:/usr/local/bin:/Applications/OrbStack.app/Contents/MacOS/xbin:/Applications/Docker.app/Contents/Resources/bin"
  echo '将在当前用户下注册登录启动项。若 macOS 提示允许后台运行，请选择允许。'
  if [ "$KIND" = server ]; then
    while ! docker info >/dev/null 2>&1; do
      echo '请启动 Docker Desktop 或 OrbStack，按应用提示完成首次授权，并确认 docker info 可用。' >&2
      [ -t 2 ] || fail 'Docker 不可用，完成授权后请重新运行安装命令。'
      printf '按回车重新检查，输入 d 打开 Docker Desktop，o 打开 OrbStack，q 退出：' >&2
      IFS= read -r answer </dev/tty || exit 1
      case "$answer" in d) open -a Docker || true ;; o) open -a OrbStack || true ;; q) exit 1 ;; esac
    done
  fi
fi
case "$TOKEN" in
  ins_*)
    mkdir -p -m 0711 "$old_config"
    chmod 0700 "$tmp/zakura-agent"
    if [ "$KIND" = computer ]; then
      mkdir "$old_config/.computer-install" || fail '直连安装正在进行，请稍后重试。'
      install_lock="$old_config/.computer-install"
    fi
    "$tmp/zakura-agent" -install-plan "$old_config" -node-id "$ZAKURA_INSTALL_NODE" -control "$ZAKURA_INSTALL_CONTROL" -server "$SERVER" -kind "$KIND" > "$tmp/plan"
    IFS= read -r instance < "$tmp/plan" || fail '无法识别安装目标，请更新服务器上的 Agent 安装包。'
    [ "$instance" = "$ZAKURA_INSTALL_INSTANCE" ] || [ "$instance" = "$ZAKURA_NODE_INSTANCE" ] || fail '安装目标不匹配'
    ;;
esac
service=zakura-agent
label=dev.zakura.agent
legacy_data=0
legacy_service=''
legacy_sudo=''
# ZAKURA_AGENT_LEGACY_PROOF
if [ -n "$instance" ]; then
  case "$instance" in *[!a-z0-9.-]*) fail '无效的服务器标识' ;; esac
  service="zakura-agent-$instance"
  label="dev.zakura.agent.$instance"
  config_dir="$config_dir/$service"
fi
if [ -L "$config_dir" ]; then fail '安装目录不可信'; fi
mkdir -p -m 0711 "$config_dir"
token_file="$config_dir/agent.token"
device_dir="$config_dir/device"
if [ -f "$config_dir/legacy-data" ]; then legacy_data=1; fi
match_legacy() {
  [ -n "${ZAKURA_LEGACY_PROOF:-}" ] && [ -f "$1" ] && [ ! -L "$1" ] || return 1
  grep -Fq "$2" "$1" || return 1
  {
    cat "$1"
    if grep -Fq "$old_config/device" "$1" && [ -f "$old_config/device/identity.json" ]; then cat "$old_config/device/identity.json"; fi
    if grep -Fq "$old_config/agent.token" "$1" && [ -f "$old_config/agent.token" ]; then cat "$old_config/agent.token"; fi
  } | "$tmp/zakura-agent" -match-legacy "$ZAKURA_LEGACY_PROOF" -node-id "$ZAKURA_INSTALL_NODE" -control "$ZAKURA_INSTALL_CONTROL" -server "$SERVER" -kind "$KIND"
}
case "$TOKEN" in
  ins_*)
    [ -n "$instance" ] || fail '缺少服务器标识'
    [ ! -e "$token_file" ] && [ ! -L "$token_file" ] || fail '已有手动安装，未修改设备身份'
    old_bin=/usr/local/bin/zakura-agent
    if [ "$(id -u)" -ne 0 ]; then old_bin="$HOME/.local/bin/zakura-agent"; fi
    case "$os:$(id -u)" in
      linux:0) old_unit=/etc/systemd/system/zakura-agent.service ;;
      linux:*) old_unit="$HOME/.config/systemd/user/zakura-agent.service" ;;
      darwin:0) old_unit=/Library/LaunchDaemons/dev.zakura.agent.plist ;;
      darwin:*) old_unit="$HOME/Library/LaunchAgents/dev.zakura.agent.plist" ;;
    esac
    if match_legacy "$old_unit" "$old_bin"; then
      legacy_service=$old_unit
    elif [ "$os" = darwin ] && [ "$(id -u)" -ne 0 ] && match_legacy /Library/LaunchDaemons/dev.zakura.agent.plist /usr/local/libexec/zakura/zakura-agent; then
      # Older sudo installations ran a LaunchDaemon as the login user.
      legacy_service=/Library/LaunchDaemons/dev.zakura.agent.plist
      old_bin=/usr/local/libexec/zakura/zakura-agent
      legacy_sudo=sudo
      sudo -v
    fi
    mkdir -p -m 0700 "$device_dir"
    printf '%s\n' "$TOKEN" | "$tmp/zakura-agent" -prepare-device "$device_dir" -node-id "$ZAKURA_INSTALL_NODE" -control "$ZAKURA_INSTALL_CONTROL" -server "$SERVER" -kind "$KIND"
    if [ -n "$legacy_service" ]; then
      legacy_data=1
      : > "$config_dir/legacy-data"
    fi
    token_file='' ;;
  *)
    [ ! -e "$device_dir" ] && [ ! -L "$device_dir" ] || fail '已有自动安装，未修改设备身份'
    device_dir=''
    if [ -e "$token_file" ]; then
      [ ! -L "$token_file" ] && [ "$(cat "$token_file")" = "$TOKEN" ] || fail '已有其他设备身份'
    fi ;;
esac

# ZAKURA_AGENT_MESH_SETUP

bin="/usr/local/bin/$service"
if [ "$(id -u)" -ne 0 ]; then
  bin="$HOME/.local/bin/$service"
fi
menu=0
previous_cli=''
keep_alive='<true/>'
if [ "$os" = darwin ] && [ "$KIND" = computer ] && [ -n "$device_dir" ]; then
  # Keep each bundle at a stable path through upgrades. The executable inside
  # the app owns both the Hub session and the macOS permission requests.
  menu=1
  keep_alive='<dict><key>SuccessfulExit</key><false/></dict>'
  app="$HOME/Applications/Zakura/$service/Zakura Runner.app"
  bin="$app/Contents/MacOS/Zakura Runner"
  for folder in "$HOME/Applications/Zakura" "$HOME/Applications/Zakura/$service"; do
    [ ! -L "$folder" ] || fail '应用目录不可信'
    mkdir -p "$folder"
  done
  "$tmp/zakura-agent" -install-mac-app "$app"
  # A completed desktop choice survives an in-place upgrade. Leave any
  # unfinished request in place so a restart can still resume the guide.
  if [ ! -f "$device_dir/preferences.json" ]; then
    touch_setup=$(mktemp "$device_dir/.setup.XXXXXXXX")
    mv -f "$touch_setup" "$device_dir/show-setup"
    echo '请在 Zakura Runner 窗口中设置桌面控制。跳过授权也能使用文件和终端。'
  fi
else
  mkdir -p "$(dirname "$bin")"
  staged=$(mktemp "$(dirname "$bin")/.zakura-agent.new.XXXXXXXX")
  cp "$tmp/zakura-agent" "$staged"
  chmod 0755 "$staged"
  mv -f "$staged" "$bin"
fi

# Only the agent account reads this file. Unit files and launchd plists hold paths.
if [ -n "$token_file" ] && [ ! -e "$token_file" ]; then
  pending_token=$(mktemp "$config_dir/.agent-token.XXXXXXXX")
  printf '%s' "$TOKEN" > "$pending_token"
  chmod 0600 "$pending_token"
  mv -f "$pending_token" "$token_file"
  pending_token=''
fi
unset TOKEN

if [ "$os" = "linux" ]; then
  systemd_value() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g; s/%/%%/g'; }
  target=multi-user.target
  if [ "$(id -u)" -ne 0 ]; then target=default.target; fi
  unit="[Unit]
Description=Zakura Agent $KIND $instance $(systemd_value "$SERVER")
After=network-online.target docker.service
Wants=network-online.target

[Service]
Type=simple
Environment=\"ZAKURA_AGENT_SERVER=$(systemd_value "$SERVER")\"
Environment=\"ZAKURA_AGENT_KIND=$KIND\"
Environment=\"ZAKURA_AGENT_INSTANCE=$instance\"
Environment=\"ZAKURA_AGENT_LEGACY_DATA=$legacy_data\"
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
    printf '%s' "$unit" > "/etc/systemd/system/$service.service"
    systemctl daemon-reload
    systemctl enable "$service.service"
    systemctl restart "$service.service"
  else
    mkdir -p "$HOME/.config/systemd/user"
    printf '%s' "$unit" > "$HOME/.config/systemd/user/$service.service"
    systemctl --user daemon-reload
    systemctl --user enable "$service.service"
    systemctl --user restart "$service.service"
  fi
  echo "已安装 systemd 服务 $service"
else
  xml_value() { printf '%s' "$1" | sed 's/\&/\&amp;/g; s/</\&lt;/g; s/>/\&gt;/g'; }
  target_home="$HOME"
  log_dir="$HOME/Library/Logs"
  mkdir -p "$log_dir"
  agent_path="$target_home/.local/bin:$target_home/.orbstack/bin:/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:/Applications/OrbStack.app/Contents/MacOS/xbin:/Applications/Docker.app/Contents/Resources/bin:/usr/bin:/bin:/usr/sbin:/sbin"
  log_file="$log_dir/$service.log"
  plist="<?xml version=\"1.0\" encoding=\"UTF-8\"?>
<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">
<plist version=\"1.0\"><dict>
  <key>Label</key><string>$label</string>
  <key>ProgramArguments</key>
  <array>
    <string>$(xml_value "$bin")</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>ZAKURA_AGENT_SERVER</key><string>$(xml_value "$SERVER")</string>
    <key>ZAKURA_AGENT_KIND</key><string>$KIND</string>
    <key>ZAKURA_AGENT_MENU</key><string>$menu</string>
    <key>ZAKURA_AGENT_INSTANCE</key><string>$instance</string>
    <key>ZAKURA_AGENT_LEGACY_DATA</key><string>$legacy_data</string>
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
  <key>KeepAlive</key>$keep_alive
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
  mkdir -p "$HOME/Library/LaunchAgents"
  plist_path="$HOME/Library/LaunchAgents/$label.plist"
  if [ "$menu" = 1 ] && [ -f "$plist_path" ] && [ ! -L "$plist_path" ] &&
      grep -Fq "<string>$(xml_value "$HOME/.local/bin/$service")</string>" "$plist_path" &&
      grep -Fq "<string>$(xml_value "$device_dir")</string>" "$plist_path" &&
      grep -Fq '<key>ZAKURA_AGENT_KIND</key><string>computer</string>' "$plist_path"; then
    previous_cli="$HOME/.local/bin/$service"
  fi
  gui_domain="gui/$(id -u)"
  bootout_and_wait "$gui_domain" "$plist_path"
  printf '%s' "$plist" > "$plist_path"
  chmod 0644 "$plist_path"
  launchctl enable "$gui_domain/$label" 2>/dev/null || true
  until launchctl bootstrap "$gui_domain" "$plist_path"; do
    echo '请在系统设置 → 通用 → 登录项与扩展中允许 Zakura 后台运行。' >&2
    [ -t 2 ] || exit 1
    printf '按回车重试，输入 s 打开设置，q 退出：' >&2
    IFS= read -r answer </dev/tty || exit 1
    case "$answer" in s) open 'x-apple.systempreferences:com.apple.LoginItems-Settings.extension' || true ;; q) exit 1 ;; esac
    launchctl enable "$gui_domain/$label" 2>/dev/null || true
  done
  # RunAtLoad starts the Agent. A kickstart here can interrupt the TCC prompt.
  echo "已安装 launchd ${label} (日志: ${log_file})"
fi

# Never retire another service on a failed or unconfirmed enrollment.
if [ -s "$tmp/plan" ] && { [ "$os" = darwin ] && [ -t 2 ] || [ -n "$legacy_service" ] || [ -n "$previous_cli" ] || [ -n "$(sed -n '2p' "$tmp/plan")" ]; }; then
  echo '正在验证新设备连接…'
  tries=0
  until "$bin" -check-device "$device_dir" -node-id "$ZAKURA_INSTALL_NODE" -control "$ZAKURA_INSTALL_CONTROL" -server "$SERVER" -kind "$KIND"; do
    tries=$((tries + 1))
    if [ "$tries" -ge 12 ]; then
      echo '尚未连接，请检查节点地址、网络、安装授权和后台运行权限。已保留原服务。' >&2
      [ "$os" = darwin ] && [ -t 2 ] || exit 1
      printf '连接局域网时请按 macOS 提示允许本地网络访问。回车重试，s 打开本地网络设置，q 退出：' >&2
      IFS= read -r answer </dev/tty || exit 1
      case "$answer" in s) open 'x-apple.systempreferences:com.apple.preference.security?Privacy_LocalNetwork' || true ;; q) exit 1 ;; esac
      tries=0
    fi
    sleep 1
  done
  if [ "$KIND" = computer ]; then
    if [ -n "$previous_cli" ]; then rm -f "$previous_cli" "$previous_cli.bak"; fi
    while IFS= read -r previous; do
      [ "$previous" != "$instance" ] || continue
      case "$previous" in ''|*[!a-z0-9.-]*) fail '无效的旧服务标识' ;; esac
      prev_service="zakura-agent-$previous"
      prev_dir="$old_config/$prev_service"
      prev_bin="$(dirname "$bin")/$prev_service"
      if [ "$os" = linux ]; then
        scope=''
        prev_unit="/etc/systemd/system/$prev_service.service"
        if [ "$(id -u)" -ne 0 ]; then scope=--user; prev_unit="$HOME/.config/systemd/user/$prev_service.service"; fi
      else
        prev_unit="$HOME/Library/LaunchAgents/dev.zakura.agent.$previous.plist"
        prev_bin="$HOME/.local/bin/$prev_service"
        prev_app="$HOME/Applications/Zakura/$prev_service/Zakura Runner.app"
        if [ -f "$prev_unit" ] && grep -Fq "$prev_app/Contents/MacOS/Zakura Runner" "$prev_unit"; then
          prev_bin="$prev_app/Contents/MacOS/Zakura Runner"
        fi
      fi
      [ -f "$prev_unit" ] && [ ! -L "$prev_unit" ] && grep -Fq "$prev_dir/device" "$prev_unit" && grep -Fq "$prev_bin" "$prev_unit" || continue
      if [ "$os" = linux ]; then
        systemctl $scope disable --now "$prev_service.service"
      elif launchctl print "$gui_domain/dev.zakura.agent.$previous" >/dev/null 2>&1; then
        launchctl bootout "$gui_domain/dev.zakura.agent.$previous"
      fi
      if [ "$os" = darwin ] && [ "$prev_bin" = "$prev_app/Contents/MacOS/Zakura Runner" ]; then
        "$tmp/zakura-agent" -retire-mac-app "$prev_app"
        rm -f "$prev_dir/device/preferences.json" "$prev_dir/device/show-setup" "$prev_dir/device/show-settings"
        rmdir "$(dirname "$prev_app")" 2>/dev/null || true
      else
        rm -f "$prev_bin" "$prev_bin.bak"
      fi
      rm -f "$prev_unit" "$prev_dir/device/identity.json" "$prev_dir/device/desktop-status" "$prev_dir/device/desktop-request"
      if [ "$os" = linux ]; then systemctl $scope daemon-reload; fi
      echo "已移除原直连服务 $prev_service，工作区数据已保留。"
    done < "$tmp/plan"
  fi
fi

# Retire only a verified pre-coexistence installation, after the new manager
# accepted its replacement. Keep the workspace pool at its original path.
if [ -n "$legacy_service" ] && match_legacy "$legacy_service" "$old_bin"; then
  if [ "$os" = linux ]; then
    scope=''
    if [ "$(id -u)" -ne 0 ]; then scope=--user; fi
    systemctl $scope disable --now zakura-agent.service
  else
    scope=system
    if [ -z "$legacy_sudo" ] && [ "$(id -u)" -ne 0 ]; then scope="gui/$(id -u)"; fi
    if $legacy_sudo launchctl print "$scope/dev.zakura.agent" >/dev/null 2>&1; then
      $legacy_sudo launchctl bootout "$scope/dev.zakura.agent"
    fi
  fi
  if [ -n "$legacy_sudo" ] && [ "$(readlink /usr/local/bin/zakura-agent || true)" = "$old_bin" ]; then sudo rm -f /usr/local/bin/zakura-agent; fi
  $legacy_sudo rm -f "$legacy_service" "$old_bin" "$old_bin.bak"
  if [ "$os" = linux ]; then systemctl $scope daemon-reload; fi
  echo '已移除此设备的旧版服务，保留工作区数据。'
fi
