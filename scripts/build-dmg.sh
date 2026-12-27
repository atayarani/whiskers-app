#!/bin/sh
set -eu

if [ "$(uname -s)" != Darwin ] || [ "$#" -ne 1 ]; then
  printf 'On macOS, run: sh scripts/build-dmg.sh <new-output-directory>\n' >&2
  exit 1
fi

version=${WHISKERS_VERSION:-0.1.0}
if ! printf '%s\n' "$version" | grep -Exq '[0-9]+\.[0-9]+\.[0-9]+' || [ "$(printf '%s' "$version" | wc -l)" -ne 0 ]; then
  printf 'WHISKERS_VERSION must be a numeric version such as 0.1.0.\n' >&2
  exit 1
fi

mkdir -- "$1"
output=$(CDPATH='' cd -- "$1" && pwd)
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
sh "$repo/scripts/build-app.sh" "$stage/build"

image="$stage/image"
bundle="$image/Whiskers.app"
contents="$bundle/Contents"
mkdir -p "$contents/MacOS" "$contents/Helpers" "$contents/Resources"
mv "$stage/build/whiskers-desktop" "$contents/MacOS/"
mv "$stage/build/whiskers-companion" "$contents/Helpers/"
mv "$stage/build/LICENSE" "$stage/build/THIRD_PARTY_NOTICES.md" "$stage/build/licenses" "$contents/Resources/"
ln -s /Applications "$image/Applications"

cat > "$contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>whiskers-desktop</string>
  <key>CFBundleIdentifier</key><string>io.github.atayarani.whiskers</string>
  <key>CFBundleName</key><string>Whiskers</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleTypeRole</key><string>Viewer</string>
    <key>CFBundleURLSchemes</key><array><string>whiskers</string></array>
  </dict></array>
  <key>CFBundleShortVersionString</key><string>$version</string>
  <key>CFBundleVersion</key><string>$version</string>
  <key>LSMinimumSystemVersion</key><string>27.0</string>
</dict>
</plist>
PLIST
plutil -lint "$contents/Info.plist"
codesign --force --sign - "$contents/Helpers/whiskers-companion"
codesign --force --sign - "$bundle"
codesign --verify --deep --strict "$bundle"
arch=$(go env GOHOSTARCH)
hdiutil create -ov -volname Whiskers -srcfolder "$image" -format UDZO "$stage/Whiskers.dmg"
hdiutil verify "$stage/Whiskers.dmg"
mv "$stage/Whiskers.dmg" "$output/Whiskers-$version-macos-$arch.dmg"
