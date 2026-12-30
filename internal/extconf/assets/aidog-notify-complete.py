#!/usr/bin/env python3
# /// script
# requires-python = ">=3.8"
# dependencies = []
# ///
# aidog notification hook — auto-generated. Do not edit.
# 触发 aidog 系统通知（POST /api/notify）。
# Claude Code: hooks.Stop / hooks.Notification 调用（stdin 为事件 JSON，忽略）。
# Codex: notify 调用（$1 为事件 JSON，取 thread-id）。
import json
import os
import sys
import urllib.request


def main() -> None:
    base = os.environ.get("ANTHROPIC_BASE_URL", "")
    token = os.environ.get("ANTHROPIC_AUTH_TOKEN", "")
    if not base or not token:
        return

    # 从 base_url 推导代理根：依次去掉末尾 /proxy 及版本前缀（/v1 等），再拼 /api/notify。
    # 顺序剥离（镜像旧 bash root%/proxy → root%/v1 → root%/api/paas/v4）。
    root = base.rstrip("/")
    for suffix in ("/proxy", "/v1", "/api/paas/v4"):
        if root.endswith(suffix):
            root = root[: -len(suffix)]
    url = root + "/api/notify"

    vars_map = {"project": os.path.basename(os.getcwd())}
    # Codex notify：事件 JSON 在 argv[1]，取 thread-id 供内核解析线程名；Claude Code 无参数，跳过。
    try:
        thread_id = json.loads(sys.argv[1]).get("thread-id")
        if isinstance(thread_id, str) and thread_id:
            vars_map["thread_id"] = thread_id
    except Exception:
        pass
    body = json.dumps({"type": "task_complete", "vars": vars_map}).encode("utf-8")

    req = urllib.request.Request(
        url,
        data=body,
        method="POST",
        headers={
            "Authorization": "Bearer " + token,
            "Content-Type": "application/json",
        },
    )
    try:
        urllib.request.urlopen(req, timeout=5).read()
    except Exception:
        pass


if __name__ == "__main__":
    try:
        main()
    except Exception:
        pass
    sys.exit(0)
