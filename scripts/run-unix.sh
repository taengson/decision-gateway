#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$script_dir/common.sh"
expected_os=
case ${1:-} in linux|darwin) expected_os=$1; shift;; esac
if [ "${1:-}" = --help ] && [ "$#" -eq 1 ]; then
    printf '%s\n' 'Usage: run-unix.sh [--check] [--binary PATH] [CONFIG]'
    exit 0
fi
host
root=$(CDPATH= cd -- "$script_dir/.." && pwd)
binary="$root/dist/$os-$arch/decision-gateway"
config=; check=; explicit_binary=
while [ "$#" -gt 0 ]; do
    case $1 in
        --binary) [ "$#" -ge 2 ] && [ -n "$2" ] && [ "${2#-}" = "$2" ] || fail 'Missing --binary value'; binary=$2; explicit_binary=1; shift 2;;
        --check) check=1; shift;;
        --help) printf '%s\n' 'Usage: run-unix.sh [--check] [--binary PATH] [CONFIG]'; exit 0;;
        --) shift; [ "$#" -le 1 ] || fail 'Unexpected arguments'; if [ "$#" -eq 1 ]; then [ -n "$1" ] || fail 'Configuration path cannot be empty'; [ -z "$config" ] || fail 'Only one configuration path is allowed'; config=$1; shift; fi; break;;
        -*) fail "Unknown option: $1";;
        *) [ -n "$1" ] || fail 'Configuration path cannot be empty'; [ -z "$config" ] || fail 'Only one configuration path is allowed'; config=$1; shift;;
    esac
done
[ "$#" -eq 0 ] || fail 'Unexpected arguments'
if [ -z "$config" ]; then
    config="$root/examples/config.loopback.json"
    printf 'Using local demo configuration: %s\n' "$config" >&2
fi
[ -f "$config" ] && [ -r "$config" ] || fail "Configuration file not found or not readable: $config"
case $binary in /*|./*|../*) ;; *) binary=./$binary;; esac
if [ ! -f "$binary" ] || [ ! -x "$binary" ]; then
    [ -z "$explicit_binary" ] || fail "Binary not found or not executable: $binary"
    fail "Binary not found or not executable: $binary. Build it with: $root/scripts/build-unix.sh"
fi
if [ -n "$check" ]; then exec "$binary" -config "$config" -check; else exec "$binary" -config "$config"; fi
