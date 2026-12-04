#!/usr/bin/env bash
# mcpb-package.sh VERSION: builds the Minion extension of the Claude desktop
# app, dist/mcpb/minion-claude-desktop-<version>.mcpb (docs/guides/claude-desktop.md):
# the minion binary for darwin/amd64, darwin/arm64 and windows/amd64 with the
# release flags (pure Go, any host), joined by scripts/mcpb into one bundle
# with the manifest of deploy/mcpb (a universal macOS binary). VERSION is the
# release tag (vX.Y.Z) or dev.
set -euo pipefail
v=${1:-dev}
cd "$(dirname "${BASH_SOURCE[0]}")/.."
mod=github.com/patrick-1984/ai-minion
commit=$(git rev-parse --short=12 HEAD 2>/dev/null || echo dev)
date=$(git log -1 --format=%cI 2>/dev/null || date -u +%Y-%m-%dT%H:%M:%SZ)
flags="-s -w -X $mod/internal/version.Version=$v -X $mod/internal/version.Commit=$commit -X $mod/internal/version.Date=$date"
work=dist/mcpb/bin
rm -rf dist/mcpb; mkdir -p "$work"
for t in darwin/amd64 darwin/arm64 windows/amd64; do
  os=${t%/*} arch=${t#*/} ext=
  [ "$os" = windows ] && ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$flags" -o "$work/minion-$os-$arch$ext" ./cmd/minion
done
# The packer runs on this host.
GOOS= GOARCH= GOARM= go run ./scripts/mcpb -version "$v" \
  -darwin-amd64 "$work/minion-darwin-amd64" -darwin-arm64 "$work/minion-darwin-arm64" \
  -windows-amd64 "$work/minion-windows-amd64.exe" -out dist/mcpb
rm -rf "$work"
ls -l dist/mcpb
