// useGroupData 就近测试：错误分支（load / loadMore / silentReload / refreshSingleGroup）、
// refreshStats 的 patchDetails 增量合并、sentinel IntersectionObserver 触发 loadMore。
// 依赖 API 全 mock；IntersectionObserver 用可控行为 stub。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";

const h = vi.hoisted(() => ({
  listPaged: vi.fn(),
  groupGet: vi.fn(),
  statsAll: vi.fn(),
  lastRequests: vi.fn(),
  platList: vi.fn(),
  proxySettings: vi.fn(),
  onProxyLogUpdated: vi.fn(),
}));

const tp = vi.hoisted(() => ({ handlers: [] as ((e: { payload: unknown }) => void)[] }));
vi.mock("../../services/transport", () => ({
  invoke: vi.fn(),
  listen: vi.fn(async (_e: string, cb: (e: { payload: unknown }) => void) => { tp.handlers.push(cb); return () => {}; }),
}));

vi.mock("../../services/api", () => ({
  groupDetailApi: { listPaged: h.listPaged, get: h.groupGet },
  groupUsageApi: { statsAll: h.statsAll, lastRequests: h.lastRequests },
  platformApi: { list: h.platList },
  proxyApi: { getSettings: h.proxySettings },
  onProxyLogUpdated: h.onProxyLogUpdated,
}));
vi.mock("../../utils/balanceCurrency", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../utils/balanceCurrency")>()),
  refreshBalanceCurrenciesThrottled: vi.fn(async () => undefined),
}));
vi.mock("../../utils/displayCurrency", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../utils/displayCurrency")>();
  return { ...actual, useDisplayCurrency: () => ({}) };
});

import { useGroupData } from "./useGroupData";
import type { Platform, GroupDetail } from "../../services/api";

const plat = (id: number, status = "enabled"): Platform =>
  ({ id, name: `P${id}`, platform_type: "openai", base_url: "https://x.test", status, enabled: true, models: {}, available_models: [], extra: "{}" } as never as Platform);

const detail = (id: number, platforms: Platform[]): GroupDetail =>
  ({
    group: { id, name: `G${id}`, group_key: `k${id}`, routing_mode: "failover", is_default: false },
    platforms: platforms.map((platform, i) => ({ platform, priority: i + 1, weight: 1, level_priority: 5 })),
    model_mappings: [],
  }) as unknown as GroupDetail;

// IntersectionObserver stub：记录回调，测试手动触发 isIntersecting
let ioCallback: ((entries: { isIntersecting: boolean }[]) => void) | null = null;
class IOStub {
  constructor(cb: (entries: { isIntersecting: boolean }[]) => void) {
    ioCallback = cb;
  }
  observe() {}
  disconnect() { ioCallback = null; }
  unobserve() {}
}

beforeEach(() => {
  vi.clearAllMocks();
  h.statsAll.mockResolvedValue({});
  h.lastRequests.mockResolvedValue({});
  h.proxySettings.mockResolvedValue({ port: 9890 });
  h.onProxyLogUpdated.mockReturnValue(undefined);
  h.platList.mockResolvedValue([plat(11)]);
  h.listPaged.mockImplementation(async (offset: number) => (offset === 0 ? [detail(1, [plat(11)])] : []));
  vi.stubGlobal("IntersectionObserver", IOStub as unknown);
});

afterEach(() => {
  vi.unstubAllGlobals();
  ioCallback = null;
});

describe("useGroupData · 事件重拉节流（B4-4）", () => {
  it("连发 10 次事件（间隔 1s）只重拉 1 次", async () => {
    Object.defineProperty(document, "hidden", { value: false, configurable: true });
    const { onProxyLogUpdated: hub } = await vi.importActual<typeof import("../../services/api/proxy")>("../../services/api/proxy");
    h.onProxyLogUpdated.mockImplementation((cb: () => void, ms?: number) => hub(cb, ms));
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    await waitFor(() => expect(tp.handlers.length).toBeGreaterThan(0));
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const before = h.platList.mock.calls.length;
      for (let i = 0; i < 10; i++) {
        tp.handlers.forEach((hd) => hd({ payload: 1 }));
        await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
      }
      await act(async () => { await vi.advanceTimersByTimeAsync(2500); });
      expect(h.platList.mock.calls.length - before).toBe(1);
    } finally { vi.useRealTimers(); }
  });
});

describe("useGroupData", () => {
  it("mount load 填充 details / platforms / proxyBaseUrl", async () => {
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.details).toHaveLength(1);
    expect(result.current.platforms.map(p => p.id)).toEqual([11]);
    expect(result.current.proxyBaseUrl).toBe("http://127.0.0.1:9890/proxy");
  });

  it("platformApi.list 失败 → load catch（console.error + loading 复位）", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    h.platList.mockRejectedValue(new Error("plat-boom"));
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    expect(result.current.loading).toBe(false);
    expect(result.current.details).toHaveLength(0);
    errSpy.mockRestore();
  });

  it("refreshStats 把后台变更的状态 merge 进已加载组（patchDetails changed 分支）", async () => {
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    h.platList.mockResolvedValue([{ ...plat(11), status: "disabled", enabled: false }]);
    await act(async () => { await result.current.refreshStats(); });
    expect(result.current.details[0].platforms[0].platform.status).toBe("disabled");
    expect(result.current.details[0].platforms[0].platform.enabled).toBe(false);
  });

  it("silentReload 失败 → catch 记 error", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    h.platList.mockRejectedValue(new Error("silent-boom"));
    await act(async () => { await result.current.silentReload(); });
    expect(errSpy).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("refreshSingleGroup：get 抛错 → console.error + silentReload 回退", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    h.platList.mockResolvedValue([plat(11)]);
    h.groupGet.mockRejectedValue(new Error("single-boom"));
    await act(async () => { await result.current.refreshSingleGroup(1); });
    expect(errSpy).toHaveBeenCalled();
    // silentReload 回退后 details 仍在
    await waitFor(() => expect(result.current.details).toHaveLength(1));
    errSpy.mockRestore();
  });

  it("sentinel IO intersect 触发 loadMore；第二页失败 → console.error + loadingMore 复位", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const { result } = renderHook(() => useGroupData());
    await waitFor(() => expect(result.current.loading).toBe(false));
    // 第一页只有 1 组 < PAGE_SIZE → hasMore=false，sentinel effect 不挂 IO
    expect(result.current.hasMore).toBe(false);
    // 强制 hasMore 场景：第一页满 12 组（PAGE_SIZE=12）→ hasMore=true
    h.listPaged.mockImplementation(async (offset: number) =>
      offset === 0
        ? Array.from({ length: 12 }, (_, i) => detail(i + 1, []))
        : Promise.reject(new Error("loadmore-boom")));
    // 挂上 sentinel 元素，再跑一次 load 让 loading 翻转 → effect 重挂 IO
    act(() => {
      (result.current.sentinelRef as { current: unknown }).current = document.createElement("div");
    });
    await act(async () => { await result.current.load(); });
    await waitFor(() => expect(result.current.hasMore).toBe(true));
    await waitFor(() => expect(ioCallback).not.toBeNull());
    await act(async () => { ioCallback?.([{ isIntersecting: true }]); });
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    expect(result.current.loadingMore).toBe(false);
    errSpy.mockRestore();
  });
});
