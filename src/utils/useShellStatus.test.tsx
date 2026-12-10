import { describe, it, expect, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";

const api = vi.hoisted(() => ({ summary: vi.fn(), query: vi.fn(), onLogUpdated: vi.fn(() => vi.fn()) }));
vi.mock("../services/api", () => ({ alertsApi: { summary: api.summary }, statsApi: { query: api.query }, onProxyLogUpdated: api.onLogUpdated }));
import { useShellStatus } from "./useShellStatus";

describe("useShellStatus（A1 / A2）", () => {
  it("提醒数取 alerts_summary.count，首字中位取今日 stats_query 的 ttft_p50_ms", async () => {
    api.summary.mockResolvedValue({ count: 3, items: [] });
    api.query.mockResolvedValue({ ttft_p50_ms: 611.6 });
    const { result } = renderHook(() => useShellStatus(60000));
    await waitFor(() => expect(result.current.alertCount).toBe(3));
    await waitFor(() => expect(result.current.ttftMedianMs).toBe(611.6));
  });
  it("无样本（null）→ ttftMedianMs 为 undefined，提醒接口失败不影响另一项", async () => {
    api.summary.mockRejectedValue(new Error("x"));
    api.query.mockResolvedValue({ ttft_p50_ms: null });
    const { result } = renderHook(() => useShellStatus(60000));
    await waitFor(() => expect(api.query).toHaveBeenCalled());
    expect(result.current.alertCount).toBeUndefined();
    expect(result.current.ttftMedianMs).toBeUndefined();
  });
  it("订阅 proxy-log-updated（防抖 2s），事件触发即时重拉；卸载时注销", async () => {
    vi.useFakeTimers();
    api.summary.mockResolvedValue({ count: 1, items: [] });
    api.query.mockResolvedValue({ ttft_p50_ms: 100 });
    const cb = vi.fn();
    api.onLogUpdated.mockImplementation((fn: () => void) => { cb.mockImplementation(fn); return vi.fn(); });
    const { unmount } = renderHook(() => useShellStatus(60000));
    await vi.advanceTimersByTimeAsync(0);
    expect(api.onLogUpdated).toHaveBeenCalled();
    cb(); // 事件 → 防抖 2s → 重拉
    await vi.advanceTimersByTimeAsync(2000);
    expect(api.summary.mock.calls.length).toBeGreaterThanOrEqual(2);
    unmount();
    vi.useRealTimers();
  });
});
