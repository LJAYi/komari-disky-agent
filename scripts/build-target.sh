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

COMMIT="${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)}"
BUILD_TIME="${BUILD_TIME:-$(git show -s --format=%cI HEAD 2>/dev/null || printf unknown)}"

go build \
  -mod=readonly \
  -trimpath \
  -buildvcs=false \
  -ldflags="-s -w -buildid= -X github.com/komari-monitor/komari-agent/update.CurrentVersion=${VERSION} -X github.com/komari-monitor/komari-agent/update.BuildCommit=${COMMIT} -X github.com/komari-monitor/komari-agent/update.BuildTime=${BUILD_TIME}" \
  -o "${OUTPUT}" \
  ./

echo "Built ${OUTPUT} (${GOOS}/${GOARCH}, version ${VERSION})"
