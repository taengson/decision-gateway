#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$script_dir/common.sh"
expected_os=
case ${1:-} in linux|darwin) expected_os=$1; shift;; esac
if [ "${1:-}" = --help ] && [ "$#" -eq 1 ]; then
    printf '%s\n' 'Usage: build-unix.sh [--help]'
    exit 0
fi
[ "$#" -eq 0 ] || fail 'Usage: build-unix.sh [--help]'
host
require_go
root=$(CDPATH= cd -- "$script_dir/.." && pwd)
out="$root/dist/$os-$arch"
mkdir -p "$out"
tmp=$(mktemp "$out/.decision-gateway.XXXXXXXX")
trap 'rm -f "$tmp"' EXIT HUP INT TERM
(cd "$root" && GOTOOLCHAIN=local CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -o "$tmp" ./cmd/decision-gateway)
mv -f "$tmp" "$out/decision-gateway"
printf '%s\n' "$out/decision-gateway"
