#!/bin/sh
set -eu
dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
fail() { printf '%s\n' "$*" >&2; exit 1; }

host() {
    case $(uname -s) in Linux) os=linux;; Darwin) os=darwin;; *) fail 'Unsupported operating system';; esac
    case $(uname -m) in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) fail 'Unsupported architecture';; esac
    [ -z "${expected_os:-}" ] || [ "$os" = "$expected_os" ] || fail "This script requires $expected_os"
}

has_go() {
    command -v go >/dev/null 2>&1 || return 1
    version=$(GOTOOLCHAIN=local go version 2>/dev/null) || return 1
    version=${version#go version go}
    major=${version%%.*}; version=${version#*.}; minor=${version%%[!0-9]*}
    case $major:$minor in *[!0-9:]*|:*|*:) return 1;; esac
    [ "$major" -gt 1 ] || { [ "$major" -eq 1 ] && [ "$minor" -ge 22 ]; }
}

require_go() { has_go || fail 'Go 1.22 or newer is required; install Go manually or update PATH (a new shell may be needed).'; }

expected_os=darwin; host
if has_go; then printf '%s\n' 'Go 1.22 or newer is already available.'; exit 0; fi
command -v brew >/dev/null 2>&1 || fail 'Homebrew is not available; install Go manually.'
brew install go || fail 'Homebrew installation failed; install Go manually.'
require_go
