#!/bin/sh
# Builds the Windows MSI around an already built aidog.exe (see build.sh), with WiX 3 on Windows.
# Usage: packaging/windows/build-msi.sh <version> <aidog.exe> <out.msi>   (needs $WIX, as WiX 3 sets it)
set -eu
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH= cd -- "$here/../.." && pwd)
wix=$(cygpath -u "$WIX")/bin
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
# The license page needs RTF; wrapped as tauri-bundler wraps a plain text license.
{
  printf '%s' '{\rtf1\ansi\ansicpg1252\deff0{\fonttbl{\f0\fnil\fcharset0 Calibri;}}\viewkind4\uc1\pard\sa200\sl276\slmult1\f0\fs22 '
  sed 's/[\{}]/\\&/g; s/$/\\par/' "$root/LICENSE"
  printf '%s\n' '}'
} >"$tmp/LICENSE.rtf"
"$wix/candle.exe" -nologo -arch x64 "-dVersion=$1" "-dExe=$(cygpath -w "$2")" \
  "-dIcon=$(cygpath -w "$root/src-tauri/icons/icon.ico")" "-dLicense=$(cygpath -w "$tmp/LICENSE.rtf")" \
  -out "$(cygpath -w "$tmp/aidog.wixobj")" "$(cygpath -w "$here/aidog.wxs")"
"$wix/light.exe" -nologo -ext WixUIExtension -cultures:en-us -loc "$(cygpath -w "$here/en-US.wxl")" \
  -out "$(cygpath -w "$3")" "$(cygpath -w "$tmp/aidog.wixobj")"
