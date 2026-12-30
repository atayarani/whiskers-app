#!/bin/sh
# DEPRECATED: see package-desktop.sh and docs/desktop.md.
set -eu

exec sh "$(dirname -- "$0")/package-desktop.sh" --test "$@"
