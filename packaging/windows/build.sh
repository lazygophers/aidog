#!/bin/sh
# Builds the Windows installer around an already built aidog.exe.
# Usage: packaging/windows/build.sh <version> <aidog.exe> <out.exe>   (needs makensis)
# aidog.exe needs cgo (SQLite): build it on Windows with
#   packaging/windows/build-exe.sh <version> aidog.exe
# Nothing is signed here: the release step signs with tools/sign. build-msi.sh makes the MSI.
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
# makensis is a native program: give it Windows paths when run from Git Bash.
abs() {
  case $1 in /*) p=$1 ;; *) p=$PWD/$1 ;; esac
  if command -v cygpath >/dev/null; then cygpath -w "$p"; else echo "$p"; fi
}
exe=$(abs "$2")
out=$(abs "$3")
makensis -DVERSION="$1" -DMAINBINARYSRCPATH="$exe" -DOUTFILE="$out" "$here/installer.nsi"
