import { describe, it, expect, vi } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";

const api = vi.hoisted(() => ({ summary: vi.fn(), query: vi.fn() }));
vi.mock("../services/api", () => ({ alertsApi: { summary: api.summary }, statsApi: { query: api.query } }));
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
});
