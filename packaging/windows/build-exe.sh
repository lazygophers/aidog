#!/bin/sh
# Builds the desktop aidog.exe on Windows (mingw gcc and windres on PATH; run yarn build first), with
# the icon and version resource the Tauri exe carried.
# Usage: packaging/windows/build-exe.sh <version> <out.exe>   env: GO_TAGS (oss_only)
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
version=$1
mkdir -p "$(dirname -- "$2")"
out=$(cygpath -m "$(CDPATH= cd -- "$(dirname -- "$2")" && pwd)")/$(basename -- "$2")
rc="$root/cmd/aidog/aidog.rc"
syso="$root/cmd/aidog/rsrc_windows_amd64.syso"
trap 'rm -f "$rc" "$syso"' EXIT
numbers=$(echo "$version.0.0.0.0" | cut -d. -f1-4 | tr . ,)
cat >"$rc" <<EOF
32512 ICON "$(cygpath -m "$root/src-tauri/icons/icon.ico")"
1 VERSIONINFO
FILEVERSION $numbers
PRODUCTVERSION $numbers
BEGIN
  BLOCK "StringFileInfo"
  BEGIN
    BLOCK "040904b0"
    BEGIN
      VALUE "ProductName", "AiDog"
      VALUE "FileDescription", "AiDog"
      VALUE "ProductVersion", "$version"
      VALUE "FileVersion", "$version"
    END
  END
  BLOCK "VarFileInfo"
  BEGIN
    VALUE "Translation", 0x409, 1200
  END
END
EOF
windres -O coff -i "$(cygpath -m "$rc")" -o "$(cygpath -m "$syso")"
rm -rf "$root/cmd/aidog/dist"
cp -R "$root/dist" "$root/cmd/aidog/dist"
VERSION="$version" GO_TAGS="embedui ${GO_TAGS:-}" sh "$root/scripts/go-build.sh" ./cmd/aidog "$out"
