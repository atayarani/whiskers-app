#!/bin/sh
# Turns desktop editing on or off for a companion LaunchAgent and its vault-bound app.
# DEPRECATED: only for vault-bound apps. The generic DMG app does not need it. See docs/desktop.md.
set -eu
printf 'Deprecated: only for vault-bound apps. See docs/desktop.md.\n' >&2

usage() {
  printf 'Usage: sh %s on|off <companion.plist> [<app>]\n' "$0" >&2
  exit 1
}
fail() {
  printf '%s\n' "$1" >&2
  exit 1
}

[ "$#" -ge 2 ] && [ "$#" -le 3 ] || usage
action=$1
plist=$2
app=${3:-$HOME/Applications/Whiskers.app}
case "$action" in on|off) ;; *) usage ;; esac

plutil -lint "$plist" >/dev/null || fail "Could not read $plist"
label=$(plutil -extract Label raw "$plist")
argument() { plutil -extract "ProgramArguments.$1" raw "$plist" 2>/dev/null; }

port='' vault='' capture_file='' token_file='' token_at=''
i=1
while value=$(argument "$i"); do
  case "$value" in
    -port) port=$(argument $((i + 1))) ;;
    -live-vault|-test-vault) vault=$(argument $((i + 1))) ;;
    -capture-token-file) capture_file=$(argument $((i + 1))) ;;
    -desktop-token-file) token_at=$i; token_file=$(argument $((i + 1))) ;;
  esac
  i=$((i + 1))
done
[ -n "$port" ] && [ -n "$vault" ] || fail 'The LaunchAgent needs -port and -live-vault or -test-vault.'

target=''
for name in live-target.json test-target.json; do
  if [ -f "$app/Contents/Resources/$name" ]; then target="$app/Contents/Resources/$name"; fi
done
[ -n "$target" ] || fail "$app is not an app that is packaged for one vault."
app_vault=$(plutil -extract vault raw "$target")
[ "$(CDPATH='' cd -P -- "$vault" && pwd)" = "$app_vault" ] || fail "The app and the LaunchAgent use different vaults."
[ "$(plutil -extract port raw "$target")" = "$port" ] || fail "The app and the LaunchAgent use different ports."
if pgrep -f "$app/Contents/MacOS/" >/dev/null; then fail 'Close the app first.'; fi

# Make and check the token before anything changes.
if [ "$action" = on ]; then
  if [ -z "$token_file" ]; then
    token_file="$(dirname -- "${capture_file:-$(argument 0)}")/desktop-token"
  fi
  if [ ! -e "$token_file" ]; then
    new_token=$(umask 077; mktemp "$token_file.XXXXXX")
    openssl rand -hex 32 > "$new_token" || { rm -f "$new_token"; fail 'Could not create a token.'; }
    mv "$new_token" "$token_file"
  fi
  LC_ALL=C grep -qxE '[0-9a-f]{64}' "$token_file" || fail "$token_file does not hold a token. Move it away first."
fi

# The first copy from before any change stays. A second copy serves to undo this run if it fails.
[ -e "$plist.before-editing" ] || cp -p "$plist" "$plist.before-editing"
saved=$(mktemp -d)
cp -p "$plist" "$saved/plist"
cp -p "$target" "$saved/target"

service="gui/$(id -u)/$label"
start() {
  launchctl bootout "$service" 2>/dev/null || true
  tries=0
  while launchctl print "$service" >/dev/null 2>&1; do
    tries=$((tries + 1)); [ "$tries" -lt 60 ] || return 1; sleep 0.5
  done
  launchctl bootstrap "gui/$(id -u)" "$plist" || return 1
  tries=0
  until curl --noproxy '*' -fsS "http://127.0.0.1:$port/bookmarks.json" >/dev/null 2>&1; do
    tries=$((tries + 1)); [ "$tries" -lt 60 ] || return 1; sleep 0.5
  done
}
done_=''
finish() {
  if [ -z "$done_" ]; then
    cp -p "$saved/plist" "$plist"
    cp -p "$saved/target" "$target"
    codesign --force --sign - "$app" 2>/dev/null || true
    if start; then printf 'Nothing changed. The prior setup is running again.\n' >&2
    else printf 'Could not restart the companion. The prior LaunchAgent is %s\n' "$plist" >&2; fi
  fi
  rm -rf "$saved"
}
trap finish EXIT
trap 'exit 1' HUP INT TERM

if [ "$action" = on ]; then
  if [ -z "$token_at" ]; then
    plutil -insert ProgramArguments -string -desktop-token-file -append "$plist"
    plutil -insert ProgramArguments -string "$token_file" -append "$plist"
  fi
  plutil -replace tokenFile -string "$token_file" "$target"
else
  if [ -n "$token_at" ]; then
    plutil -remove "ProgramArguments.$((token_at + 1))" "$plist"
    plutil -remove "ProgramArguments.$token_at" "$plist"
  fi
  plutil -remove tokenFile "$target" 2>/dev/null || true
fi
codesign --force --sign - "$app" 2>/dev/null
codesign --verify --strict "$app"
start || fail 'The companion did not start.'
done_=yes

printf 'Desktop editing is %s. Open the app to use it.\n' "$action"
if [ "$action" = off ] && [ -n "$token_file" ]; then
  printf 'The companion no longer accepts the token. You can delete %s\n' "$token_file"
fi
