// 行内实时数据：冷却 / 额度窗口水位 / 限频占用（三个只读 RPC，按需拉取，20 秒刷新）。
// 缺方法或 RPC 失败一律静默（该格渲染空态），不阻断行渲染。
import { useEffect, useState } from "react";
import { platformApi } from "../../services/api";
import type { PlatformHealthDetail, PlatformQuotaWindowLevel, PlatformRateOccupancy } from "../../services/api";

export interface RowLive {
  health: PlatformHealthDetail | null;
  windows: PlatformQuotaWindowLevel[];
  occ: PlatformRateOccupancy[];
}

const EMPTY: RowLive = { health: null, windows: [], occ: [] };
const REFRESH_MS = 20000;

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
    const timer = setInterval(() => { void load(); }, REFRESH_MS);
    return () => { alive = false; clearInterval(timer); };
  }, [platformId, needWindows, needOcc]);
  return live;
}
