#!/bin/sh
# Docker drops all capabilities. Keep the normal _apt sandbox on capable hosts.
# Only the downloader inside this container changes identity policy. APT still
# verifies signed repositories. Never use a shared workspace for package state.
set -eu
config=/etc/apt/apt.conf.d/99zakura-capless
if [ "$(id -u)" = 0 ] && grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status; then
  # Debian images leave archives/partial owned by _apt with mode 0700.
  # Recreate the empty directory as root without granting CHOWN or DAC_OVERRIDE.
  partial=/var/cache/apt/archives/partial
  if [ -d "$partial" ] && [ ! -w "$partial" ]; then
    rmdir "$partial"
  fi
  install -d -m 0700 "$partial"
  # man-db's optional post-install indexer also requires setuid.
  rm -f /var/lib/man-db/auto-update
  printf '%s\n' 'APT::Sandbox::User "root";' >"$config"
else
  rm -f "$config"
fi
