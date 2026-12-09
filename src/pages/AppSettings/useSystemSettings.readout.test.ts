// 设置·系统读数：代理启动时刻（proxy_status_detail）与今日请求数（stats_query 今日 overview）。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import {
  proxyApi, proxyLogApi, proxyTimeoutApi, builtinToolCompatGlobalApi, appLogApi,
  statsApi, statsSettingsApi, autoUpdateApi,
} from "../../services/api";
import { useSystemSettings } from "./useSystemSettings";

vi.mock("../../services/platform", () => ({ getAppVersion: () => Promise.resolve("") }));

function spyAll() {
  vi.spyOn(proxyApi, "getSettings").mockResolvedValue({ port: 9890 } as never);
  vi.spyOn(proxyApi, "status").mockResolvedValue(true);
  vi.spyOn(proxyApi, "getAutolaunch").mockResolvedValue(false);
  vi.spyOn(proxyApi, "getProxyClientSettings").mockRejectedValue(new Error("skip"));
  vi.spyOn(proxyLogApi, "getSettings").mockRejectedValue(new Error("skip"));
  vi.spyOn(proxyTimeoutApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(builtinToolCompatGlobalApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(appLogApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(statsSettingsApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(autoUpdateApi, "get").mockRejectedValue(new Error("skip"));
}

describe("useSystemSettings 读数数据源", () => {
  beforeEach(() => { spyAll(); vi.spyOn(console, "error").mockImplementation(() => {}); });
  afterEach(() => vi.restoreAllMocks());

  it("启动时刻取 proxy_status_detail.started_at_ms，今日请求取今日 stats overview", async () => {
    const at = Date.now() - 3_723_000;
    vi.spyOn(proxyApi, "statusDetail").mockResolvedValue({ running: true, port: 9890, started_at_ms: at });
    const q = vi.spyOn(statsApi, "query").mockResolvedValue({ overview: { total_requests: 1234 }, buckets: [] } as never);
    const { result } = renderHook(() => useSystemSettings());
    await waitFor(() => expect(result.current.startedAtMs).toBe(at));
    await waitFor(() => expect(result.current.todayRequests).toBe(1234));
    const arg = q.mock.calls[0][0];
    expect(new Date(arg.start as number).getHours()).toBe(0);
  });

  it("未运行（started_at_ms=0）或命令失败 → null 占位", async () => {
    vi.spyOn(proxyApi, "statusDetail").mockResolvedValue({ running: false, port: 9890, started_at_ms: 0 });
    vi.spyOn(statsApi, "query").mockRejectedValue(new Error("x"));
    const { result } = renderHook(() => useSystemSettings());
    await waitFor(() => expect(proxyApi.statusDetail).toHaveBeenCalled());
    await waitFor(() => expect(statsApi.query).toHaveBeenCalled());
    expect(result.current.startedAtMs).toBeNull();
    expect(result.current.todayRequests).toBeNull();
  });
});
