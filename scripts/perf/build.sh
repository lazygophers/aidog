#!/usr/bin/env bash
# 构建 release aidog-kernel → $KERNEL_BIN（缺省 .tmp/go-bin/aidog-kernel）
set -euo pipefail; source "$(dirname "$0")/env.sh"
sh "$REPO/scripts/go-build.sh" ./cmd/aidog-kernel "$KERNEL_BIN"
ls -la "$KERNEL_BIN"
