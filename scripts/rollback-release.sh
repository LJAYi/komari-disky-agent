#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: $0 --backup PATH [--install-dir PATH] [--service NAME]" >&2
  exit 2
}

BACKUP=""
INSTALL_DIR=/opt/komari-disky-agent
SERVICE=komari-disky-agent.service
while [[ $# -gt 0 ]]; do
  case "$1" in
    --backup) BACKUP="${2:?missing backup path}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:?missing install directory}"; shift 2 ;;
    --service) SERVICE="${2:?missing service name}"; shift 2 ;;
    *) usage ;;
  esac
done

[[ $(id -u) -eq 0 ]] || { echo "must run as root" >&2; exit 1; }
[[ -n "$BACKUP" && -f "$BACKUP" ]] || { echo "valid --backup is required" >&2; exit 2; }
case "$BACKUP" in
  "$INSTALL_DIR"/komari-disky-agent.rollback-*) ;;
  *) echo "backup must be a deploy-release.sh rollback file in $INSTALL_DIR" >&2; exit 2 ;;
esac

BINARY="$INSTALL_DIR/komari-disky-agent"
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
if [[ -f "$BINARY" ]]; then
  cp --preserve=mode,ownership,timestamps "$BINARY" "$BINARY.failed-$STAMP"
fi
install -m 0755 "$BACKUP" "$BINARY.next"
mv -f "$BINARY.next" "$BINARY"
systemctl restart "$SERVICE"
for _ in $(seq 1 30); do
  if systemctl is-active --quiet "$SERVICE"; then
    break
  fi
  sleep 1
done
systemctl is-active --quiet "$SERVICE"
"$BINARY" version
