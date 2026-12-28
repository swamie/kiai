#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
command -v go >/dev/null || export PATH="$HOME/.local/godeb/usr/lib/go-1.26/bin:$PATH"
export CGO_ENABLED=0
mkdir -p dist

build() {
  GOOS=$1 GOARCH=$2 go build -trimpath -ldflags "-s -w ${4:-}" -o "dist/$3" .
}

build windows amd64 Kiai.exe "-H windowsgui"
build linux amd64 kiai-linux
build darwin arm64 Kiai-mac-arm64
build darwin amd64 Kiai-mac-intel
ls -lh dist
