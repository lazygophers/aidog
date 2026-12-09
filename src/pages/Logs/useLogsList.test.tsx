// useLogsList 覆盖率测试（批次 10）：分页加载 / 陈旧轮次守卫 / 静默刷新 / 清空与过期清理。
// api 全 mock；onProxyLogUpdated 捕获订阅回调供触发。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import { useLogsList } from "./useLogsList";
import { proxyLogApi, onProxyLogUpdated, type ProxyLogSummary } from "../../services/api";

const m = vi.hoisted(() => ({
  listFiltered: vi.fn(),
  countByStatus: vi.fn(),
  clear: vi.fn(),
  cleanupExpired: vi.fn(),
  onUpdate: vi.fn<(cb: () => void, debounceMs?: number) => () => void>(),
}));

vi.mock("../../services/api", () => ({
  proxyLogApi: { listFiltered: m.listFiltered, countByStatus: m.countByStatus, clear: m.clear, cleanupExpired: m.cleanupExpired },
  onProxyLogUpdated: m.onUpdate,
}));

let updateCb: (() => void) | null = null;
const noopFilter = {} as any;

const row = (id: number): ProxyLogSummary => ({ id: String(id), group_key: "g", model: "m", status_code: 200, duration_ms: 1, created_at: 0 }) as unknown as ProxyLogSummary;

beforeEach(() => {
  vi.clearAllMocks();
  updateCb = null;
  m.onUpdate.mockImplementation((cb) => { updateCb = cb; return () => {}; });
  m.listFiltered.mockResolvedValue({ items: [row(1)], has_more: true });
  m.countByStatus.mockResolvedValue({ total: 1234, success: 1200, failed: 34 });
});

describe("useLogsList", () => {
  it("初始加载：loading 收尾、logs/hasMore 写入", async () => {
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    expect(result.current.loading).toBe(true);
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(result.current.logs).toHaveLength(1);
    expect(result.current.hasMore).toBe(true);
    expect(m.listFiltered).toHaveBeenCalledWith(noopFilter, 20, 0);
  });

  it("陈旧轮次丢弃：后发响应不被旧响应覆盖", async () => {
    let resolveA: (v: any) => void;
    m.listFiltered.mockImplementationOnce(() => new Promise((res) => { resolveA = res; }));
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    // 第二轮 load（新 seq）先返回
    await act(async () => { await result.current.load(); });
    expect(result.current.logs).toHaveLength(1);
    // 旧轮迟到：seq 已推进 → 不覆盖
    await act(async () => { resolveA!({ items: [row(9), row(9)], has_more: true }); });
    expect(result.current.logs).toHaveLength(1);
  });

  it("加载失败：console.error 且 loading 收尾", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    m.listFiltered.mockRejectedValueOnce(new Error("boom"));
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    expect(errSpy).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("静默刷新：不动 loading；事件回调触发 load(true)", async () => {
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    m.listFiltered.mockResolvedValueOnce({ items: [row(2), row(3)], has_more: false });
    act(() => { updateCb?.(); });
    expect(m.listFiltered).toHaveBeenLastCalledWith(noopFilter, 20, 0);
    await waitFor(() => expect(result.current.logs).toHaveLength(2));
    // 静默路径从不把 loading 置回 true（初始 false 之后保持 false）
    expect(result.current.loading).toBe(false);
    expect(m.onUpdate).toHaveBeenCalledWith(expect.any(Function), 500);
  });

  it("handleClear 成功：清确认关、offset 归零、重拉", async () => {
    m.clear.mockResolvedValue(undefined);
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    act(() => { result.current.setShowClearConfirm(true); result.current.setOffset(40); });
    await act(async () => { await result.current.handleClear(); });
    expect(m.clear).toHaveBeenCalled();
    expect(result.current.showClearConfirm).toBe(false);
    expect(result.current.offset).toBe(0);
    expect(m.listFiltered).toHaveBeenLastCalledWith(noopFilter, 20, 0);
  });

  it("handleClear 失败：console.error 不抛", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    m.clear.mockRejectedValueOnce(new Error("boom"));
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(result.current.loading).toBe(false));
    await act(async () => { await result.current.handleClear(); });
    expect(errSpy).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("handleCleanupExpired 成功：提示语 3 秒后清；失败静默", async () => {
    vi.useFakeTimers();
    try {
      m.cleanupExpired.mockResolvedValue(undefined);
      const { result } = renderHook(() => useLogsList(noopFilter, false));
      await act(async () => { await vi.runOnlyPendingTimersAsync(); });
      await act(async () => { await result.current.handleCleanupExpired(); });
      expect(result.current.cleanupMessage).toBe("Expired logs cleaned up");
      expect(result.current.offset).toBe(0);
      act(() => { vi.advanceTimersByTime(3000); });
      expect(result.current.cleanupMessage).toBe("");
      // 失败分支
      m.cleanupExpired.mockRejectedValueOnce(new Error("boom"));
      const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
      await act(async () => { await result.current.handleCleanupExpired(); });
      expect(errSpy).toHaveBeenCalled();
      errSpy.mockRestore();
    } finally {
      vi.useRealTimers();
    }
  });

  it("pageSize / hasFilter / filter 变更 → offset 归零并重拉", async () => {
    const { result, rerender } = renderHook(({ filter, has }: { filter: any; has: boolean }) => useLogsList(filter, has), {
      initialProps: { filter: noopFilter, has: false },
    });
    await waitFor(() => expect(result.current.loading).toBe(false));
    act(() => { result.current.setOffset(99); result.current.setPageSize(50); });
    expect(result.current.offset).toBe(0);
    act(() => { result.current.setOffset(99); });
    const nextFilter = { sources: ["hook"] } as any;
    rerender({ filter: nextFilter, has: true });
    expect(result.current.offset).toBe(0);
    // filter 变更触发 reload：最新一次调用带新 filter 与新 pageSize
    await waitFor(() => expect(m.listFiltered).toHaveBeenLastCalledWith(nextFilter, 50, 0));
  });
});

describe("useLogsList — 状态计数（G2）", () => {
  it("counts 取 proxy_log_count_by_status(activeFilter)；接口失败 → counts 为 null，不影响列表", async () => {
    const { result } = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(result.current.counts).toEqual({ total: 1234, success: 1200, failed: 34 }));
    expect(m.countByStatus).toHaveBeenCalledWith(noopFilter);
    m.countByStatus.mockRejectedValue(new Error("x"));
    const r2 = renderHook(() => useLogsList(noopFilter, false));
    await waitFor(() => expect(r2.result.current.loading).toBe(false));
    expect(r2.result.current.logs).toHaveLength(1);
    expect(r2.result.current.counts).toBeNull();
  });
});
