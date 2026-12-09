// 顶栏 / 侧栏共用的壳层状态：提醒数（alerts_summary）与今日首字延迟中位（stats_query 的 ttft_p50_ms）。
// 每 30 秒刷新；取不到（传输层不可用 / 内核未起）时对应值为 undefined，由消费方显示「—」。
import { useEffect, useState } from "react";
import { alertsApi, statsApi } from "../services/api";

export interface ShellStatus {
  alertCount?: number;
  ttftMedianMs?: number;
}

export function useShellStatus(intervalMs = 30000): ShellStatus {
  const [status, setStatus] = useState<ShellStatus>({});
  useEffect(() => {
    let live = true;
    const load = () => {
      try {
        alertsApi?.summary().then((r) => { if (live) setStatus((s) => ({ ...s, alertCount: r.count })); }).catch(() => {});
        const now = new Date();
        const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
        statsApi?.query({ start, end: now.getTime(), granularity: "hourly" })
          .then((r) => { if (live) setStatus((s) => ({ ...s, ttftMedianMs: r.ttft_p50_ms ?? undefined })); })
          .catch(() => {});
      } catch { /* 传输层不可用 */ }
    };
    load();
    const id = window.setInterval(load, intervalMs);
    return () => { live = false; window.clearInterval(id); };
  }, [intervalMs]);
  return status;
}
