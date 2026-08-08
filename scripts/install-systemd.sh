#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: $0 VERSION --config PATH [--install-dir PATH] [--service NAME]" >&2
  exit 2
}

[[ $# -ge 1 ]] || usage
VERSION="$1"
shift
CONFIG=""
INSTALL_DIR=/opt/komari-disky-agent
SERVICE=komari-disky-agent.service

while [[ $# -gt 0 ]]; do
  case "$1" in
    --config) CONFIG="${2:?missing config path}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:?missing install directory}"; shift 2 ;;
    --service) SERVICE="${2:?missing service name}"; shift 2 ;;
    *) usage ;;
  esac
done

[[ $(id -u) -eq 0 ]] || { echo "must run as root" >&2; exit 1; }
[[ $(uname -s) == Linux ]] || { echo "systemd installation is supported only on Linux" >&2; exit 1; }
[[ -n "$CONFIG" && -f "$CONFIG" ]] || { echo "valid --config is required" >&2; exit 2; }
[[ "$INSTALL_DIR" == /* && "$INSTALL_DIR" != *[[:space:]]* ]] || {
  echo "--install-dir must be an absolute path without whitespace" >&2
  exit 2
}
[[ "$CONFIG" == /* && "$CONFIG" != *[[:space:]]* ]] || {
  echo "--config must be an absolute path without whitespace" >&2
  exit 2
}
[[ "$SERVICE" =~ ^[A-Za-z0-9_.@-]+\.service$ ]] || { echo "invalid service name" >&2; exit 2; }
command -v systemctl >/dev/null
[[ -d /run/systemd/system ]] || { echo "systemd is not running" >&2; exit 1; }

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
REPO_ROOT=$(cd -- "$SCRIPT_DIR/.." && pwd)
TEMPLATE="$REPO_ROOT/deploy/komari-disky-agent.service"
DEPLOY="$SCRIPT_DIR/deploy-release.sh"
[[ -f "$TEMPLATE" && -x "$DEPLOY" ]] || { echo "release tooling is incomplete" >&2; exit 1; }

UNIT="/etc/systemd/system/$SERVICE"
TMP_DIR=$(mktemp -d)
UNIT_BACKUP=""
WAS_ENABLED=false
WAS_ACTIVE=false
COMMITTED=false

if systemctl is-enabled --quiet "$SERVICE" 2>/dev/null; then WAS_ENABLED=true; fi
if systemctl is-active --quiet "$SERVICE" 2>/dev/null; then WAS_ACTIVE=true; fi
if [[ -f "$UNIT" ]]; then
  UNIT_BACKUP="$TMP_DIR/$SERVICE.previous"
  cp --preserve=mode,ownership,timestamps "$UNIT" "$UNIT_BACKUP"
fi

rollback_unit() {
  local status=$?
  if [[ $status -ne 0 && "$COMMITTED" != true ]]; then
    echo "installation failed; restoring previous systemd state" >&2
    if [[ -n "$UNIT_BACKUP" ]]; then
      install -m 0644 "$UNIT_BACKUP" "$UNIT"
    else
      rm -f "$UNIT"
    fi
    systemctl daemon-reload || true
    if [[ "$WAS_ENABLED" == true ]]; then
      systemctl enable "$SERVICE" >/dev/null 2>&1 || true
    else
      systemctl disable "$SERVICE" >/dev/null 2>&1 || true
    fi
    if [[ "$WAS_ACTIVE" == true && -f "$INSTALL_DIR/komari-disky-agent" ]]; then
      systemctl restart "$SERVICE" || true
    fi
  fi
  rm -rf "$TMP_DIR"
  exit "$status"
}
trap rollback_unit EXIT

escape_sed_replacement() {
  printf '%s' "$1" | sed 's/[&|\\]/\\&/g'
}
INSTALL_DIR_REPLACEMENT=$(escape_sed_replacement "$INSTALL_DIR")
CONFIG_REPLACEMENT=$(escape_sed_replacement "$CONFIG")
sed \
  -e "s|@INSTALL_DIR@|$INSTALL_DIR_REPLACEMENT|g" \
  -e "s|@CONFIG_PATH@|$CONFIG_REPLACEMENT|g" \
  "$TEMPLATE" > "$TMP_DIR/$SERVICE"
grep -qF "ExecStart=$INSTALL_DIR/komari-disky-agent --config $CONFIG" "$TMP_DIR/$SERVICE"

install -d -m 0755 "$INSTALL_DIR"
chmod 0600 "$CONFIG"
install -m 0644 "$TMP_DIR/$SERVICE" "$UNIT.next"
mv -f "$UNIT.next" "$UNIT"
systemctl daemon-reload
systemctl enable "$SERVICE"

"$DEPLOY" "$VERSION" --config "$CONFIG" --install-dir "$INSTALL_DIR" --service "$SERVICE"
systemctl is-enabled --quiet "$SERVICE"
systemctl is-active --quiet "$SERVICE"

COMMITTED=true
echo "installed $VERSION as $SERVICE; reboot persistence and restart recovery are enabled"
