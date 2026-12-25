#!/bin/sh
set -eu

exec sh "$(dirname -- "$0")/package-desktop.sh" --test "$@"
