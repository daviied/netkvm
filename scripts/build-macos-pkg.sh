#!/usr/bin/env bash
# Usage: build-macos-pkg.sh <version> <universal-binary> <outdir>
set -euo pipefail
VER=$1 BIN=$2 OUT=$3
ROOT=$(mktemp -d)
APP="$ROOT/Applications/NetKVM.app"
mkdir -p "$APP/Contents/MacOS" "$ROOT/Library/LaunchAgents"
install -m755 "$BIN" "$APP/Contents/MacOS/netkvm-client"
sed "s/__VERSION__/$VER/g" packaging/macos/Info.plist > "$APP/Contents/Info.plist"
install -m644 packaging/macos/com.daviied.netkvm.plist "$ROOT/Library/LaunchAgents/"
codesign --force --deep --sign - "$APP"
chmod 755 packaging/macos/scripts/postinstall
mkdir -p "$OUT"
pkgbuild --root "$ROOT" --identifier com.daviied.netkvm --version "$VER" \
  --install-location / --scripts packaging/macos/scripts "$OUT/NetKVM-Client-$VER-macos.pkg"
rm -rf "$ROOT"
