#!/usr/bin/env bash
set -euo pipefail

: "${VERSION:?VERSION is required}"
: "${GOOS:?GOOS is required}"
: "${GOARCH:?GOARCH is required}"

if [[ ! "${VERSION}" =~ ^[0-9A-Za-z][0-9A-Za-z._+-]{0,127}$ ]]; then
  echo "VERSION contains unsupported characters: ${VERSION}" >&2
  exit 2
fi

OUTPUT="${OUTPUT:-komari-disky-agent-${GOOS}-${GOARCH}}"
if [[ "${GOOS}" == "windows" && "${OUTPUT}" != *.exe ]]; then
  OUTPUT="${OUTPUT}.exe"
fi

export CGO_ENABLED=0
export GOOS GOARCH

go build \
  -mod=readonly \
  -trimpath \
  -buildvcs=false \
  -ldflags="-s -w -buildid= -X github.com/komari-monitor/komari-agent/update.CurrentVersion=${VERSION}" \
  -o "${OUTPUT}" \
  ./

echo "Built ${OUTPUT} (${GOOS}/${GOARCH}, version ${VERSION})"
