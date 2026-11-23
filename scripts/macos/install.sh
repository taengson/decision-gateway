#!/bin/sh
set -eu
dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
. "$dir/../common.sh"
expected_os=darwin; host
if has_go; then printf '%s\n' 'Go 1.22 or newer is already available.'; exit 0; fi
command -v brew >/dev/null 2>&1 || fail 'Homebrew is not available; install Go manually.'
brew install go || fail 'Homebrew installation failed; install Go manually.'
require_go
