// usePlatformQuota hook 全分支：三协议查询路由、有界并发池、入队/调度、手动刷新、resetForLoad。
// quotaApi / platformHasQuotaScript 全 mock，无出站。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";

const api = vi.hoisted(() => ({
  query: vi.fn(),
  queryNewapi: vi.fn(),
  queryDevin: vi.fn(),
}));
vi.mock("../../services/api", () => ({ quotaApi: api }));

const dom = vi.hoisted(() => ({
  hasScript: vi.fn(() => true),
}));
vi.mock("../../domains/platforms", () => ({
  QUOTA_CONCURRENCY: 2,
  platformHasQuotaScript: dom.hasScript,
}));

import { usePlatformQuota, getPrimaryBaseUrl } from "./usePlatformQuota";
import type { Platform, PlatformQuota } from "../../services/api";

const ok = (id: number, over: Partial<PlatformQuota> = {}): PlatformQuota =>
  ({ success: true, platform_id: id, ...over }) as PlatformQuota;

const plat = (over: Partial<Platform> = {}): Platform =>
  ({
    id: 1,
    name: "p1",
    platform_type: "openai",
    api_key: "k",
    base_url: "https://x.example",
    endpoints: [{ protocol: "openai", base_url: "https://x.example" }] as Platform["endpoints"],
    ...over,
  }) as Platform;

beforeEach(() => {
  api.query.mockReset().mockResolvedValue(ok(1));
  api.queryNewapi.mockReset().mockResolvedValue(ok(1));
  api.queryDevin.mockReset().mockResolvedValue(ok(1));
  dom.hasScript.mockReset().mockReturnValue(true);
});

describe("getPrimaryBaseUrl", () => {
  it("无 endpoints → 空串", () => {
    expect(getPrimaryBaseUrl("openai", undefined)).toBe("");
    expect(getPrimaryBaseUrl("openai", [])).toBe("");
  });
  it("命中主协议 endpoint → 其 base_url", () => {
    const eps = [
      { protocol: "anthropic", base_url: "https://a.example" },
      { protocol: "openai", base_url: "https://o.example" },
    ] as Platform["endpoints"];
    expect(getPrimaryBaseUrl("openai", eps)).toBe("https://o.example");
  });
  it("无主协议 → 第一个 endpoint；空元素回落空串", () => {
    const eps = [
      { protocol: "anthropic", base_url: "https://a.example" },
    ] as Platform["endpoints"];
    expect(getPrimaryBaseUrl("openai", eps)).toBe("https://a.example");
  });
});

describe("platformWantsQuota", () => {
  it("无 key / 无脚本 / 无任何 base_url → false；齐备 → true", () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    expect(result.current.platformWantsQuota(plat({ api_key: "" }))).toBe(false);
    dom.hasScript.mockReturnValue(false);
    expect(result.current.platformWantsQuota(plat())).toBe(false);
    dom.hasScript.mockReturnValue(true);
    expect(result.current.platformWantsQuota(plat({ endpoints: [], base_url: "" }))).toBe(false);
    expect(result.current.platformWantsQuota(plat())).toBe(true);
    expect(result.current.platformWantsQuota(plat({ base_url: "", endpoints: [{ protocol: "openai", base_url: "https://e.example" }] as Platform["endpoints"] }))).toBe(true);
  });
});

describe("fetchQuotaForPlatform", () => {
  it("openai → quotaApi.query；成功写 quotaMap；finally 清 pending", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    act(() => { result.current.setQuotaPending({ 1: true }); });
    await act(async () => { await result.current.fetchQuotaForPlatform(plat()); });
    expect(api.query).toHaveBeenCalledWith("https://x.example", "k", 1);
    expect(result.current.quotaMap[1]).toBeTruthy();
    expect(result.current.quotaPending[1]).toBeUndefined();
  });

  it("newapi / devin 分协议；失败静默吞掉只清 pending", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    api.queryNewapi.mockRejectedValue(new Error("boom"));
    await act(async () => { await result.current.fetchQuotaForPlatform(plat({ platform_type: "newapi", extra: "e" })); });
    expect(api.queryNewapi).toHaveBeenCalledWith("https://x.example", "k", "e", 1);
    expect(result.current.quotaMap[1]).toMatchObject({ success: false, error: "boom" });
    expect(result.current.quotaPending[1]).toBeUndefined();

    await act(async () => { await result.current.fetchQuotaForPlatform(plat({ platform_type: "devin" })); });
    expect(api.queryDevin).toHaveBeenCalledWith("https://x.example", "k", "", 1);
  });

  it("success=false 写入失败结果 + 标记 realId：旧快照不再顶在展示位", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    api.query.mockResolvedValue({ success: false, error: "HTTP 429" } as PlatformQuota);
    await act(async () => { await result.current.fetchQuotaForPlatform(plat()); });
    expect(result.current.quotaMap[1]).toMatchObject({ success: false, error: "HTTP 429" });
    expect(result.current.quotaRealIds[1]).toBe(true);
  });

  it("抛异常也写入失败结果：错误信息进 quotaMap", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    api.query.mockRejectedValue(new Error("network down"));
    await act(async () => { await result.current.fetchQuotaForPlatform(plat()); });
    expect(result.current.quotaMap[1]).toMatchObject({ success: false, error: "network down" });
    expect(result.current.quotaRealIds[1]).toBe(true);
  });
});

describe("入队与并发池", () => {
  it("未在 wantMap / 已调度 → 不入队；入队后消费清队列", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    const p = plat();
    // 未 resetForLoad，wantMap 空 → enqueue 忽略
    act(() => { result.current.enqueueQuota(p); });
    expect(api.query).not.toHaveBeenCalled();

    let got: ReturnType<typeof result.current.resetForLoad>;
    act(() => { got = result.current.resetForLoad([p]); });
    expect(got!.wantMap.get(1)).toBeTruthy();
    expect(result.current.quotaPending[1]).toBe(true);
    act(() => { result.current.enqueueQuota(p); });
    expect(result.current.quotaScheduledRef.current.has(1)).toBe(true);
    await waitFor(() => expect(result.current.quotaQueueRef.current.length).toBe(0));
    expect(api.query).toHaveBeenCalledTimes(1);
    // 已调度 → 第二次入队被去重
    act(() => { result.current.enqueueQuota(p); });
    expect(api.query).toHaveBeenCalledTimes(1);
  });

  it("并发上限 QUOTA_CONCURRENCY=2：池 worker 不超限", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    let inFlight = 0;
    let peak = 0;
    api.query.mockImplementation(async () => {
      inFlight++;
      peak = Math.max(peak, inFlight);
      await new Promise((r) => setTimeout(r, 5));
      inFlight--;
      return ok(1);
    });
    const list = [plat({ id: 1 }), plat({ id: 2 }), plat({ id: 3 }), plat({ id: 4 }), plat({ id: 5 })];
    // list 里各平台 platform_type 均为 openai、endpoints 同串 → resetForLoad wants 全部
    await act(async () => { result.current.resetForLoad(list); });
    act(() => { for (const p of list) result.current.enqueueQuota(p); });
    await waitFor(() => expect(result.current.quotaPoolActiveRef.current).toBe(0));
    expect(peak).toBeLessThanOrEqual(2);
    expect(api.query).toHaveBeenCalledTimes(5);
  });
});

describe("scheduleQuotaFor / resetForLoad", () => {
  it("不需要查的平台直接返回", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    dom.hasScript.mockReturnValue(false);
    act(() => { result.current.scheduleQuotaFor(plat()); });
    expect(api.query).not.toHaveBeenCalled();
    expect(result.current.quotaPending[1]).toBeUndefined();
  });

  it("编辑重查：已调度过先放行再入队", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    const p = plat();
    await act(async () => { result.current.resetForLoad([p]); act(() => { result.current.enqueueQuota(p); }); });
    await waitFor(() => expect(result.current.quotaQueueRef.current.length).toBe(0));
    // scheduleQuotaFor 注入 wantMap + pending 并重查
    act(() => { result.current.scheduleQuotaFor(p); });
    expect(result.current.quotaPending[1]).toBe(true);
    await waitFor(() => expect(api.query).toHaveBeenCalledTimes(2));
  });

  it("resetForLoad 只对 wants 的平台建 pending；queue/scheduled 清零", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    const a = plat({ id: 1 });
    const b = plat({ id: 2, api_key: "" });
    let got: ReturnType<typeof result.current.resetForLoad>;
    act(() => { got = result.current.resetForLoad([a, b]); });
    expect(got!.wantMap.size).toBe(1);
    expect(got!.pending).toEqual({ 1: true });
    expect(result.current.quotaPending).toEqual({ 1: true });
  });
});

describe("refreshQuota", () => {
  it("无 key → onError 且不查询", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    const onError = vi.fn();
    await act(async () => { await result.current.refreshQuota(plat({ api_key: "" }), { onError }); });
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError.mock.calls[0][0]).toContain("platform.quotaNoKey");
    expect(api.query).not.toHaveBeenCalled();
  });

  it("成功：写 map + realIds，清 refreshing；newapi 回填 user_id", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    api.queryNewapi.mockResolvedValue(ok(1, { newapi_user_id: "u9" } as Partial<PlatformQuota>));
    const onNewapiUserId = vi.fn();
    const p = plat({ platform_type: "newapi" });
    await act(async () => { await result.current.refreshQuota(p, { onNewapiUserId }); });
    expect(onNewapiUserId).toHaveBeenCalledWith("u9");
    expect(result.current.quotaMap[1]).toBeTruthy();
    expect(result.current.quotaRealIds[1]).toBe(true);
    expect(result.current.quotaRefreshing[1]).toBe(false);
    expect(result.current.quotaPending[1]).toBeUndefined();
    expect(result.current.quotaScheduledRef.current.has(1)).toBe(true);
  });

  it("newapi 无 user_id 不回调；openai 失败 → onError", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    api.queryNewapi.mockResolvedValue(ok(1));
    const onNewapiUserId = vi.fn();
    await act(async () => { await result.current.refreshQuota(plat({ platform_type: "newapi" }), { onNewapiUserId }); });
    expect(onNewapiUserId).not.toHaveBeenCalled();

    const onError = vi.fn();
    api.query.mockResolvedValue({ success: false, error: "bad" } as PlatformQuota);
    await act(async () => { await result.current.refreshQuota(plat(), { onError }); });
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError.mock.calls[0][0]).toContain("bad");
  });

  it("throw → onError 兜底文案；devin 走 queryDevin", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    const onError = vi.fn();
    api.queryDevin.mockRejectedValue(new Error("net"));
    await act(async () => { await result.current.refreshQuota(plat({ platform_type: "devin" }), { onError }); });
    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError.mock.calls[0][0]).toContain("platform.quotaRefreshFail");
    expect(result.current.quotaRefreshing[1]).toBe(false);
  });

  it("endpoints 推导失败回落 base_url", async () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    await act(async () => { await result.current.refreshQuota(plat({ endpoints: undefined })); });
    expect(api.query).toHaveBeenCalledWith("https://x.example", "k", 1);
  });
});

describe("setters 透传", () => {
  it("setQuotaMap / setQuotaRealIds / setQuotaRefreshing 可写", () => {
    const { result } = renderHook(() => usePlatformQuota((k) => k));
    act(() => {
      result.current.setQuotaMap({ 1: ok(1) });
      result.current.setQuotaRealIds({ 1: true });
      result.current.setQuotaRefreshing({ 1: true });
    });
    expect(result.current.quotaMap[1]).toBeTruthy();
    expect(result.current.quotaRealIds[1]).toBe(true);
    expect(result.current.quotaRefreshing[1]).toBe(true);
  });
});
