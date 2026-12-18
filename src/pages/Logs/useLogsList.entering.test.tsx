// 新行滑入（B4-6）：只对静默刷新（实时到达）且在第一页的新增行打 entering 标记；
// 首次加载 / 翻页 / 筛选切换不打；prefers-reduced-motion: reduce 时不打。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import { useLogsList } from "./useLogsList";
import type { ProxyLogSummary } from "../../services/api";

const m = vi.hoisted(() => ({
  listFiltered: vi.fn(),
  countByStatus: vi.fn(),
  onUpdate: vi.fn<(cb: () => void, debounceMs?: number) => () => void>(),
}));
vi.mock("../../services/api", () => ({
  proxyLogApi: { listFiltered: m.listFiltered, countByStatus: m.countByStatus, clear: vi.fn(), cleanupExpired: vi.fn() },
  onProxyLogUpdated: m.onUpdate,
}));

let updateCb: (() => void) | null = null;
const filterA = { a: 1 } as never;
const filterB = { b: 1 } as never;
const row = (id: number) => ({ id: String(id), group_key: "g", model: "m", status_code: 200, duration_ms: 1, created_at: 0 }) as unknown as ProxyLogSummary;

function mockMatchMedia(reduce: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: reduce && q.includes("reduce"), media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }));
}

beforeEach(() => {
  vi.clearAllMocks();
  updateCb = null;
  mockMatchMedia(false);
  m.onUpdate.mockImplementation((cb) => { updateCb = cb; return () => {}; });
  m.listFiltered.mockResolvedValue({ items: [row(1), row(2)], has_more: false });
  m.countByStatus.mockResolvedValue({ total: 2, success: 2, failed: 0 });
});
afterEach(() => { vi.unstubAllGlobals(); });

describe("useLogsList — enteringIds", () => {
  it("首次加载不标记；实时刷新新增的行被标记，已有行不标记", async () => {
    const { result } = renderHook(() => useLogsList(filterA, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.enteringIds.size).toBe(0);
    m.listFiltered.mockResolvedValue({ items: [row(3), row(1), row(2)], has_more: false });
    await act(async () => { updateCb!(); });
    await waitFor(() => expect(result.current.logs).toHaveLength(3));
    expect([...result.current.enteringIds]).toEqual(["3"]);
  });

  it("标记在动画时长后清除", async () => {
    const { result } = renderHook(() => useLogsList(filterA, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      m.listFiltered.mockResolvedValue({ items: [row(3), row(1), row(2)], has_more: false });
      await act(async () => { updateCb!(); });
      await waitFor(() => expect(result.current.enteringIds.size).toBe(1));
      await act(async () => { await vi.advanceTimersByTimeAsync(600); });
      expect(result.current.enteringIds.size).toBe(0);
    } finally { vi.useRealTimers(); }
  });

  it("筛选切换（非静默加载）出现的行不标记", async () => {
    const { result, rerender } = renderHook(({ f }: { f: never }) => useLogsList(f, false), { initialProps: { f: filterA } });
    await waitFor(() => expect(result.current.loading).toBe(false));
    m.listFiltered.mockResolvedValue({ items: [row(7), row(8)], has_more: false });
    rerender({ f: filterB });
    await waitFor(() => expect(result.current.logs.map((l) => l.id)).toEqual(["7", "8"]));
    expect(result.current.enteringIds.size).toBe(0);
  });

  it("翻页（offset>0）的实时刷新不标记", async () => {
    const { result } = renderHook(() => useLogsList(filterA, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    act(() => { result.current.setOffset(20); });
    await waitFor(() => expect(m.listFiltered).toHaveBeenLastCalledWith(filterA, 20, 20));
    await waitFor(() => expect(result.current.loading).toBe(false));
    m.listFiltered.mockResolvedValue({ items: [row(30), row(1), row(2)], has_more: false });
    await act(async () => { updateCb!(); });
    await waitFor(() => expect(result.current.logs).toHaveLength(3));
    expect(result.current.enteringIds.size).toBe(0);
  });

  it("prefers-reduced-motion: reduce 时不标记（直接出现）", async () => {
    mockMatchMedia(true);
    const { result } = renderHook(() => useLogsList(filterA, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    m.listFiltered.mockResolvedValue({ items: [row(3), row(1), row(2)], has_more: false });
    await act(async () => { updateCb!(); });
    await waitFor(() => expect(result.current.logs).toHaveLength(3));
    expect(result.current.enteringIds.size).toBe(0);
  });
});
