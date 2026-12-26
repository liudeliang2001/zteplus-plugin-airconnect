#!/bin/sh
set -eu
RT_DIR="${RPKG_RUNTIME_DIR:-/tmp/airconnect}"
PORT="${RPKG_ADMIN_PORT:-}"
if [ -z "$PORT" ] && [ -f "${RT_DIR}/admin.port" ]; then
  PORT="$(cat "${RT_DIR}/admin.port" 2>/dev/null || true)"
fi
if [ -z "$PORT" ]; then
  echo "AirConnect 未运行或管理端口未就绪" >&2
  exit 1
fi

URL="http://127.0.0.1:${PORT}/api/rescan"
if command -v curl >/dev/null 2>&1; then
  curl -fsS -m 10 -X POST "$URL"
elif command -v wget >/dev/null 2>&1; then
  wget -qO- --post-data="" -T 10 "$URL"
else
  echo "缺少 curl/wget，请在 AirConnect 界面点击重新扫描" >&2
  exit 1
fi
