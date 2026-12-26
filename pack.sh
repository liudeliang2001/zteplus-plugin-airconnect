#!/usr/bin/env bash
set -euo pipefail

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)"
ZTEPLUS_DIR="${ZTEPLUS_DIR:-${ROOT}/../zteplus}"
AIRCONNECT_VER="${AIRCONNECT_VER:-1.12.8}"
AIRCONNECT_ZIP="${AIRCONNECT_ZIP:-}"
KEY_PATH=""
PUB_PATH=""

while [ $# -gt 0 ]; do
  case "$1" in
    --key) KEY_PATH="$2"; shift 2 ;;
    --pub) PUB_PATH="$2"; shift 2 ;;
    --zteplus) ZTEPLUS_DIR="$2"; shift 2 ;;
    --zip) AIRCONNECT_ZIP="$2"; shift 2 ;;
    *) echo "Unknown arg: $1" >&2; exit 2 ;;
  esac
done

WORK="${ROOT}/work"
DIST="${ROOT}/dist"
mkdir -p "$WORK" "$DIST"

echo "==> 1. Running unit tests (go vet + go test -race)"
(cd "$ROOT" && go vet ./... && CGO_ENABLED=1 go test -race -count=1 ./...)

echo "==> 2. Building ZTEPlus rpkg CLI"
RPKG_BIN="${WORK}/rpkg"
(cd "${ZTEPLUS_DIR}/src/zteplus" && go build -trimpath -o "$RPKG_BIN" ./cmd/rpkg)

echo "==> 3. Cross-compiling airconnect-ctl (linux/arm64) + xz (dict=2MiB, crc32)"
(cd "$ROOT" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "${WORK}/airconnect-ctl" ./cmd/airconnect)
xz -9e --lzma2=dict=2MiB --check=crc32 -c "${WORK}/airconnect-ctl" > "${WORK}/airconnect-ctl.xz"

if [ -z "$AIRCONNECT_ZIP" ]; then
  AIRCONNECT_ZIP="${WORK}/AirConnect-${AIRCONNECT_VER}.zip"
  if [ ! -f "$AIRCONNECT_ZIP" ]; then
    echo "==> Downloading AirConnect ${AIRCONNECT_VER} release archive"
    curl -fSL "https://github.com/philippe44/AirConnect/releases/download/${AIRCONNECT_VER}/AirConnect-${AIRCONNECT_VER}.zip" -o "$AIRCONNECT_ZIP"
  fi
fi

echo "==> 4. Extracting & compressing upstream ARM64 static binaries"
unzip -o -q "$AIRCONNECT_ZIP" airupnp-linux-aarch64-static aircast-linux-aarch64-static -d "$WORK"
xz -9e --lzma2=dict=2MiB --check=crc32 -c "${WORK}/airupnp-linux-aarch64-static" > "${WORK}/airupnp.xz"
xz -9e --lzma2=dict=2MiB --check=crc32 -c "${WORK}/aircast-linux-aarch64-static" > "${WORK}/aircast.xz"

pack_variant() {
  local variant="$1"
  local manifest_src="$2"
  local include_cast="$3"
  local out_rpkg="$4"
  local stage="${WORK}/stage-${variant}"
  rm -rf "$stage"
  mkdir -p "${stage}/bin" "${stage}/scripts" "${stage}/assets"
  cp "$manifest_src" "${stage}/manifest.json"
  cp "${ROOT}/ui-schema.json" "${stage}/ui-schema.json"
  cp "${ROOT}/LICENSE" "${stage}/LICENSE"
  cp "${ROOT}/THIRD_PARTY_NOTICES.md" "${stage}/THIRD_PARTY_NOTICES.md"
  cp "${ROOT}/assets/icon.svg" "${stage}/assets/icon.svg"
  cp "${ROOT}/bin/run.sh" "${stage}/bin/run.sh"
  cp "${ROOT}/scripts/rescan.sh" "${stage}/scripts/rescan.sh"
  chmod 0755 "${stage}/bin/run.sh" "${stage}/scripts/rescan.sh"
  cp "${WORK}/airconnect-ctl.xz" "${stage}/bin/airconnect-ctl.xz"
  cp "${WORK}/airupnp.xz" "${stage}/bin/airupnp.xz"
  if [ "$include_cast" = "yes" ]; then
    cp "${WORK}/aircast.xz" "${stage}/bin/aircast.xz"
  fi

  echo "==> 5. Linting & packing ${variant} -> ${out_rpkg}"
  "$RPKG_BIN" lint -dir "$stage"
  if [ -n "$KEY_PATH" ]; then
    "$RPKG_BIN" pack -format tar -dir "$stage" -key "$KEY_PATH" -out "$out_rpkg"
  else
    "$RPKG_BIN" pack -format tar -dir "$stage" -out "$out_rpkg"
  fi

  if [ -n "$PUB_PATH" ]; then
    echo "==> 6. Dual-verifying ${variant} (Go rpkg + Python verify_rpkg.py)"
    "$RPKG_BIN" verify -in "$out_rpkg" -pub "$PUB_PATH"
    python3 -I "${ZTEPLUS_DIR}/tools/verify_rpkg.py" --in "$out_rpkg" --pub "$PUB_PATH"
  else
    "$RPKG_BIN" verify -in "$out_rpkg"
    python3 -I "${ZTEPLUS_DIR}/tools/verify_rpkg.py" --in "$out_rpkg"
  fi
}

pack_variant "full" "${ROOT}/manifest.json" "yes" "${DIST}/airconnect-arm64.rpkg"
pack_variant "slim" "${ROOT}/manifest.slim.json" "no"  "${DIST}/airconnect-arm64-slim.rpkg"

if [ -n "$PUB_PATH" ]; then
  cp "$PUB_PATH" "${DIST}/airconnect.pub"
fi

(cd "$DIST" && shasum -a 256 airconnect-arm64.rpkg airconnect-arm64-slim.rpkg $([ -f airconnect.pub ] && echo airconnect.pub) > SHA256SUMS.txt)
echo "==> Done! Artifacts:"
ls -lh "$DIST"
cat "${DIST}/SHA256SUMS.txt"
