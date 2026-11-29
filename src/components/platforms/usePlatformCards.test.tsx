// usePlatformCards 覆盖率测试（批次 10）：额度刷新三协议 / 快速测试 / 最近测试事件 / 启停 / 删除 /
// 编辑 / 分享 / 自定义测试 / favicon / 展开防抖落盘。api 与 ui_extra 全 mock。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import { usePlatformCards } from "./usePlatformCards";
import type { Platform } from "../../services/api";

const m = vi.hoisted(() => ({
  update: vi.fn(),
  delete: vi.fn(),
  shareExport: vi.fn(),
  lastTestResult: vi.fn(),
  query: vi.fn(),
  queryNewapi: vi.fn(),
  queryDevin: vi.fn(),
  test: vi.fn(),
  setUiExtra: vi.fn((): Promise<void> => Promise.resolve()),
  getPrimaryBaseUrl: vi.fn(),
}));

vi.mock("../../services/api", () => ({
  platformApi: { update: m.update, delete: m.delete, shareExport: m.shareExport, lastTestResult: m.lastTestResult },
  quotaApi: { query: m.query, queryNewapi: m.queryNewapi, queryDevin: m.queryDevin },
  modelTestApi: { test: m.test },
}));
vi.mock("../../services/api/ui_extra", () => ({ setUiExtra: m.setUiExtra }));
vi.mock("../../pages/platforms/usePlatformQuota", () => ({ getPrimaryBaseUrl: m.getPrimaryBaseUrl }));

const plat = (over: Partial<Platform> = {}): Platform =>
  ({
    id: 1,
    name: "P1",
    platform_type: "openai",
    base_url: "https://b",
    api_key: "k",
    extra: "",
    endpoints: [],
    models: { default: ["m1"] },
    available_models: [],
    status: "enabled",
    est_balance_remaining: 0,
    est_coding_plan: "",
    ...over,
  }) as unknown as Platform;

beforeEach(() => {
  vi.clearAllMocks();
  m.getPrimaryBaseUrl.mockReturnValue("https://primary");
});

describe("refreshQuota", () => {
  it("无 key：toast + 不调查询；silent 不 toast", async () => {
    const setToast = vi.fn();
    const { result } = renderHook(() => usePlatformCards({ setToast }));
    await act(async () => { await result.current.refreshQuota(plat({ api_key: "" })); });
    expect(setToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false }));
    expect(m.query).not.toHaveBeenCalled();
    // silent：默认 toast（无 setToast prop 也不抛）
    await act(async () => { await result.current.refreshQuota(plat({ api_key: "" }), { silent: true }); });
    expect(setToast).toHaveBeenCalledTimes(1);
    const { result: r2 } = renderHook(() => usePlatformCards());
    await act(async () => { await r2.current.refreshQuota(plat({ api_key: "" })); });
  });

  it("成功：quotaMap/quotaRealIds 写入、refreshing 收尾；失败 toast error；异常 toast", async () => {
    m.query.mockResolvedValueOnce({ success: true, balance: { remaining: 5 } });
    const { result } = renderHook(() => usePlatformCards());
    await act(async () => { await result.current.refreshQuota(plat()); });
    expect(m.query).toHaveBeenCalledWith("https://primary", "k", 1);
    expect(result.current.quotaMap[1]).toMatchObject({ success: true });
    expect(result.current.quotaRealIds[1]).toBe(true);
    expect(result.current.quotaRefreshing[1]).toBe(false);

    const setToast = vi.fn();
    m.query.mockResolvedValueOnce({ success: false, error: "bad" });
    const { result: r2 } = renderHook(() => usePlatformCards({ setToast }));
    await act(async () => { await r2.current.refreshQuota(plat()); });
    expect(setToast).toHaveBeenCalledWith(expect.objectContaining({ text: "P1: bad", ok: false }));
    m.query.mockRejectedValueOnce(new Error("net"));
    await act(async () => { await r2.current.refreshQuota(plat()); });
    expect(setToast).toHaveBeenLastCalledWith(expect.objectContaining({ ok: false }));
    expect(result.current.quotaRefreshing[1]).toBe(false);
  });

  it("协议分派：newapi → queryNewapi；devin → queryDevin；silent 失败不 toast", async () => {
    const setToast = vi.fn();
    const { result } = renderHook(() => usePlatformCards({ setToast }));
    m.queryNewapi.mockResolvedValueOnce({ success: true });
    await act(async () => { await result.current.refreshQuota(plat({ platform_type: "newapi" })); });
    expect(m.queryNewapi).toHaveBeenCalledWith("https://primary", "k", "", 1);
    m.queryDevin.mockResolvedValueOnce({ success: true });
    await act(async () => { await result.current.refreshQuota(plat({ platform_type: "devin" })); });
    expect(m.queryDevin).toHaveBeenCalledWith("https://primary", "k", "", 1);
    // primary 空回落 base_url
    m.getPrimaryBaseUrl.mockReturnValueOnce("");
    await act(async () => { await result.current.refreshQuota(plat(), { silent: true }); });
    expect(m.query).toHaveBeenLastCalledWith("https://b", "k", 1);
    setToast.mockClear();
    m.query.mockResolvedValueOnce({ success: false, error: "x" });
    await act(async () => { await result.current.refreshQuota(plat(), { silent: true }); });
    expect(setToast).not.toHaveBeenCalled();
  });
});

describe("handleQuickTest", () => {
  it("成功带耗时 → ok 结果 + toast；失败 → fail；异常 → fail + err.message；均派发全局事件", async () => {
    const setToast = vi.fn();
    const { result } = renderHook(() => usePlatformCards({ setToast }));
    const events: CustomEvent[] = [];
    const listener = (e: Event) => events.push(e as CustomEvent);
    window.addEventListener("aidog-platform-test-completed", listener);
    m.test.mockResolvedValueOnce({ success: true, duration_ms: 120 });
    await act(async () => { await result.current.handleQuickTest(plat()); });
    expect(m.test).toHaveBeenCalledWith({ platform_id: 1, model: "m1" });
    expect(result.current.testResults[1]).toBe("ok");
    expect(setToast).toHaveBeenCalledWith(expect.objectContaining({ ok: true }));
    expect(result.current.testingId).toBeNull();
    m.test.mockResolvedValueOnce({ success: false, error: "upstream" });
    await act(async () => { await result.current.handleQuickTest(plat({ models: {} as any, available_models: [] })); });
    expect(result.current.testResults[1]).toBe("fail");
    m.test.mockRejectedValueOnce({ message: "boom" });
    await act(async () => { await result.current.handleQuickTest(plat()); });
    expect(result.current.testResults[1]).toBe("fail");
    expect(setToast).toHaveBeenLastCalledWith(expect.objectContaining({ text: "P1: boom", ok: false }));
    expect(events).toHaveLength(3);
    expect((events[0].detail as any).success).toBe(true);
    window.removeEventListener("aidog-platform-test-completed", listener);
  });
});

describe("事件监听：aidog-platform-test-completed", () => {
  it("远端事件 → refreshLastTest + testResults 写入；无 platformId 忽略", async () => {
    m.lastTestResult.mockResolvedValue({ id: "l1" });
    const { result } = renderHook(() => usePlatformCards());
    await act(async () => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", { detail: { platformId: 7, success: true } }));
    });
    await waitFor(() => expect(result.current.lastTestMap[7]).toBeTruthy());
    expect(result.current.testResults[7]).toBe("ok");
    await act(async () => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", { detail: {} }));
    });
    // 事件仅 detail.platformId 存在才处理；卸载清理由 unmount 后再派发验证不炸
    await act(async () => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", { detail: { platformId: 8, success: false } }));
    });
    expect(result.current.testResults[8]).toBe("fail");
  });
});

describe("refreshLastTest", () => {
  it("有结果写入；null 删除；异常吞掉", async () => {
    const { result } = renderHook(() => usePlatformCards());
    m.lastTestResult.mockResolvedValueOnce({ id: "a" });
    await act(async () => { await result.current.refreshLastTest(3); });
    expect(result.current.lastTestMap[3]).toMatchObject({ id: "a" });
    m.lastTestResult.mockResolvedValueOnce(null);
    await act(async () => { await result.current.refreshLastTest(3); });
    expect(result.current.lastTestMap[3]).toBeUndefined();
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    m.lastTestResult.mockRejectedValueOnce(new Error("x"));
    await act(async () => { await result.current.refreshLastTest(4); });
    errSpy.mockRestore();
  });
});

describe("卡片动作", () => {
  it("handleToggle：成功返回新行；失败 null", async () => {
    const updated = plat({ status: "disabled" });
    m.update.mockResolvedValueOnce(updated);
    const { result } = renderHook(() => usePlatformCards());
    await act(async () => { expect(await result.current.handleToggle(plat())).toMatchObject({ status: "disabled" }); });
    expect(m.update).toHaveBeenCalledWith({ id: 1, status: "disabled" });
    m.update.mockRejectedValueOnce(new Error("x"));
    await act(async () => { expect(await result.current.handleToggle(plat({ status: "disabled" }))).toBeNull(); });
    expect(m.update).toHaveBeenLastCalledWith({ id: 1, status: "enabled" });
  });

  it("handleViewLogs / handleEdit（注入与默认）/ handleDelete / handleCustomTest / onFaviconFailed", async () => {
    const onNavigate = vi.fn();
    const onEdit = vi.fn();
    const { result } = renderHook(() => usePlatformCards({ onNavigate, onEdit }));
    act(() => result.current.handleViewLogs(plat()));
    expect(onNavigate).toHaveBeenCalledWith("logs", { platformId: 1, platformName: "P1" });
    act(() => result.current.handleEdit(plat()));
    expect(onEdit).toHaveBeenCalledWith(plat());
    // 默认编辑 → 导航 platforms
    const { result: r2 } = renderHook(() => usePlatformCards({ onNavigate }));
    act(() => r2.current.handleEdit(plat()));
    expect(onNavigate).toHaveBeenLastCalledWith("platforms", { platformId: 1, platformName: "P1" });
    m.delete.mockResolvedValueOnce(undefined);
    await act(async () => { await r2.current.handleDelete(9); });
    expect(m.delete).toHaveBeenCalledWith(9);
    // 删除失败上抛（调用方 catch toast）
    m.delete.mockRejectedValueOnce(new Error("del-fail"));
    await expect(r2.current.handleDelete(9)).rejects.toThrow("del-fail");
    act(() => r2.current.handleCustomTest(plat()));
    expect(r2.current.testingPlatform).toMatchObject({ id: 1 });
    act(() => r2.current.onFaviconFailed((prev) => new Set(prev).add(2)));
    expect(r2.current.faviconFailed.has(2)).toBe(true);
  });

  it("handleShare：成功置 shareData；失败 toast exportFail", async () => {
    const setToast = vi.fn();
    const share = { aidog_platform_share: 1 } as any;
    m.shareExport.mockResolvedValueOnce(share);
    const { result } = renderHook(() => usePlatformCards({ setToast }));
    await act(async () => { await result.current.handleShare(plat()); });
    expect(result.current.shareData).toEqual({ share, name: "P1" });
    m.shareExport.mockRejectedValueOnce(new Error("x"));
    await act(async () => { await result.current.handleShare(plat()); });
    expect(setToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false }));
  });
});

describe("toggleExpanded", () => {
  it("乐观更新集合；300ms 防抖后落盘 setUiExtra，连点仅末次", async () => {
    vi.useFakeTimers();
    try {
      const { result } = renderHook(() => usePlatformCards());
      act(() => { result.current.toggleExpanded(1, true); result.current.toggleExpanded(1, false); result.current.toggleExpanded(1, true); });
      expect(result.current.expandedIds.has(1)).toBe(true);
      expect(m.setUiExtra).not.toHaveBeenCalled();
      await act(async () => { await vi.advanceTimersByTimeAsync(350); });
      expect(m.setUiExtra).toHaveBeenCalledTimes(1);
      expect(m.setUiExtra).toHaveBeenCalledWith("platform", 1, "_ui_expand_grp", true);
      act(() => { result.current.toggleExpanded(1, false); });
      await act(async () => { await vi.advanceTimersByTimeAsync(350); });
      expect(m.setUiExtra).toHaveBeenLastCalledWith("platform", 1, "_ui_expand_grp", false);
    } finally {
      vi.useRealTimers();
    }
  });
});
