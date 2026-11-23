#!/bin/sh
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
case $(uname -s) in Darwin) os=darwin;; Linux) os=linux;; *) printf '%s\n' 'macOS or Linux is required' >&2; exit 1;; esac
case $(uname -m) in x86_64|amd64) arch=amd64;; arm64|aarch64) arch=arm64;; *) printf '%s\n' 'Unsupported architecture' >&2; exit 1;; esac
command -v go >/dev/null 2>&1 || { printf '%s\n' 'Go 1.26 or newer is required' >&2; exit 1; }
command -v npm >/dev/null 2>&1 || { printf '%s\n' 'Node.js and npm are required' >&2; exit 1; }
out="$root/dist/desktop/$os-$arch"
[ ! -e "$out" ] || { printf 'Output already exists: %s (remove or move it before rebuilding)\n' "$out" >&2; exit 1; }
mkdir -p "$root/dist/desktop"
tmp=$(mktemp -d "$root/dist/desktop/.desktop-build.XXXXXXXX")
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
if [ "$os" = darwin ]; then
    bin="$tmp/Decision Gateway.app/Contents/MacOS"
    mkdir -p "$bin"
    printf '%s\n' '<?xml version="1.0" encoding="UTF-8"?>' '<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">' '<plist version="1.0"><dict><key>CFBundleExecutable</key><string>decision-gateway-desktop</string><key>CFBundleIdentifier</key><string>local.decision-gateway.desktop</string><key>CFBundleName</key><string>Decision Gateway</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleVersion</key><string>1</string></dict></plist>' > "$tmp/Decision Gateway.app/Contents/Info.plist"
else
    bin="$tmp"
fi
(cd "$root" && GOTOOLCHAIN=local go build -o "$bin/decision-gateway" ./cmd/decision-gateway)
(cd "$root/desktop/app/frontend" && npm ci && npm run build)
(cd "$root/desktop/app" && GOTOOLCHAIN=local go build -tags production -o "$bin/decision-gateway-desktop" .)
mv "$tmp" "$out"
printf 'Built: %s\n' "$out"
