#!/bin/sh
# Builds the macOS release files of this machine's architecture, named as the Tauri release named them:
#   AiDog.app, AiDog_<version>_<arch>.dmg and AiDog_<arch>.app.tar.gz (what the updater unpacks).
# With TAURI_SIGNING_PRIVATE_KEY set (release step only) it also writes AiDog_<arch>.app.tar.gz.sig.
# Usage: cmd/aidog/bundle.sh <output dir> [version]   (run yarn build first)   env: GO_TAGS (oss_only)
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
mkdir -p "$1"
out=$(CDPATH= cd -- "$1" && pwd)
version=${2:-$(tr -d '[:space:]' <"$root/.version")}
case $(go env GOARCH) in
arm64) arch=aarch64 ;;
amd64) arch=x64 ;;
*) echo "unsupported architecture" >&2 && exit 1 ;;
esac
app="$out/AiDog.app"
test -f "$root/dist/ui/index.html" || { echo "no $root/dist: run yarn build first" >&2; exit 1; }
rm -rf "$root/cmd/aidog/dist" "$app"
cp -R "$root/dist" "$root/cmd/aidog/dist"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
VERSION="$version" GO_TAGS="embedui ${GO_TAGS:-}" sh "$root/scripts/go-build.sh" ./cmd/aidog "$app/Contents/MacOS/aidog"
cp "$root/src-tauri/icons/icon.icns" "$app/Contents/Resources/icon.icns"
sed "s/@VERSION@/$version/g" "$root/packaging/macos/Info.plist" >"$app/Contents/Info.plist"
codesign --force --sign - "$app"

# Signed under the name AiDog.app.tar.gz (as Tauri did), then renamed to the release name.
tarball="$out/AiDog_$arch.app.tar.gz"
COPYFILE_DISABLE=1 tar -C "$out" -czf "$out/AiDog.app.tar.gz" AiDog.app
rm -f "$tarball.sig"
if [ -n "${TAURI_SIGNING_PRIVATE_KEY:-}" ]; then
  go -C "$root" run ./tools/sign -app-version "$version" -o "$tarball.sig" "$out/AiDog.app.tar.gz"
fi
mv "$out/AiDog.app.tar.gz" "$tarball"

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/dmg"
cp -R "$app" "$stage/dmg/AiDog.app"
ln -s /Applications "$stage/dmg/Applications"
dmg="$out/AiDog_${version}_$arch.dmg"
hdiutil create -quiet -ov -volname AiDog -srcfolder "$stage/dmg" -fs HFS+ -format UDZO "$dmg"
# The license agreement shown on mounting (Tauri's licenseFile): its resources, with LICENSE as TEXT.
base64 -i "$root/LICENSE" >"$stage/license.b64"
sed -e "/@LICENSE@/{
r $stage/license.b64
d
}" "$root/packaging/macos/dmg-license.xml" >"$stage/license.xml"
hdiutil udifrez "$dmg" -xml "$stage/license.xml" -quiet
ls "$out"
