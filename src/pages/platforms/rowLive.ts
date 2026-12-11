// 行内实时数据：冷却 / 额度窗口水位 / 限频占用（三个只读 RPC，按需拉取）。
// 请求活动有 proxy-log-updated 事件（共享 listener，防抖 2s 合并突发），常驻轮询
// 只作兜底放宽到 60 秒（20s 轮询实测占平台页可见窗口常驻 CPU；验收线 0.01%/分钟
// 下常驻周期唤醒都超线）。缺方法或 RPC 失败一律静默（该格渲染空态），不阻断行渲染。
import { useEffect, useState } from "react";
import { platformApi, onProxyLogUpdated } from "../../services/api";
import type { PlatformHealthDetail, PlatformQuotaWindowLevel, PlatformRateOccupancy } from "../../services/api";

export interface RowLive {
  health: PlatformHealthDetail | null;
  windows: PlatformQuotaWindowLevel[];
  occ: PlatformRateOccupancy[];
}

const EMPTY: RowLive = { health: null, windows: [], occ: [] };
const REFRESH_MS = 60000;

export function useRowLive(platformId: number, needWindows: boolean, needOcc: boolean): RowLive {
  const [live, setLive] = useState<RowLive>(EMPTY);
  useEffect(() => {
    let alive = true;
    const safe = async <T,>(f: (() => Promise<T>) | undefined, fallback: T): Promise<T> => {
      try { return f ? ((await f()) ?? fallback) : fallback; } catch { return fallback; }
    };
    const load = async () => {
      if (typeof document !== "undefined" && document.hidden) return;
      const [health, windows, occ] = await Promise.all([
        safe(() => platformApi.healthDetail(platformId), null as PlatformHealthDetail | null),
        needWindows ? safe(() => platformApi.quotaWindowLevels(platformId), [] as PlatformQuotaWindowLevel[]) : Promise.resolve([] as PlatformQuotaWindowLevel[]),
        needOcc ? safe(() => platformApi.rateOccupancy(platformId), [] as PlatformRateOccupancy[]) : Promise.resolve([] as PlatformRateOccupancy[]),
      ]);
      if (alive) setLive({ health, windows: Array.isArray(windows) ? windows : [], occ: Array.isArray(occ) ? occ : [] });
    };
    void load();
    // 页面隐藏时连定时器一起停（load 的 hidden 早退省的是 RPC，省不掉 JS 醒来），
    // 恢复可见立即补拉一次再续，照 Stats.tsx 的 visibilitychange 形态。
    let timer: ReturnType<typeof setInterval> | undefined;
    const start = () => { if (!timer) timer = setInterval(() => { void load(); }, REFRESH_MS); };
    const stop = () => { if (timer) { clearInterval(timer); timer = undefined; } };
    const onVisibility = () => {
      if (document.hidden) stop();
      else { void load(); start(); }
    };
    document.addEventListener("visibilitychange", onVisibility);
    if (!document.hidden) start();
    const off = onProxyLogUpdated(() => { if (alive) void load(); }, 2000);
    return () => { alive = false; stop(); document.removeEventListener("visibilitychange", onVisibility); off(); };
  }, [platformId, needWindows, needOcc]);
  return live;
}
