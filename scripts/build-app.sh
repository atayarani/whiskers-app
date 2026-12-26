#!/bin/sh
set -eu

if [ "$(uname -s)" != Darwin ] || [ "$#" -ne 1 ]; then
  printf 'On macOS, run: sh scripts/build-app.sh <new-output-directory>\n' >&2
  exit 1
fi

# Create the output from the caller's directory, like the extension builder.
mkdir -- "$1"
output=$(CDPATH='' cd -- "$1" && pwd)
cd "$(dirname -- "$0")/.."

GOARCH=$(go env GOHOSTARCH)
export GOOS=darwin GOARCH CGO_ENABLED=1
min_flag=-mmacosx-version-min=27.0
CGO_CFLAGS="-O2 -g $min_flag" CGO_LDFLAGS="-O2 -g $min_flag" \
  go build -trimpath -buildvcs=false -ldflags="-extldflags=$min_flag" -o "$output/" ./cmd/...
cp README.md LICENSE THIRD_PARTY_NOTICES.md SECURITY.md "$output/"
mkdir "$output/docs"
cp docs/capture.md "$output/docs/"

copy_notices() {
  mkdir -p "$2"
  for notice in LICENSE LICENSE.txt NOTICE PATENTS; do
    if [ -f "$1/$notice" ]; then cp "$1/$notice" "$2/"; fi
  done
  test -f "$2/LICENSE" || test -f "$2/LICENSE.txt"
}

licenses="$output/licenses"
goroot=$(go env GOROOT)
copy_notices "$goroot" "$licenses/go"
for module in "$goroot"/src/vendor/golang.org/x/*; do
  if [ -f "$module/LICENSE" ]; then
    copy_notices "$module" "$licenses/go/vendor/golang.org/x/${module##*/}"
  fi
done

modules=$(go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Dir}}{{end}}{{end}}' ./cmd/... | sort -u)
while IFS='|' read -r name dir; do
  if [ -n "$name" ]; then copy_notices "$dir" "$licenses/$name"; fi
done <<EOF
$modules
EOF
