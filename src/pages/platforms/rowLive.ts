// 行内实时数据：冷却 / 额度窗口水位 / 限频占用。全部平台共用一个模块级 store，由一次批量 RPC
// （platform_live_all）喂满，行只订阅自己 id 的切片：N 行挂载 = 1 次 RPC，不再每行 1~3 次。
// 请求活动有 proxy-log-updated 事件（共享 listener，防抖 2s 合并突发），常驻轮询只作兜底放宽到 60 秒
// （20s 轮询实测占平台页可见窗口常驻 CPU）。RPC 失败静默：保留上一份数据，该格渲染空态，不阻断行渲染。
import { useEffect, useSyncExternalStore } from "react";
import { platformApi, onProxyLogUpdated } from "../../services/api";
import type { PlatformHealthDetail, PlatformQuotaWindowLevel, PlatformRateOccupancy } from "../../services/api";

export interface RowLive {
  health: PlatformHealthDetail | null;
  windows: PlatformQuotaWindowLevel[];
  occ: PlatformRateOccupancy[];
}

const EMPTY: RowLive = { health: null, windows: [], occ: [] };
const REFRESH_MS = 60000;

const store = new Map<number, RowLive>();
const keys = new Map<number, string>();
const listeners = new Set<() => void>();
let subs = 0;
let scheduled = false;
let inflight = false;
let again = false;
let timer: ReturnType<typeof setInterval> | undefined;
let offLog: (() => void) | undefined;

async function load() {
  if (typeof document !== "undefined" && document.hidden) return;
  if (inflight) { again = true; return; }
  inflight = true;
  try {
    const items = (await platformApi.liveAll()) ?? [];
    let changed = false;
    for (const it of items) {
      const next: RowLive = {
        health: it.health ?? null,
        windows: Array.isArray(it.windows) ? it.windows : [],
        occ: Array.isArray(it.occupancy) ? it.occupancy : [],
      };
      const k = JSON.stringify(next);
      if (keys.get(it.platform_id) === k) continue; // 内容未变保引用：行不重渲染
      keys.set(it.platform_id, k);
      store.set(it.platform_id, next);
      changed = true;
    }
    if (changed) listeners.forEach((l) => l());
  } catch { /* 静默：保留旧数据 */ } finally {
    inflight = false;
    if (again) { again = false; schedule(); }
  }
}

/** 同一 tick 内的多次请求（行挂载、事件突发）合并为一次 RPC。 */
function schedule() {
  if (scheduled) return;
  scheduled = true;
  setTimeout(() => { scheduled = false; void load(); }, 0);
}

function onVisibility() {
  if (document.hidden) { if (timer) { clearInterval(timer); timer = undefined; } }
  else { schedule(); if (!timer) timer = setInterval(schedule, REFRESH_MS); }
}

function retain() {
  if (subs++ > 0) return;
  schedule();
  document.addEventListener("visibilitychange", onVisibility);
  if (!document.hidden) timer = setInterval(schedule, REFRESH_MS);
  offLog = onProxyLogUpdated(() => schedule(), 2000);
}

function release() {
  if (--subs > 0) return;
  subs = 0;
  if (timer) { clearInterval(timer); timer = undefined; }
  document.removeEventListener("visibilitychange", onVisibility);
  offLog?.(); offLog = undefined;
}

function subscribe(cb: () => void) { listeners.add(cb); return () => { listeners.delete(cb); }; }

export function useRowLive(platformId: number): RowLive {
  useEffect(() => {
    retain();
    // 新平台（store 里还没有它）：补一次批量取数
    if (!store.has(platformId)) schedule();
    return release;
  }, [platformId]);
  return useSyncExternalStore(subscribe, () => store.get(platformId) ?? EMPTY);
}

export function __resetRowLiveForTest() {
  store.clear(); keys.clear(); listeners.clear();
  scheduled = false; inflight = false; again = false;
  if (timer) clearInterval(timer);
  timer = undefined; offLog?.(); offLog = undefined; subs = 0;
}
