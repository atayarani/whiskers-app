#!/usr/bin/env bash
set -euo pipefail
umask 077

root=$(cd -- "$(dirname -- "$0")/.." && pwd -P)
[[ $# -le 1 ]] || { echo "Usage: $0 [vault-directory]" >&2; exit 1; }
vault=$(cd -- "${1:-${WHISKERS_VAULT:-$HOME/Whiskers Vault}}" && pwd -P)
[[ -f "$vault/AGENTS.md" && -d "$vault/_inbox" ]] || { echo "Expected AGENTS.md and _inbox in $vault" >&2; exit 1; }

label=local.whiskers-companion
agent="$HOME/Library/LaunchAgents/$label.plist"
# Two companions on one port would compete at each login.
for other in "$HOME/Library/LaunchAgents"/*.plist; do
  [[ -f "$other" && "$other" != "$agent" ]] || continue
  args=$(plutil -extract ProgramArguments json -o - "$other" 2>/dev/null) || continue
  if [[ "$args" =~ whiskers-companion.*[^0-9]9876[^0-9] ]]; then
    printf 'Another Whiskers companion already uses port 9876: %s\nNothing was changed. Unload and remove that LaunchAgent before you set up a new one.\n' "$other" >&2
    exit 1
  fi
done

state="$HOME/.local/state/whiskers"
extension="$HOME/.local/share/whiskers/extension"
token="$state/capture-token"
mkdir -p -- "$state" "$(dirname -- "$extension")"
if [[ -L "$state" || -z $(find "$state" -prune -type d -user "$(id -un)" -perm 0700) ]]; then
  echo "Expected a private directory owned by you (mode 0700): $state" >&2
  exit 1
fi
if [[ ! -e "$token" && ! -L "$token" ]]; then
  node -e 'const { randomBytes } = require("node:crypto"); require("node:fs").writeFileSync(process.argv[1], randomBytes(32).toString("hex") + "\n", { flag: "wx", mode: 0o600 })' "$token"
fi
if [[ -L "$token" || -z $(find "$token" -prune -type f -user "$(id -un)" -perm 0600 -size -66c) ]] || ! LC_ALL=C grep -Eq '^[[:xdigit:]]{64}$' "$token"; then
  echo "Expected a private 64-hex-character token file (mode 0600): $token" >&2
  exit 1
fi

if [[ ! -e "$extension" && ! -L "$extension" ]]; then
  node "$root/scripts/build-live-extension.cjs" "$extension"
fi
for file in manifest.json popup.html popup.js popup.css ghostty.mjs palette.mjs LICENSE; do
  if [[ -L "$extension" || -L "$extension/$file" || ! -f "$extension/$file" ]]; then
    echo "Expected a complete unpacked extension in $extension" >&2
    exit 1
  fi
done

id=gbojakjodplhoeahhcjmgiedebppfegn
binary="$state/whiskers-companion"
mkdir -p -- "$(dirname -- "$agent")"
if [[ -L "$agent" || -L "$binary" || ( -e "$binary" && ! -f "$binary" ) ]]; then
  echo "Unexpected LaunchAgent or companion path" >&2
  exit 1
fi
work=$(mktemp -d "$state/.setup.XXXXXX")
trap 'rm -rf -- "$work"' EXIT
if [[ -e "$agent" ]]; then
  [[ -f "$agent" && $(plutil -extract Label raw "$agent") == "$label" ]] || exit 1
  printf 'Keeping existing LaunchAgent settings: %s\n' "$agent"
else
  plist="$work/agent.plist"
  plutil -create xml1 "$plist"
  plutil -insert Label -string "$label" "$plist"
  plutil -insert RunAtLoad -bool YES "$plist"
  plutil -insert KeepAlive -bool YES "$plist"
  plutil -insert EnvironmentVariables -json '{}' "$plist"
  plutil -insert EnvironmentVariables.WHISKERS_CAPTURE_ORIGIN -string "chrome-extension://$id" "$plist"
  plutil -insert EnvironmentVariables.WHISKERS_CAPTURE_TOKEN -string '' "$plist"
  plutil -insert EnvironmentVariables.WHISKERS_DESKTOP_TOKEN -string '' "$plist"
  plutil -insert ProgramArguments -json '[]' "$plist"
  i=0
  for arg in "$binary" -live-vault "$vault" -port 9876 -capture-token-file "$token"; do
    plutil -insert "ProgramArguments.$i" -string "$arg" "$plist"
    i=$((i + 1))
  done
  for stream in StandardOutPath StandardErrorPath; do
    plutil -insert "$stream" -string "$state/companion.log" "$plist"
  done
  plutil -lint "$plist"
fi
cd -- "$root"
GOWORK=off go build -o "$work/whiskers-companion" ./cmd/whiskers-companion
mv -f -- "$work/whiskers-companion" "$binary"
if [[ -n ${plist:-} ]]; then
  install -m 600 "$plist" "$agent"
fi
printf 'Unpacked extension: %s\nExtension ID: %s\nPrivate token file: %s\nStart with: make start\n' "$extension" "$id" "$token"
