#!/bin/sh
# Builds the Windows installer around an already built aidog.exe.
# Usage: packaging/windows/build.sh <version> <aidog.exe> <out.exe>   (needs makensis)
# aidog.exe needs cgo (SQLite): build it on Windows or with a mingw cross compiler, with
#   go build -tags embedui -ldflags "-H windowsgui -X main.version=<version>" ./cmd/aidog
# Nothing is signed: the update signature needs the Tauri key, which only the release step holds.
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
abs() { case $1 in /*) echo "$1" ;; *) echo "$PWD/$1" ;; esac; }
exe=$(abs "$2")
out=$(abs "$3")
makensis -DVERSION="$1" -DMAINBINARYSRCPATH="$exe" -DOUTFILE="$out" "$here/installer.nsi"
