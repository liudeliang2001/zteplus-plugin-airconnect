#!/bin/sh
set -eu
PKG_DIR="${RPKG_PKG_DIR:-$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)}"
RT_DIR="${RPKG_RUNTIME_DIR:-/tmp/airconnect}"
BIN_DIR="${RT_DIR}/bin"
mkdir -p "$BIN_DIR"

unpack_xz() {
  src="$1"
  dst="$2"
  if [ ! -f "$src" ]; then
    return 1
  fi
  if [ -x "$dst" ]; then
    return 0
  fi
  tmp="${dst}.tmp.$$"
  if [ -x /lxc/lxclower/bin/busybox ]; then
    /lxc/lxclower/bin/busybox xzcat "$src" > "$tmp"
  elif command -v xzcat >/dev/null 2>&1; then
    xzcat "$src" > "$tmp"
  elif command -v unxz >/dev/null 2>&1; then
    unxz -c "$src" > "$tmp"
  else
    echo "[airconnect] error: no xzcat/unxz available" >&2
    rm -f "$tmp"
    return 1
  fi
  chmod 0755 "$tmp"
  mv -f "$tmp" "$dst"
}

CTL_BIN="${BIN_DIR}/airconnect-ctl"
if [ -x "${PKG_DIR}/bin/airconnect-ctl" ]; then
  CTL_BIN="${PKG_DIR}/bin/airconnect-ctl"
elif [ -f "${PKG_DIR}/bin/airconnect-ctl.xz" ]; then
  unpack_xz "${PKG_DIR}/bin/airconnect-ctl.xz" "$CTL_BIN"
else
  echo "[airconnect] error: missing airconnect-ctl binary" >&2
  exit 1
fi

exec "$CTL_BIN" "$@"
