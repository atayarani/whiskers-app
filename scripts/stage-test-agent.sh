#!/bin/sh
set -eu

if [ "$#" -ne 2 ]; then
  printf 'Usage: sh %s <extension-id> <absolute-test-vault>\n' "$0" >&2
  exit 1
fi
id=$1
vault=$2
case "$id" in
  *[!a-p]*|"") printf 'Invalid Chrome extension ID.\n' >&2; exit 1 ;;
esac
if [ "${#id}" -ne 32 ]; then
  printf 'Invalid Chrome extension ID.\n' >&2
  exit 1
fi
case "$vault" in
  /*) ;;
  *) printf 'Use an absolute test vault path.\n' >&2; exit 1 ;;
esac
if [ ! -d "$vault/_inbox" ] || [ ! -f "$vault/AGENTS.md" ] || [ "$(head -n 1 "$vault/AGENTS.md")" != '# Bookmarks Vault — Test Fixture' ]; then
  printf 'Select a synthetic Whiskers test vault.\n' >&2
  exit 1
fi
repo=$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)
if [ ! -x "$repo/whiskers-companion" ]; then
  printf 'Build whiskers-companion first.\n' >&2
  exit 1
fi

umask 077
state="$HOME/.local/state/whiskers-test"
mkdir -p "$(dirname "$state")"
if ! mkdir "$state"; then
  printf 'Test agent state already exists or cannot be created: %s\n' "$state" >&2
  exit 1
fi
install -m 700 "$repo/whiskers-companion" "$state/whiskers-companion"
openssl rand -hex 32 > "$state/capture-token"

label=local.whiskers-test-companion
plist="$state/$label.plist"
plutil -create xml1 "$plist"
plutil -insert Label -string "$label" "$plist"
plutil -insert KeepAlive -bool true "$plist"
plutil -insert EnvironmentVariables -dictionary "$plist"
plutil -insert EnvironmentVariables.WHISKERS_CAPTURE_ORIGIN -string "chrome-extension://$id" "$plist"
plutil -insert ProgramArguments -array "$plist"
for arg in "$state/whiskers-companion" -port 9877 -test-vault "$vault" -capture-token-file "$state/capture-token"; do
  plutil -insert ProgramArguments -string "$arg" -append "$plist"
done
plutil -insert StandardOutPath -string "$state/companion.log" "$plist"
plutil -insert StandardErrorPath -string "$state/companion.log" "$plist"
plutil -lint "$plist"
printf 'Staged the test agent at %s\n' "$plist"
