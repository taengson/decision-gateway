#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
case $(uname -s) in Darwin) os=darwin;; Linux) os=linux;; *) printf '%s\n' 'macOS or Linux is required' >&2; exit 1;; esac
case $(uname -m) in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) printf '%s\n' 'Unsupported architecture' >&2; exit 1;; esac
out="$root/dist/desktop/$os-$arch"
if [ "$os" = darwin ]; then bin="$out/Decision Gateway.app/Contents/MacOS/decision-gateway-desktop"; else bin="$out/decision-gateway-desktop"; fi
[ -x "$bin" ] || { printf 'Application not found. Build first: %s/scripts/desktop/build.sh\n' "$root" >&2; exit 1; }
exec "$bin"
