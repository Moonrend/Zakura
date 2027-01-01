#!/usr/bin/env bash
# Zakura workspace PID1 — prebaked image (languages + optional display/browser).
# Host workspace is bind-mounted at /workspace (shared with agent fs_* tools).
set -u
/usr/local/bin/zakura-configure-apt

export DEBIAN_FRONTEND=noninteractive
export DISPLAY="${DISPLAY:-:99}"
export DBUS_SESSION_BUS_ADDRESS="unix:path=/tmp/zakura-display/session-bus"
export GTK_MODULES="${GTK_MODULES:-atk-bridge}"
export NO_AT_BRIDGE=0
export QT_LINUX_ACCESSIBILITY_ALWAYS_ON=1
export PATH="/usr/local/node/bin:${PATH:-/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin}"

cd /workspace 2>/dev/null || { mkdir -p /workspace; cd /workspace; }
mkdir -p /workspace/.cache/npm /workspace/.cache/pip

W="${ZAKURA_DESKTOP_WIDTH:-1280}"
H="${ZAKURA_DESKTOP_HEIGHT:-720}"
BROWSER="${ZAKURA_ENABLE_BROWSER:-0}"
COMPUTER="${ZAKURA_ENABLE_COMPUTER:-0}"

# Seeing the browser in the console requires noVNC (desktop stack).
if [ "$BROWSER" = "1" ] || [ "$BROWSER" = "true" ]; then
  COMPUTER=1
fi

mkdir -p /tmp/zakura-display /var/log/zakura /tmp/zakura-chrome /tmp/.X11-unix /var/lib/zakura-features
chmod 1777 /tmp/.X11-unix 2>/dev/null || true
rm -f /var/lib/zakura-features/.shell-ready /var/lib/zakura-features/.display-ready /var/lib/zakura-features/.display-error /var/lib/zakura-features/.ready

log() { echo "[$(date -Iseconds)] $*" >>/var/log/zakura/workspace.log; }

find_browser() {
  for b in chromium chromium-browser google-chrome-stable google-chrome; do
    bin=$(command -v "$b" 2>/dev/null || true)
    [ -n "$bin" ] || continue
    if head -c 200 "$bin" 2>/dev/null | grep -qi snap; then continue; fi
    [ -x "$bin" ] && { echo "$bin"; return 0; }
  done
  for candidate in /usr/lib/chromium/chromium /usr/bin/chromium; do
    [ -x "$candidate" ] && { echo "$candidate"; return 0; }
  done
  return 1
}

start_chrome() {
  local bin
  bin=$(find_browser) || {
    log "ERROR: no chromium binary"
    echo "ERROR: no usable Chromium binary" >/var/log/zakura/chrome.log
    return 1
  }
  pkill -f "remote-debugging-port=9222" >/dev/null 2>&1 || true
  sleep 0.3
  rm -rf /tmp/zakura-chrome/Singleton* /tmp/zakura-chrome/Lock 2>/dev/null || true
  log "starting browser: $bin"
  # --test-type suppresses the "unsupported command-line flag" infobar that
  # --no-sandbox shows on every page (ChromeDriver passes it for the same reason).
  "$bin" --no-sandbox --test-type --disable-dev-shm-usage --disable-gpu \
    --no-first-run --no-default-browser-check --force-renderer-accessibility \
    --disable-features=TranslateUI \
    --remote-debugging-address=127.0.0.1 --remote-debugging-port=9222 \
    --user-data-dir=/tmp/zakura-chrome \
    --window-size="${W},${H}" --window-position=0,0 \
    "about:blank" >>/var/log/zakura/chrome.log 2>&1 &
  local i
  for i in $(seq 1 40); do
    if curl -sf -m 1 http://127.0.0.1:9222/json/version >/dev/null 2>&1; then
      log "CDP ready"
      return 0
    fi
    sleep 0.5
  done
  log "WARN: CDP not ready after start"
  return 1
}

log "workspace ready cwd=$(pwd) python=$(command -v python3) node=$(command -v node)"

# Shell readiness: /workspace is mounted and the toolchain is usable. ACP / exec
# / shell jobs only need this — they never touch the browser — so signal it
# immediately instead of blocking on Chrome for the whole display stack.
touch /var/lib/zakura-features/.shell-ready
log "shell-ready"

needs_display=0
if [ "$BROWSER" = "1" ] || [ "$BROWSER" = "true" ] || [ "$COMPUTER" = "1" ] || [ "$COMPUTER" = "true" ]; then
  needs_display=1
fi

if [ "$needs_display" != "1" ]; then
  log "shell-only mode (languages available, no display)"
  touch /var/lib/zakura-features/.ready
  trap 'exit 0' TERM INT
  exec sleep infinity
fi

log "display mode browser=$BROWSER computer=$COMPUTER ${W}x${H}"

start_display() {
  ensure_vnc_auth || { log "ERROR: VNC credentials unavailable"; return 1; }
  rm -f /tmp/.X99-lock /tmp/.X11-unix/X99 2>/dev/null || true
  # The X server tracks damage directly. ContinuousUpdates lets noVNC receive
  # changes without a new control-plane round trip per framebuffer update.
  Xtigervnc :99 -geometry "${W}x${H}" -depth 24 -ac -nolisten tcp -noreset \
    -localhost -UseIPv6=0 -rfbport 5900 -SecurityTypes VncAuth -PasswordFile "$VNC_AUTH_FILE" \
    -AlwaysShared -AcceptSetDesktopSize=0 -FrameRate 40 >>/var/log/zakura/tigervnc.log 2>&1 &
  for i in $(seq 1 80); do
    if DISPLAY=:99 xdotool getdisplaygeometry >/dev/null 2>&1; then return 0; fi
    sleep 0.1
  done
  log "ERROR: Xtigervnc not ready on DISPLAY=:99"
  return 1
}

VNC_PASS_FILE="/tmp/zakura-display/vnc.pass"
VNC_AUTH_FILE="/tmp/zakura-display/vnc.auth"

ensure_vnc_auth() {
  mkdir -p /tmp/zakura-display
  chmod 700 /tmp/zakura-display 2>/dev/null || true
  if [ ! -s "$VNC_PASS_FILE" ] || [ ! -s "$VNC_AUTH_FILE" ]; then
    local pw
    pw=$(tr -dc 'A-Za-z0-9' </dev/urandom | head -c 8)
    (
      umask 077
      [ "${#pw}" -eq 8 ] && printf '%s' "$pw" >"$VNC_PASS_FILE" &&
        printf '%s\n' "$pw" | tigervncpasswd -f >"$VNC_AUTH_FILE"
    ) || return 1
    chmod 600 "$VNC_PASS_FILE" "$VNC_AUTH_FILE" || return 1
  fi
}

session_bus_ready() {
  dbus-send --session --dest=org.freedesktop.DBus --print-reply --reply-timeout=1000 \
    /org/freedesktop/DBus org.freedesktop.DBus.GetId >/dev/null 2>&1
}

start_accessibility() {
  # A fixed socket lets docker exec / shell-launched GUI apps join PID1's bus.
  # dbus-run-session around Chrome alone would create an isolated desktop tree.
  if ! session_bus_ready; then
    mkdir -p /tmp/zakura-display
    chmod 700 /tmp/zakura-display 2>/dev/null || true
    rm -f /tmp/zakura-display/session-bus
    dbus-daemon --session --nofork --nopidfile --address="$DBUS_SESSION_BUS_ADDRESS" \
      >>/var/log/zakura/a11y.log 2>&1 &
    local i
    for i in $(seq 1 30); do
      session_bus_ready && break
      sleep 0.1
    done
  fi
  if ! session_bus_ready; then
    log "WARN: desktop D-Bus session unavailable; accessibility snapshots will fail (screenshots still supported)"
    return 1
  fi
  # Activate the AT-SPI bus and tell GTK/Qt that assistive technology is present.
  local property
  for property in IsEnabled ScreenReaderEnabled; do
    dbus-send --session --dest=org.a11y.Bus --print-reply --reply-timeout=2000 \
      /org/a11y/bus org.freedesktop.DBus.Properties.Set \
      string:org.a11y.Status "string:$property" variant:boolean:true >>/var/log/zakura/a11y.log 2>&1 || true
  done
  if ! zakura-desktop-a11y probe >>/var/log/zakura/a11y.log 2>&1; then
    log "WARN: AT-SPI unavailable; check a11y.log and workspace image dependencies"
    return 1
  fi
  log "desktop accessibility bus ready"
}

update_display_readiness() {
  local ready=1
  DISPLAY=:99 xdotool getdisplaygeometry >/dev/null 2>&1 || ready=0
  if [ "$COMPUTER" = "1" ] || [ "$COMPUTER" = "true" ]; then
    timeout 1 bash -c 'exec 3<>/dev/tcp/127.0.0.1/5900; IFS= read -r -n 12 banner <&3; [[ "$banner" == RFB* ]]' 2>/dev/null || ready=0
  fi
  if [ "$BROWSER" = "1" ] || [ "$BROWSER" = "true" ]; then
    curl -sf -m 1 http://127.0.0.1:9222/json/version >/dev/null 2>&1 || ready=0
  fi
  if [ "$ready" = 1 ]; then
    [ -f /var/lib/zakura-features/.display-ready ] || log "display-ready"
    touch /var/lib/zakura-features/.display-ready /var/lib/zakura-features/.ready
    rm -f /var/lib/zakura-features/.display-error
  else
    rm -f /var/lib/zakura-features/.display-ready /var/lib/zakura-features/.ready
    echo 'Display not ready: check Xtigervnc :99/:5900 and Chrome :9222 logs in /var/log/zakura.' >/var/lib/zakura-features/.display-error
  fi
}

start_display || true
start_accessibility || true

ensure_desktop() {
  local app
  for app in openbox xfsettingsd xfdesktop xfce4-panel; do
    if ! pgrep -x "$app" >/dev/null; then
      "$app" >>"/var/log/zakura/$app.log" 2>&1 &
    fi
  done
}

mkdir -p "$HOME/Desktop"
ln -sT /workspace "$HOME/Desktop/Workspace" 2>/dev/null || true
ensure_desktop
sleep 0.5

if [ "$COMPUTER" = "1" ] || [ "$COMPUTER" = "true" ]; then
  # Desktop access flows through the authenticated control-plane WebSocket proxy
  # (socat -> 127.0.0.1:5900). Keep standalone websockify disabled by default.
  if [ "${ZAKURA_ENABLE_LOCAL_NOVNC:-0}" = "1" ] && [ -d /usr/share/novnc ]; then
    websockify --web /usr/share/novnc 127.0.0.1:6080 127.0.0.1:5900 >>/var/log/zakura/novnc.log 2>&1 &
    log "noVNC enabled on 127.0.0.1:6080"
  fi
fi

if [ "$BROWSER" = "1" ] || [ "$BROWSER" = "true" ]; then
  start_chrome || true
fi

# Shell remains available for diagnosis if display startup failed. Do not claim
# the computer is ready solely because PID1 or the X11 socket exists.
update_display_readiness

(
  while true; do
    sleep 5
    if ! pgrep -x Xtigervnc >/dev/null; then
      log "Xtigervnc down — restarting display"
      start_display || true
    fi
    if ! DISPLAY=:99 xdotool getdisplaygeometry >/dev/null 2>&1; then
      update_display_readiness
      continue
    fi
    if ! session_bus_ready; then
      log "desktop D-Bus session down — restarting; GUI apps may need restarting to register again"
      start_accessibility || true
    fi
    ensure_desktop
    if [ "$BROWSER" = "1" ] || [ "$BROWSER" = "true" ]; then
      if ! curl -sf -m 1 http://127.0.0.1:9222/json/version >/dev/null 2>&1; then
        log "CDP down — restarting chrome"
        start_chrome || true
      fi
    fi
    update_display_readiness
  done
) &

trap 'exit 0' TERM INT
sleep infinity &
wait $!
