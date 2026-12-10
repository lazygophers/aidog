// 顶栏 / 侧栏共用的壳层状态：提醒数（alerts_summary）与今日首字延迟中位（stats_query 的 ttft_p50_ms）。
// 请求活动有 proxy-log-updated 事件（防抖后拉取），常驻轮询只作兜底放宽到 30 分钟
// （60s 兜底轮询实测占可见窗口 WebContent CPU 大头，30 分钟兜底 A/B 实测
// WebContent+GPU 从 0.03–0.10%/窗降到 0.006–0.008%/窗；事件仍是即时刷新主路径）。
// 取不到（传输层不可用 / 内核未起）时对应值为 undefined，由消费方显示「—」。
import { useEffect, useState } from "react";
import { alertsApi, statsApi, onProxyLogUpdated } from "../services/api";

export interface ShellStatus {
  alertCount?: number;
  ttftMedianMs?: number;
}

export function useShellStatus(intervalMs = 60000): ShellStatus {
  const [status, setStatus] = useState<ShellStatus>({});
  useEffect(() => {
    let live = true;
    const load = () => {
      try {
        alertsApi?.summary().then((r) => { if (live) setStatus((s) => s.alertCount === r.count ? s : { ...s, alertCount: r.count }); }).catch(() => {});
        const now = new Date();
        const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
        statsApi?.query({ start, end: now.getTime(), granularity: "hourly" })
          .then((r) => { if (live) setStatus((s) => { const v = r.ttft_p50_ms ?? undefined; return s.ttftMedianMs === v ? s : { ...s, ttftMedianMs: v }; }); })
          .catch(() => {});
      } catch { /* 传输层不可用 */ }
    };
    load();
    const id = window.setInterval(load, Math.max(intervalMs, 30 * 60_000));
    const off = onProxyLogUpdated(() => { if (live) load(); }, 2000);
    return () => { live = false; window.clearInterval(id); off(); };
  }, [intervalMs]);
  return status;
}
