#!/bin/sh
# Release build of one Go entry point, shared by make and .github/workflows/release-go.yml.
# Usage: scripts/go-build.sh <package> <output>   env: VERSION (default .version), GO_TAGS (oss_only)
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
version=${VERSION:-$(tr -d '[:space:]' <"$root/.version")}
ldflags="-s -w -X main.version=$version"
# mingw: without this the exe needs the MSYS2 DLLs at run time (the Rust build is standalone).
[ "$(go env GOOS)" = windows ] && ldflags="$ldflags -extldflags=-static"
# The desktop app is a GUI program: no console window.
[ "$(go env GOOS)" = windows ] && [ "$1" = ./cmd/aidog ] && ldflags="$ldflags -H windowsgui"
# Without this cgo targets the macOS of the build machine; Go 1.27 itself needs macOS 13.
# The flags (not MACOSX_DEPLOYMENT_TARGET) are part of go's build cache key.
if [ "$(go env GOOS)" = darwin ]; then
  export CGO_CFLAGS="-O2 -g -mmacosx-version-min=13.0" CGO_LDFLAGS="-O2 -g -mmacosx-version-min=13.0"
fi
CGO_ENABLED=1 go -C "$root" build -trimpath -tags "${GO_TAGS:-}" -ldflags "$ldflags" -o "$2" "$1"
