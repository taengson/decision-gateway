#!/bin/sh
set -eu
dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$dir/../common.sh"
expected_os=linux; host
if has_go; then printf '%s\n' 'Go 1.22 or newer is already available.'; exit 0; fi
[ -r /etc/os-release ] || fail 'Unsupported Linux distribution; install Go manually.'
. /etc/os-release
case " ${ID:-} ${ID_LIKE:-} " in *' ubuntu '*|*' debian '*) ;; *) fail 'Only Ubuntu/Debian automatic installation is supported; install Go manually.';; esac
command -v apt-get >/dev/null 2>&1 || fail 'apt-get not found; install Go manually.'
if [ "$(id -u)" -eq 0 ]; then
    apt-get update && apt-get install golang-go || fail 'apt failed; contact your administrator.'
else
    command -v sudo >/dev/null 2>&1 || fail 'sudo is required for apt; contact your administrator.'
    sudo apt-get update && sudo apt-get install golang-go || fail 'apt failed; contact your administrator.'
fi
require_go
