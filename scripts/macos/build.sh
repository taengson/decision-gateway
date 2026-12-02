#!/bin/sh
set -eu
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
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

expected_os=darwin
if [ "${1:-}" = --help ]; then
    printf '%s\n' 'Usage: build.sh [--cli] (default: desktop app)'
    exit 0
fi
host
root=$(CDPATH= cd -- "$script_dir/../.." && pwd)
if [ "${1:-}" = --cli ]; then
    shift
    [ "$#" -eq 0 ] || fail 'Usage: build.sh [--cli]'
    require_go
    out="$root/dist/$os-$arch"
    mkdir -p "$out"
    tmp=$(mktemp "$out/.decision-gateway.XXXXXXXX")
    trap 'rm -f "$tmp"' EXIT HUP INT TERM
    (cd "$root" && GOTOOLCHAIN=local CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -o "$tmp" ./cmd/decision-gateway)
    mv -f "$tmp" "$out/decision-gateway"
    printf '%s\n' "$out/decision-gateway"
    exit 0
fi
[ "$#" -eq 0 ] || fail 'Usage: build.sh [--cli]'
command -v go >/dev/null 2>&1 || { printf '%s\n' 'Go 1.26 or newer is required' >&2; exit 1; }
command -v npm >/dev/null 2>&1 || { printf '%s\n' 'Node.js and npm are required' >&2; exit 1; }
# Use the same deployment target for cgo compilation and external linking.
MACOSX_DEPLOYMENT_TARGET=13.0
CGO_CFLAGS="${CGO_CFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
CGO_LDFLAGS="${CGO_LDFLAGS:--O2 -g} -mmacosx-version-min=$MACOSX_DEPLOYMENT_TARGET"
export MACOSX_DEPLOYMENT_TARGET CGO_CFLAGS CGO_LDFLAGS
out="$root/dist/desktop/$os-$arch"
mkdir -p "$root/dist/desktop"
lock="$root/dist/desktop/.build-$os-$arch.lock"
mkdir "$lock" 2>/dev/null || { printf '%s\n' 'Another desktop build is in progress.' >&2; exit 1; }
tmp=
backup=
cleanup() {
    if [ -n "$backup" ] && [ ! -e "$out" ]; then
        mv "$backup" "$out" || printf 'Previous build remains at: %s\n' "$backup" >&2
    fi
    [ -z "$tmp" ] || rm -rf "$tmp"
    rmdir "$lock"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM
tmp=$(mktemp -d "$root/dist/desktop/.desktop-build.XXXXXXXX")
if [ "$os" = darwin ]; then
    bin="$tmp/Decision Gateway.app/Contents/MacOS"
    mkdir -p "$bin"
    mkdir -p "$tmp/Decision Gateway.app/Contents/Resources"
    cp "$root/desktop/app/assets/AppIcon.icns" "$tmp/Decision Gateway.app/Contents/Resources/AppIcon.icns"
    printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>' '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' '<plist version="1.0"><dict><key>CFBundleExecutable</key><string>decision-gateway-desktop</string><key>CFBundleIdentifier</key><string>local.decision-gateway.desktop</string><key>CFBundleName</key><string>Decision Gateway</string><key>CFBundleIconFile</key><string>AppIcon</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleVersion</key><string>1</string><key>LSMinimumSystemVersion</key><string>13.0</string></dict></plist>' > "$tmp/Decision Gateway.app/Contents/Info.plist"
else
    bin="$tmp"
fi
(cd "$root" && GOTOOLCHAIN=local go build -o "$bin/decision-gateway" ./cmd/decision-gateway)
(cd "$root/desktop/app/frontend" && npm ci && npm run build)
(cd "$root/desktop/app" && GOTOOLCHAIN=local go build -tags production -o "$bin/decision-gateway-desktop" .)
if [ "$os" = darwin ]; then
    notices="$tmp/Decision Gateway.app/Contents/Resources/licenses"
    mkdir -p "$notices"
    go_root=$(GOTOOLCHAIN=local go env GOROOT)
    go_license="$go_root/LICENSE"
    [ -f "$go_license" ] || go_license="$go_root/../LICENSE"
    [ -f "$go_license" ] || fail "Go license notice was not found"
    cp "$go_license" "$notices/Go-LICENSE.txt"
fi
if [ -e "$out" ]; then
    backup=$(mktemp -d "$root/dist/desktop/.previous-$os-$arch.XXXXXXXX")
    rmdir "$backup"
    mv "$out" "$backup"
fi
mv "$tmp" "$out"
if [ -n "$backup" ]; then
    printf 'Previous build preserved: %s\n' "$backup"
    backup=
fi
printf 'Built: %s\n' "$out"
