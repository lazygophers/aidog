#!/bin/sh
# Release build of one Go entry point, shared by make and .github/workflows/release-go.yml.
# Usage: scripts/go-build.sh <package> <output>   env: VERSION (default .version), GO_TAGS (oss_only),
#   GO_DEBUG=1 keeps the symbol table and debug information
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
version=${VERSION:-$(tr -d '[:space:]' <"$root/.version")}
ldflags="-X main.version=$version"
[ -n "${GO_DEBUG:-}" ] || ldflags="-s -w $ldflags"
# mingw: without this the exe needs the MSYS2 DLLs at run time (the Rust build is standalone).
[ "$(go env GOOS)" = windows ] && ldflags="$ldflags -extldflags=-static"
# The desktop app is a GUI program: no console window.
[ "$(go env GOOS)" = windows ] && [ "$1" = ./cmd/aidog ] && ldflags="$ldflags -H windowsgui"
# The desktop app as released: MyGo's production mode (no developer tools), without the
# browser-runtime download and the inspector.
tags=${GO_TAGS:-}
if [ "$1" = ./cmd/aidog ]; then
  ldflags="$ldflags -X github.com/egoist/mygo.production=1"
  tags="$tags mygo_nodownload mygo_noinspector"
fi
# Without this cgo targets the macOS of the build machine; Go 1.27 itself needs macOS 13.
# The flags (not MACOSX_DEPLOYMENT_TARGET) are part of go's build cache key.
if [ "$(go env GOOS)" = darwin ]; then
  export CGO_CFLAGS="-O2 -g -mmacosx-version-min=13.0" CGO_LDFLAGS="-O2 -g -mmacosx-version-min=13.0"
fi
CGO_ENABLED=1 go -C "$root" build -trimpath -tags "$tags" -ldflags "$ldflags" -o "$2" "$1"
