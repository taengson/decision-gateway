#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
fail() { printf '%s\n' "$*" >&2; exit 1; }

host() {
    case $(uname -s) in Linux) os=linux;; Darwin) os=darwin;; *) fail 'Unsupported operating system';; esac
    case $(uname -m) in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) fail 'Unsupported architecture';; esac
    [ -z "${expected_os:-}" ] || [ "$os" = "$expected_os" ] || fail "This script requires $expected_os"
}


expected_os=darwin
if [ "${1:-}" = --help ]; then
    printf '%s\n' 'Usage: run.sh [--cli [--check] [--binary PATH] [CONFIG]] (default: desktop app)'
    exit 0
fi
host
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
if [ "${1:-}" = --cli ]; then
    shift
    if [ "$os" = darwin ]; then platform=macos; else platform=linux; fi
    binary="$root/dist/$os-$arch/decision-gateway"
    config=; check=; explicit_binary=
    while [ "$#" -gt 0 ]; do
        case $1 in
            --binary) [ "$#" -ge 2 ] && [ -n "$2" ] && [ "${2#-}" = "$2" ] || fail 'Missing --binary value'; binary=$2; explicit_binary=1; shift 2;;
            --check) check=1; shift;;
            --help) printf '%s\n' 'Usage: run.sh --cli [--check] [--binary PATH] [CONFIG]'; exit 0;;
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
        fail "Binary not found or not executable: $binary. Build it with: $root/scripts/$platform/build.sh --cli"
    fi
    if [ -n "$check" ]; then exec "$binary" -config "$config" -check; else exec "$binary" -config "$config"; fi
fi
[ "$#" -eq 0 ] || fail 'Usage: run.sh [--cli [--check] [--binary PATH] [CONFIG]]'
out="$root/dist/desktop/$os-$arch"
if [ "$os" = darwin ]; then bin="$out/Decision Gateway.app/Contents/MacOS/decision-gateway-desktop"; platform=macos; else bin="$out/decision-gateway-desktop"; platform=linux; fi
[ -x "$bin" ] || { printf 'Application not found. Build first: %s/scripts/%s/build.sh\n' "$root" "$platform" >&2; exit 1; }
printf 'Starting: %s\n' "$bin"
exec "$bin"
