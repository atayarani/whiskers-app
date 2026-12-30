#!/bin/sh
# DEPRECATED: makes an app that is bound to one vault. Use the generic DMG app (make install-desktop).
# Kept until the replacement is verified on live installations. See docs/desktop.md.
set -eu
printf 'Deprecated: use the generic app (make install-desktop). See docs/desktop.md.\n' >&2

token_file=
if [ "$#" -eq 4 ] && [ "$3" = --desktop-token-file ]; then
  token_file=$4
elif [ "$#" -ne 2 ]; then
  printf 'Usage: sh %s --test|--live <absolute-vault> [--desktop-token-file <absolute-file>]\n' "$0" >&2
  exit 1
fi
case "$token_file" in
  ''|/*) ;;
  *) printf 'Use an absolute token file path.\n' >&2; exit 1 ;;
esac
if [ -n "$token_file" ] && { [ ! -f "$token_file" ] || [ -L "$token_file" ]; }; then
  printf 'Expected a regular token file.\n' >&2
  exit 1
fi
case "$1" in
  --test) mode=test; scheme=whiskers-test; port=9877; name='Whiskers Test'; marker='# Bookmarks Vault — Test Fixture' ;;
  --live) mode=live; scheme=whiskers; port=9876; name='Whiskers'; marker='# Bookmarks Vault — Agent Contract' ;;
  *) printf 'Select --test or --live.\n' >&2; exit 1 ;;
esac
case "$2" in
  /*) ;;
  *) printf 'Use an absolute vault path.\n' >&2; exit 1 ;;
esac
vault=$(CDPATH='' cd -P -- "$2" && pwd)
if [ ! -d "$vault/_inbox" ] || [ ! -f "$vault/AGENTS.md" ] || [ "$(head -n 1 "$vault/AGENTS.md")" != "$marker" ]; then
  printf 'Expected the marker %s and an existing inbox.\n' "$marker" >&2
  exit 1
fi

app_dir="$HOME/Applications"
app_name="$name.app"
if [ -e "$app_dir/$app_name" ] || [ -L "$app_dir/$app_name" ]; then
  printf 'Move the prior app before packaging another copy: %s\n' "$app_dir/$app_name" >&2
  exit 1
fi
mkdir -p "$app_dir"
stage=$(mktemp -d "$app_dir/.whiskers-build.XXXXXX")
trap 'rm -rf "$stage"' EXIT
bundle="$stage/$app_name"
contents="$bundle/Contents"
mkdir -p "$contents/MacOS" "$contents/Resources"

cat > "$contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key><string>whiskers-desktop</string>
  <key>CFBundleIdentifier</key><string>local.whiskers.$mode</string>
  <key>CFBundleName</key><string>$name</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleURLTypes</key><array><dict>
    <key>CFBundleTypeRole</key><string>Viewer</string>
    <key>CFBundleURLSchemes</key><array><string>$scheme</string></array>
  </dict></array>
  <key>CFBundleShortVersionString</key><string>0.1.0</string>
  <key>CFBundleVersion</key><string>1</string>
  <key>LSMinimumSystemVersion</key><string>27.0</string>
</dict>
</plist>
PLIST
plutil -lint "$contents/Info.plist"
config="$stage/target.plist"
plutil -create xml1 "$config"
plutil -insert port -integer "$port" "$config"
plutil -insert vault -string "$vault" "$config"
# Store only the path. The app reads the token at launch.
if [ -n "$token_file" ]; then plutil -insert tokenFile -string "$token_file" "$config"; fi
plutil -convert json -o "$contents/Resources/$mode-target.json" "$config"

repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
cd "$repo"
min_flag=-mmacosx-version-min=27.0
CGO_CFLAGS="-O2 -g $min_flag" CGO_LDFLAGS="-O2 -g $min_flag" \
  go build -trimpath -ldflags="-extldflags=$min_flag" \
  -o "$contents/MacOS/whiskers-desktop" ./cmd/whiskers-desktop
codesign --force --sign - "$bundle"
codesign --verify --strict "$bundle"
mv -n "$bundle" "$app_dir/"
if [ -e "$bundle" ]; then
  printf 'The app was not replaced: %s\n' "$app_dir/$app_name" >&2
  exit 1
fi
printf 'Packaged %s\n' "$app_dir/$app_name"
