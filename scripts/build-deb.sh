#!/usr/bin/env bash
# Usage: build-deb.sh <host|client> <amd64|arm64> <version> <binary> <outdir>
set -euo pipefail
PKG=$1 ARCH=$2 VER=$3 BIN=$4 OUT=$5
ROOT=$(mktemp -d)
SRC=packaging/linux/$PKG
mkdir -p "$ROOT/DEBIAN" "$ROOT/usr/bin" "$ROOT/etc/modules-load.d"
install -m755 "$BIN" "$ROOT/usr/bin/netkvm-$PKG"
install -m644 "$SRC/modules.conf" "$ROOT/etc/modules-load.d/netkvm-$PKG.conf"
for s in postinst prerm postrm; do
  if [ -f "$SRC/$s" ]; then install -m755 "$SRC/$s" "$ROOT/DEBIAN/$s"; fi
done
if [ "$PKG" = host ]; then
  mkdir -p "$ROOT/lib/systemd/system"
  install -m644 "$SRC/netkvm-host.service" "$ROOT/lib/systemd/system/"
  DESC="NetKVM host: shares USB keyboard, mouse and devices over the network"
  DEPS="systemd, kmod"
  RECS="openocd, stlink-tools" # GDB mode for ST-Link probes
else
  mkdir -p "$ROOT/usr/lib/udev/rules.d" "$ROOT/etc/sudoers.d" "$ROOT/etc/xdg/autostart" "$ROOT/usr/share/applications"
  install -m644 "$SRC/60-netkvm-uinput.rules" "$ROOT/usr/lib/udev/rules.d/"
  install -m440 "$SRC/sudoers" "$ROOT/etc/sudoers.d/netkvm-client"
  install -m644 "$SRC/netkvm-client.desktop" "$ROOT/etc/xdg/autostart/"
  install -m644 "$SRC/netkvm-client.desktop" "$ROOT/usr/share/applications/"
  DESC="NetKVM client: receives keyboard, mouse and USB devices from a NetKVM host"
  DEPS="kmod, sudo, xdg-utils"
  RECS=""
fi
{
  echo "Package: netkvm-$PKG"
  echo "Version: $VER"
  echo "Architecture: $ARCH"
  echo "Maintainer: daviied <noreply@github.com>"
  echo "Depends: $DEPS"
  if [ -n "$RECS" ]; then echo "Recommends: $RECS"; fi
  echo "Section: utils"
  echo "Priority: optional"
  echo "Homepage: https://github.com/daviied/netkvm"
  echo "Description: $DESC"
} > "$ROOT/DEBIAN/control"
mkdir -p "$OUT"
dpkg-deb --root-owner-group --build "$ROOT" "$OUT/netkvm-${PKG}_${VER}_${ARCH}.deb"
rm -rf "$ROOT"
