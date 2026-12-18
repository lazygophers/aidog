// 首页 proxy-log-updated 重拉节流（B4-4）：用真实 hub 的防抖，连发 10 次事件（间隔 1s），数 loadFlow 次数。
import { describe, it, expect, vi } from "vitest";
import { render, waitFor, act } from "@testing-library/react";

const tp = vi.hoisted(() => ({ handlers: [] as ((e: { payload: unknown }) => void)[] }));
vi.mock("../services/transport", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/transport")>()),
  listen: vi.fn(async (_e: string, cb: (e: { payload: unknown }) => void) => { tp.handlers.push(cb); return () => {}; }),
}));

vi.mock("../services/api", async () => {
  const actual = await vi.importActual<typeof import("../services/api")>("../services/api");
  const result = { overview: {}, buckets: [], dimension_data: [], available_models: [], series: [] };
  return {
    ...actual,
    trayConfigApi: { ...actual.trayConfigApi, todayStats: vi.fn(async () => null) },
    platformApi: { ...actual.platformApi, list: vi.fn(async () => []), errorStatus: vi.fn(async () => []) },
    statsApi: { ...actual.statsApi, query: vi.fn(async () => result) },
    proxyLogApi: { ...actual.proxyLogApi, listFiltered: vi.fn(async () => ({ items: [], has_more: false })) },
    groupFlowApi: { ...actual.groupFlowApi, flow: vi.fn(async () => []) },
  };
});

import { Home } from "./Home";
import { groupFlowApi } from "../services/api";

describe("Home · 事件重拉节流", () => {
  it("连发 10 次事件（间隔 1s）只重拉 1 次", async () => {
    Object.defineProperty(document, "hidden", { value: false, configurable: true });
    render(<Home onNavigate={() => {}} />);
    await waitFor(() => expect(groupFlowApi.flow).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(tp.handlers.length).toBeGreaterThan(0));
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const before = vi.mocked(groupFlowApi.flow).mock.calls.length;
      for (let i = 0; i < 10; i++) {
        tp.handlers.forEach((hd) => hd({ payload: 1 }));
        await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
      }
      await act(async () => { await vi.advanceTimersByTimeAsync(2500); });
      expect(vi.mocked(groupFlowApi.flow).mock.calls.length - before).toBe(1);
    } finally { vi.useRealTimers(); }
  });
});
