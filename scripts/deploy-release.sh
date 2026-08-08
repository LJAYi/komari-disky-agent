#!/usr/bin/env bash
set -euo pipefail

usage() {
  echo "Usage: $0 VERSION [--config PATH] [--install-dir PATH] [--service NAME]" >&2
  exit 2
}

[[ $# -ge 1 ]] || usage
VERSION="$1"
shift
CONFIG=/opt/komari-disky-agent/config.json
INSTALL_DIR=/opt/komari-disky-agent
SERVICE=komari-disky-agent.service
REPOSITORY=LJAYi/komari-disky-agent

while [[ $# -gt 0 ]]; do
  case "$1" in
    --config) CONFIG="${2:?missing config path}"; shift 2 ;;
    --install-dir) INSTALL_DIR="${2:?missing install directory}"; shift 2 ;;
    --service) SERVICE="${2:?missing service name}"; shift 2 ;;
    *) usage ;;
  esac
done

[[ $(id -u) -eq 0 ]] || { echo "must run as root" >&2; exit 1; }
[[ "$VERSION" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]{0,127}$ ]] || { echo "invalid version" >&2; exit 2; }
[[ -f "$CONFIG" ]] || { echo "config not found: $CONFIG" >&2; exit 1; }
command -v curl >/dev/null
command -v sha256sum >/dev/null
command -v systemctl >/dev/null

case "$(uname -m)" in
  x86_64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  loongarch64|loong64) ARCH=loong64 ;;
  i386|i686) ARCH=386 ;;
  armv7l|armv6l) ARCH=arm ;;
  *) echo "unsupported architecture: $(uname -m)" >&2; exit 1 ;;
esac

ASSET="komari-disky-agent-linux-${ARCH}"
BASE_URL="https://github.com/${REPOSITORY}/releases/download/${VERSION}"
TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT

curl --fail --location --retry 3 --proto '=https' --tlsv1.2 -o "$TMP_DIR/$ASSET" "$BASE_URL/$ASSET"
curl --fail --location --retry 3 --proto '=https' --tlsv1.2 -o "$TMP_DIR/SHA256SUMS" "$BASE_URL/SHA256SUMS"
EXPECTED=$(awk -v asset="$ASSET" '$2 == asset || $2 == "*" asset {print $1}' "$TMP_DIR/SHA256SUMS")
[[ "$EXPECTED" =~ ^[0-9a-fA-F]{64}$ ]] || { echo "release checksum is missing for $ASSET" >&2; exit 1; }
ACTUAL=$(sha256sum "$TMP_DIR/$ASSET" | awk '{print $1}')
[[ "$ACTUAL" == "$EXPECTED" ]] || { echo "checksum mismatch for $ASSET" >&2; exit 1; }
chmod 0755 "$TMP_DIR/$ASSET"

REPORTED_VERSION=$("$TMP_DIR/$ASSET" version | awk '$1 == "version:" {print $2}')
[[ "$REPORTED_VERSION" == "$VERSION" ]] || {
  echo "binary reports version $REPORTED_VERSION, expected $VERSION" >&2
  exit 1
}
"$TMP_DIR/$ASSET" capabilities --config "$CONFIG" >/dev/null

install -d -m 0755 "$INSTALL_DIR"
BINARY="$INSTALL_DIR/komari-disky-agent"
STAMP=$(date -u +%Y%m%dT%H%M%SZ)
BACKUP=""
if [[ -f "$BINARY" ]]; then
  BACKUP="$BINARY.rollback-$STAMP"
  cp --preserve=mode,ownership,timestamps "$BINARY" "$BACKUP"
fi
install -m 0755 "$TMP_DIR/$ASSET" "$BINARY.next"
mv -f "$BINARY.next" "$BINARY"

rollback() {
  local status=$?
  if [[ $status -ne 0 && -n "$BACKUP" && -f "$BACKUP" ]]; then
    echo "deployment failed; restoring $BACKUP" >&2
    cp --preserve=mode,ownership,timestamps "$BACKUP" "$BINARY.next"
    mv -f "$BINARY.next" "$BINARY"
    systemctl restart "$SERVICE" || true
  elif [[ $status -ne 0 ]]; then
    echo "deployment failed; removing the newly installed binary" >&2
    rm -f "$BINARY" "$BINARY.next"
  fi
  exit "$status"
}
trap rollback ERR

systemctl restart "$SERVICE"
for _ in $(seq 1 30); do
  if systemctl is-active --quiet "$SERVICE"; then
    break
  fi
  sleep 1
done
systemctl is-active --quiet "$SERVICE"
sleep 3
systemctl is-active --quiet "$SERVICE"
INSTALLED_VERSION=$("$BINARY" version | awk '$1 == "version:" {print $2}')
[[ "$INSTALLED_VERSION" == "$VERSION" ]]
trap - ERR

echo "deployed $VERSION to $BINARY"
if [[ -n "$BACKUP" ]]; then
  echo "rollback backup: $BACKUP"
fi
