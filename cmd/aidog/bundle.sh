#!/bin/sh
# Builds AiDog.app and AiDog.app.tar.gz (the layout the Tauri updater of the old app unpacks).
# Usage: cmd/aidog/bundle.sh <output dir> [version]   (run yarn build first)
# Nothing is signed: the update signature needs the Tauri key, which only the release step holds.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
out=$1
version=${2:-$(cat "$root/.version")}
app="$out/AiDog.app"
test -f "$root/dist/ui/index.html" || { echo "no $root/dist: run yarn build first" >&2; exit 1; }
rm -rf "$root/cmd/aidog/dist" "$app"
cp -R "$root/dist" "$root/cmd/aidog/dist"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
CGO_ENABLED=1 go -C "$root" build -tags embedui -ldflags "-X main.version=$version" -o "$app/Contents/MacOS/aidog" ./cmd/aidog
cp "$root/src-tauri/icons/icon.icns" "$app/Contents/Resources/icon.icns"
cat > "$app/Contents/Info.plist" <<EOF
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>com.aidog.desktop</string>
  <key>CFBundleName</key><string>AiDog</string>
  <key>CFBundleDisplayName</key><string>AiDog</string>
  <key>CFBundleExecutable</key><string>aidog</string>
  <key>CFBundleIconFile</key><string>icon.icns</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>CFBundleURLTypes</key>
  <array><dict>
    <key>CFBundleURLName</key><string>com.aidog.desktop</string>
    <key>CFBundleURLSchemes</key><array><string>aidog</string></array>
  </dict></array>
</dict>
</plist>
EOF
codesign --force --sign - "$app"
COPYFILE_DISABLE=1 tar -C "$out" -czf "$out/AiDog.app.tar.gz" AiDog.app
echo "$app"
