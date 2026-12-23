#!/usr/bin/env bash
# Go 版 vs 冻结版 Rust v0.1.22 转发性能复测。用法：bash run.sh [--smoke]
set -uo pipefail
unset HTTP_PROXY HTTPS_PROXY ALL_PROXY http_proxy https_proxy all_proxy
export MISE_OFFLINE=1 MISE_EXEC_AUTO_INSTALL=0  # mise shim（python3 等）不联网、不自动装
H="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO="$(cd "$H/../../.." && pwd)"
OUT="$REPO/.tmp/go-24"
[ "${1:-}" = --smoke ] && OUT="$OUT/smoke"
mkdir -p "$OUT"
: > "$OUT/run.log"
finish() { echo "$(date '+%F %T') RUN_DONE EXIT=$1" | tee -a "$OUT/run.log"; exit "$1"; }
avail=$(df -g "$REPO" | awk 'NR==2{print $4}')
if [ "$avail" -lt 10 ]; then echo "refuse: free disk ${avail}G < 10G" | tee -a "$OUT/run.log"; finish 1; fi
ulimit -n 10240 || finish 1
# caffeinate -i：无人值守期间不让整机睡眠，随脚本退出
/usr/bin/caffeinate -i python3 -I "$H/driver.py" "$OUT" "$@" 2>&1 | tee "$OUT/console.log"
finish "${PIPESTATUS[0]}"
