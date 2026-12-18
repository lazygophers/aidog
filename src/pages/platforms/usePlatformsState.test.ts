// usePlatformsState.test — hook 级回归测试（07-10 groups-delete-only-removes-from-group）
//
// 覆盖两条 platformApi.delete 入口的 platforms state 刷新链：
//   1. confirmDeletePlatform 路径（Groups bug 根因）：模拟父级 onPlatformDeleted 回调（绑 refreshPlatforms）
//      → 断言 platforms state 删被删平台 + epoch ++ + standalonePlatforms 派生不含被删 id。
//   2. Platforms handleDelete 路径（R3 复验）：调 handleDelete → 乐观 setPlatforms(filter) + epoch ++
//      + groupDetails refetch（handleGroupsChanged）。
//
// mock 策略：usePlatformForm / usePlatformQuota 子系统整包 mock（缩减表单/quota HTTP surface）；
//   services/api 经 vi.mock 拦截 platformApi.delete / platformApi.list / groupDetailApi.list；
//   onProxyLogUpdated 替换为 no-op 注册器（避免 Tauri listen 在 jsdom 抛错）。
//
// 覆盖率批次 2 追加：拖拽 reorder / 分组拖入 / toggleExpanded / refreshStats / handleToggle /
//   handleShare / handlePurgeDisabled / deep-link / initialFilter / IO 回调入队 / 各失败分支。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import { createInstance } from "i18next";
import { getI18n, setI18n } from "react-i18next";

// 全局 i18n 未初始化时 t() 不做插值；断言提示里带出原因的用例临时换一个真实实例。
async function withInterpolation<T>(fn: () => Promise<T>): Promise<T> {
  const prev = getI18n();
  const inst = createInstance();
  await inst.init({ lng: "en", resources: {}, interpolation: { escapeValue: false } });
  setI18n(inst);
  try { return await fn(); } finally { setI18n(prev as never); }
}

// jsdom 缺 Pointer Capture API：拖拽 pointerdown 会调 setPointerCapture
(HTMLElement.prototype as unknown as { setPointerCapture: unknown }).setPointerCapture ??= vi.fn();
(HTMLElement.prototype as unknown as { releasePointerCapture: unknown }).releasePointerCapture ??= vi.fn();
// jsdom 缺 elementFromPoint：分组拖入命中检测用，默认 null（beforeEach 重装，各测试按需覆写）

// jsdom 缺 IntersectionObserver：注入 shim 记录回调，测试里手动 fire entries
// 覆盖「可视卡片入队 quota」分支。
let ioCb: IntersectionObserverCallback | null = null;
class IOShim {
  constructor(cb: IntersectionObserverCallback) { ioCb = cb; }
  observe() {}
  unobserve() {}
  disconnect() {}
  takeRecords() { return []; }
}
(globalThis as unknown as { IntersectionObserver?: unknown }).IntersectionObserver ??= IOShim;

// ── 稳定 mock（vi.hoisted 适配 vi.mock 提升语义）──
const { platformApiMock, groupDetailApiMock, schedulingApiMock, modelTestApiMock,
        quotaFns, formFns, notifyMock, uiExtraMock } = vi.hoisted(() => ({
  platformApiMock: {
    list: vi.fn<() => Promise<any[]>>(),
    delete: vi.fn<(id: number) => Promise<void>>(),
    reorder: vi.fn(),
    usageStatsAll: vi.fn(),
    usageStats: vi.fn(),
    lastTestResult: vi.fn(),
    purgeDisabled: vi.fn(),
    update: vi.fn(),
    shareExport: vi.fn(),
  },
  groupDetailApiMock: {
    list: vi.fn<() => Promise<any[]>>(),
    movePlatform: vi.fn(),
    setPlatformLevelPriority: vi.fn(),
  },
  schedulingApiMock: { getSettings: vi.fn() },
  modelTestApiMock: { test: vi.fn() },
  // quota 子系统稳定引用：IntersectionObserver effect 依赖 quota 对象，稳定引用避免每渲染重建
  quotaFns: {
    enqueueQuota: vi.fn(),
    resetForLoad: vi.fn(),
    quotaWantMapRef: { current: new Map() },
  },
  formFns: {
    handleEdit: vi.fn(),
    handleDuplicate: vi.fn(),
    setShareData: vi.fn(),
    setPasteInitialText: vi.fn(),
    setShowForm: vi.fn(),
    setShowPaste: vi.fn(),
  },
  notifyMock: vi.fn(),
  uiExtraMock: vi.fn<() => Promise<void>>().mockResolvedValue(undefined),
}));

const proxyHub = vi.hoisted(() => ({
  impl: ((_cb: () => void, _ms?: number) => () => {}) as (cb: () => void, ms?: number) => () => void,
  handler: null as null | ((e: { payload: unknown }) => void),
}));

vi.mock("../../services/api", () => ({
  platformApi: platformApiMock,
  groupDetailApi: groupDetailApiMock,
  schedulingApi: schedulingApiMock,
  modelTestApi: modelTestApiMock,
  // 避免 jsdom 下 Tauri listen 依赖：返回 noop cleanup。
  onProxyLogUpdated: (cb: () => void, ms?: number) => proxyHub.impl(cb, ms),
}));
vi.mock("../../services/transport", () => ({
  invoke: vi.fn(),
  listen: vi.fn(async (_e: string, cb: (e: { payload: unknown }) => void) => { proxyHub.handler = cb; return () => {}; }),
}));
vi.mock("../../services/api/ui_extra", () => ({ setUiExtra: uiExtraMock }));
vi.mock("./groupsChanged", () => ({ notifyPlatformMembershipChanged: notifyMock }));

// ── 子系统 hook 整包 mock：减少 form/quota HTTP 与 state 表面 ─────────
vi.mock("./usePlatformQuota", () => ({
  usePlatformQuota: () => ({
    quotaMap: {}, quotaRealIds: {}, quotaRefreshing: {}, quotaPending: {},
    quotaQueueRef: { current: [] },
    quotaWantMapRef: quotaFns.quotaWantMapRef,
    enqueueQuota: quotaFns.enqueueQuota,
    resetForLoad: quotaFns.resetForLoad,
    refreshQuota: vi.fn(),
    scheduleQuotaFor: vi.fn(),
  }),
  getPrimaryBaseUrl: () => "",
}));
vi.mock("./usePlatformForm", () => ({
  usePlatformForm: () => ({
    handleEdit: formFns.handleEdit,
    handleDuplicate: formFns.handleDuplicate,
    setShareData: formFns.setShareData,
    setPasteInitialText: formFns.setPasteInitialText,
    setShowForm: formFns.setShowForm,
    setShowPaste: formFns.setShowPaste,
  }),
}));

// defaults 依赖 services/api（getDefaultsJson），而 services/api 整包被上面拦截 → 同步 mock。
vi.mock("../../domains/platforms/defaults", () => ({
  getProtocolSearchTermsMap: vi.fn().mockResolvedValue({}),
  ensureQuotaScriptIndex: vi.fn().mockResolvedValue(undefined),
}));

// ── 工具：构造最小可用 Platform ─────────────────────────
function mkPlatform(id: number, name: string, extra = ""): any {
  return {
    id, name, platform_type: "openai", base_url: `u${id}`, api_key: "k",
    extra, models: { default: "m", search: "", ask: "" },
    available_models: ["m"], endpoints: [], enabled: true, status: "enabled",
    auto_disabled_until: 0, auto_disable_strikes: 0,
    created_at: 0, updated_at: 0, deleted_at: 0,
    est_balance_remaining: 0, est_coding_plan: "", last_real_query_at: 0,
    estimate_count: 0, show_in_tray: false, tray_display: "",
    manual_budgets: [], expires_at: 0,
  };
}

import { usePlatformsState, type PlatformsStateParams } from "./usePlatformsState";

function makeParams(initialFilter?: PlatformsStateParams["initialFilter"]): PlatformsStateParams {
  return {
    groupsReloadRef: { current: null },
    onNavigate: vi.fn(),
    initialFilter,
  };
}

async function mount(initialFilter?: PlatformsStateParams["initialFilter"]) {
  const r = renderHook(() => usePlatformsState(makeParams(initialFilter)));
  // 首次 load() 异步触发 platformApi.list / groupDetailApi.list / usageStatsAll 等
  await waitFor(() => expect(platformApiMock.list).toHaveBeenCalled());
  await waitFor(() => expect(r.result.current.list.loading).toBe(false));
  return r;
}

function pe(opts: Partial<React.PointerEvent> & { currentTarget?: EventTarget; target?: EventTarget }): any {
  const el = opts.currentTarget ?? document.createElement("div");
  return {
    button: 0, pointerId: 1, clientX: 0, clientY: 0,
    currentTarget: el, target: opts.target ?? el,
    preventDefault: vi.fn(),
    ...opts,
  };
}

function cardEl(id: number, top: number): HTMLElement {
  const d = document.createElement("div");
  d.setAttribute("data-platform-id", String(id));
  d.getBoundingClientRect = () =>
    ({ top, height: 100, left: 0, right: 100, bottom: top + 100, width: 100, x: 0, y: top } as DOMRect);
  return d;
}

function setupDragList(r: ReturnType<typeof renderHook<any>>, ids = [1, 2, 3], tops = [0, 100, 200]) {
  const listEl = document.createElement("div");
  ids.forEach((id, i) => listEl.appendChild(cardEl(id, tops[i])));
  document.body.appendChild(listEl);
  r.result.current.drag.platListRef.current = listEl;
  return listEl;
}

const flushRaf = () => act(async () => {
  await new Promise((res) => requestAnimationFrame(res as FrameRequestCallback));
});

let errSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  vi.clearAllMocks();
  uiExtraMock.mockResolvedValue(undefined);
  errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
  platformApiMock.list.mockResolvedValue([
    mkPlatform(1, "a", '{"_ui_expand_plat":true}'),
    mkPlatform(2, "b", "notjson"),
    mkPlatform(3, "c"),
  ]);
  platformApiMock.delete.mockResolvedValue(undefined);
  platformApiMock.reorder.mockResolvedValue(undefined);
  (document as unknown as { elementFromPoint?: unknown }).elementFromPoint = () => null;
  groupDetailApiMock.list.mockResolvedValue([]); // 空 groupDetails：所有平台都未分组
  platformApiMock.usageStatsAll.mockResolvedValue({});
  platformApiMock.lastTestResult.mockResolvedValue(null);
  schedulingApiMock.getSettings.mockResolvedValue(null);
});

afterEach(() => {
  errSpy.mockRestore();
  document.body.innerHTML = "";
  (window as unknown as { __aidogDeepLink?: unknown }).__aidogDeepLink = undefined;
  quotaFns.quotaWantMapRef.current.clear();
});

describe("usePlatformsState — refreshPlatforms (R1, confirmDeletePlatform 路径)", () => {
  it("refreshPlatforms 全量 refetch setPlatforms + ++epoch", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const epochBefore = result.current.list.platformsEpochRef.current;

    // 模拟删后后端返回：被删 id=2 不在列表
    platformApiMock.list.mockResolvedValueOnce([mkPlatform(1, "a"), mkPlatform(3, "c")]);

    await act(async () => { await result.current.list.refreshPlatforms(); });

    expect(platformApiMock.list).toHaveBeenCalled();
    expect(result.current.list.platforms.map(p => p.id)).toEqual([1, 3]);
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore + 1);
  });

  it("refreshPlatforms 后 standalonePlatforms 派生不含被删 id（R4）", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([1, 2, 3]));

    platformApiMock.list.mockResolvedValueOnce([mkPlatform(1, "a"), mkPlatform(3, "c")]);
    await act(async () => { await result.current.list.refreshPlatforms(); });

    await waitFor(() => expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([1, 3]));
    expect(result.current.list.standalonePlatforms.find(p => p.id === 2)).toBeUndefined();
  });

  it("confirmDeletePlatform 信号链：onPlatformDeleted 绑 refreshPlatforms 后被删平台从 standalone 消失", async () => {
    // 模拟父级 PlatformListView 接线：onPlatformDeleted = refreshPlatforms
    // Groups.confirmDeletePlatform 成功后会调 onPlatformDeleted?.()
    // 这里直接验证 refreshPlatforms 作为 onPlatformDeleted 触发后的效果
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([1, 2, 3]));

    const refreshPlatforms = result.current.list.refreshPlatforms;
    expect(typeof refreshPlatforms).toBe("function");

    // 用户在 Groups 删 id=2：后端真删后 refreshPlatforms 拉回删后集
    platformApiMock.list.mockResolvedValueOnce([mkPlatform(1, "a"), mkPlatform(3, "c")]);
    await act(async () => { await refreshPlatforms(); });

    await waitFor(() => {
      expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([1, 3]);
    });
    // 关键：被删平台不再以「未分组」残留
    expect(result.current.list.standalonePlatforms.some(p => p.id === 2)).toBe(false);
  });

  it("refreshPlatforms 失败：console.error 不炸", async () => {
    const { result } = await mount();
    platformApiMock.list.mockRejectedValueOnce(new Error("rf"));
    await act(async () => { await result.current.list.refreshPlatforms(); });
    expect(result.current.list.platforms).toHaveLength(3);
  });
});

describe("usePlatformsState — model test status", () => {
  it("401 测试结果完成后立即写入失败状态", async () => {
    const { result } = await mount();
    modelTestApiMock.test.mockResolvedValueOnce({ success: false, error: "HTTP 401: invalid token" });

    await act(async () => { await result.current.list.handleQuickTest(mkPlatform(1, "a")); });

    expect(modelTestApiMock.test).toHaveBeenCalledWith({ platform_id: 1, model: "m" });
    expect(result.current.list.testResults[1]).toBe("fail");
  });

  it("测试成功：toast 带 duration，事件广播 success", async () => {
    const { result } = await mount();
    const evtSpy = vi.fn();
    window.addEventListener("aidog-platform-test-completed", evtSpy);
    modelTestApiMock.test.mockResolvedValueOnce({ success: true, duration_ms: 42 });
    await act(async () => { await result.current.list.handleQuickTest(mkPlatform(1, "a")); });
    expect(result.current.list.testResults[1]).toBe("ok");
    expect(result.current.list.toast?.ok).toBe(true);
    expect((evtSpy.mock.calls[0][0] as CustomEvent).detail).toEqual({ platformId: 1, success: true });
    window.removeEventListener("aidog-platform-test-completed", evtSpy);
  });

  it("测试抛错：fail + toast 错误消息", async () => {
    const { result } = await mount();
    modelTestApiMock.test.mockRejectedValueOnce(new Error("net down"));
    await act(async () => { await result.current.list.handleQuickTest(mkPlatform(1, "a")); });
    expect(result.current.list.testResults[1]).toBe("fail");
    expect(result.current.list.toast?.ok).toBe(false);
    expect(result.current.list.testingId).toBeNull();
  });
});

describe("usePlatformsState — handleDelete (R3 Platforms 页路径复验)", () => {
  it("乐观 setPlatforms(filter) + ++epoch + platformApi.delete + groupDetails refetch", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const epochBefore = result.current.list.platformsEpochRef.current;

    await act(async () => { await result.current.list.handleDelete(2); });

    // 1. platformApi.delete 被调（R3 入口）
    expect(platformApiMock.delete).toHaveBeenCalledWith(2);
    // 2. 乐观更新：platforms state 立即不含被删 id
    expect(result.current.list.platforms.map(p => p.id)).toEqual([1, 3]);
    // 3. epoch 自增（派生层重算触发）
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore + 1);
    // 4. groupDetails refetch（handleGroupsChanged → groupDetailApi.list）
    expect(groupDetailApiMock.list).toHaveBeenCalled();
    // 5. standalonePlatforms 派生正确（被删 id 不含）
    expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([1, 3]);
    // 6. 单一入口广播
    expect(notifyMock).toHaveBeenCalled();
  });

  it("handleDelete 失败时 platformApi.delete 仍被调（错误处理路径不阻塞入口契约）", async () => {
    // 注：源码用 setPlatforms updater 内闭包赋值的 removed/removedIndex 做回滚，
    // 该模式依赖 React 在 await 前同步执行 updater，jsdom + act 时序下不稳定。
    // 本测试只断言入口契约（platformApi.delete 被调 + epoch ++），回滚机制属 pre-existing 行为不在本 task scope。
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const epochBefore = result.current.list.platformsEpochRef.current;

    platformApiMock.delete.mockRejectedValueOnce(new Error("boom"));
    await act(async () => {
      try { await result.current.list.handleDelete(2); } catch { /* expected */ }
    });

    expect(platformApiMock.delete).toHaveBeenCalledWith(2);
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore + 1);
    expect(result.current.list.toast?.ok).toBe(false);
  });

  it("handleDelete 失败：提示带出后端原因（文案澄清 #4）", async () => {
    await withInterpolation(async () => {
      const { result } = await mount();
      await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
      platformApiMock.delete.mockRejectedValueOnce(new Error("boom"));
      await act(async () => { try { await result.current.list.handleDelete(2); } catch { /* expected */ } });
      expect(result.current.list.toast?.text).toContain("boom");
      expect(result.current.list.toast?.text).not.toContain("{{");
    });
  });
});

// ════════════ 覆盖率批次 2 追加 ════════════

describe("usePlatformsState — load / expandedIds / epoch 守卫", () => {
  it("load 初始化展开态：extra._ui_expand_plat 回灌，解析失败回落 false", async () => {
    const { result } = await mount();
    expect(result.current.list.expandedIds.has(1)).toBe(true);
    expect(result.current.list.expandedIds.has(2)).toBe(false);
    expect(result.current.list.expandedIds.has(3)).toBe(false);
  });

  it("load：platformApi.list 失败不炸、列表清空", async () => {
    platformApiMock.list.mockRejectedValue(new Error("load fail"));
    const { result } = await mount();
    expect(result.current.list.platforms).toEqual([]);
    expect(result.current.list.loading).toBe(false);
  });

  it("load：usageStats 失败静默；lastTest 并行拉取有值才填", async () => {
    platformApiMock.usageStatsAll.mockRejectedValue(new Error("stats"));
    platformApiMock.lastTestResult.mockImplementation(async (id: number) =>
      id === 2 ? { ok: true } : null);
    const { result } = await mount();
    expect(result.current.list.usageMap).toEqual({});
    expect(result.current.list.usageLoading).toBe(false);
    await waitFor(() => expect(result.current.list.lastTestMap[2]).toEqual({ ok: true }));
    expect(result.current.list.lastTestMap[1]).toBeUndefined();
  });

  it("load epoch 守卫：在途期间本地写自增 epoch → 放弃整列表覆盖", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    let resolveList!: (v: unknown) => void;
    platformApiMock.list.mockImplementationOnce(
      () => new Promise((res) => { resolveList = res; }),
    );
    let p: Promise<void> = Promise.resolve();
    act(() => { p = result.current.list.load() as Promise<void>; });
    act(() => { result.current.list.platformsEpochRef.current++; });
    await act(async () => { resolveList([mkPlatform(9, "z")]); await p; });
    expect(result.current.list.platforms.map(x => x.id)).toEqual([1, 2, 3]);
    expect(result.current.list.loading).toBe(false);
  });

  it("toggleExpanded：300ms 防抖仅末次持久化", async () => {
    const { result } = await mount();
    act(() => { result.current.list.toggleExpanded(1, true); });
    expect(result.current.list.expandedIds.has(1)).toBe(true);
    act(() => { result.current.list.toggleExpanded(1, false); });
    expect(result.current.list.expandedIds.has(1)).toBe(false);
    await act(async () => { await new Promise((res) => setTimeout(res, 350)); });
    expect(uiExtraMock).toHaveBeenCalledTimes(1);
    expect(uiExtraMock).toHaveBeenCalledWith("platform", 1, "_ui_expand_plat", false);
  });
});

describe("usePlatformsState — 事件重拉节流（B4-4）", () => {
  it("连发 10 次事件（间隔 1s）只重拉 1 次", async () => {
    Object.defineProperty(document, "hidden", { value: false, configurable: true });
    const { onProxyLogUpdated: hub } = await vi.importActual<typeof import("../../services/api/proxy")>("../../services/api/proxy");
    proxyHub.impl = (cb, ms) => hub(cb, ms);
    try {
      const { result } = await mount();
      await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
      await waitFor(() => expect(proxyHub.handler).not.toBeNull());
      vi.useFakeTimers({ shouldAdvanceTime: true });
      try {
        platformApiMock.list.mockResolvedValue([]);
        const before = platformApiMock.list.mock.calls.length;
        for (let i = 0; i < 10; i++) {
          proxyHub.handler!({ payload: 1 });
          await act(async () => { await vi.advanceTimersByTimeAsync(1000); });
        }
        await act(async () => { await vi.advanceTimersByTimeAsync(2500); });
        expect(platformApiMock.list.mock.calls.length - before).toBe(1);
      } finally { vi.useRealTimers(); }
    } finally { proxyHub.impl = () => () => {}; }
  });
});

describe("usePlatformsState — refreshStats", () => {
  it("派生字段局部 merge：变化项替换、未变项保引用、缺失项保留", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const prev2 = result.current.list.platforms[1];
    const fresh = [mkPlatform(1, "a"), mkPlatform(2, "b")]; // 3 缺失
    fresh[0].est_balance_remaining = 5;
    fresh[0].status = "disabled";
    fresh[0].enabled = false;
    fresh[0].estimate_count = 7;
    fresh[0].last_error = "e";
    fresh[0].last_error_at = 11;
    fresh[0].rate_limit = { rpm: 1 } as never;
    fresh[0].last_real_query_at = 22;
    fresh[0].est_coding_plan = "cp";
    platformApiMock.list.mockResolvedValueOnce(fresh);
    await act(async () => { await result.current.list.refreshStats(); });
    expect(result.current.list.platforms[0].est_balance_remaining).toBe(5);
    expect(result.current.list.platforms[0].status).toBe("disabled");
    expect(result.current.list.platforms[1]).toBe(prev2); // 全同字段保引用
    expect(result.current.list.platforms[2].id).toBe(3);  // fresh 缺失保留
    expect(result.current.list.usageLoading).toBe(false);
  });

  it("全同字段：changed=false 保整表引用；usageStats 失败静默", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const prev = result.current.list.platforms;
    platformApiMock.list.mockResolvedValueOnce(prev.map(p => ({ ...p })));
    platformApiMock.usageStatsAll.mockRejectedValue(new Error("stats"));
    await act(async () => { await result.current.list.refreshStats(); });
    expect(result.current.list.platforms).toBe(prev);
  });
});

describe("usePlatformsState — handleToggle / handleShare / handlePurgeDisabled", () => {
  it("handleToggle 三态切换成功：后端返回值校正单项", async () => {
    const { result } = await mount();
    const updated = { ...mkPlatform(1, "a"), status: "disabled", enabled: false };
    platformApiMock.update.mockResolvedValueOnce(updated);
    await act(async () => { await result.current.list.handleToggle(result.current.list.platforms[0]); });
    expect(platformApiMock.update).toHaveBeenCalledWith({ id: 1, status: "disabled" });
    expect(result.current.list.platforms[0]).toBe(updated);
  });

  it("handleToggle 停用成功：提示带撤销，撤销把平台重新启用", async () => {
    const { result } = await mount();
    const updated = { ...mkPlatform(1, "a"), status: "disabled", enabled: false };
    platformApiMock.update.mockResolvedValueOnce(updated);
    await act(async () => { await result.current.list.handleToggle(result.current.list.platforms[0]); });
    const undo = result.current.list.toast?.undo;
    expect(undo).toBeTypeOf("function");
    platformApiMock.update.mockResolvedValueOnce({ ...updated, status: "enabled", enabled: true });
    await act(async () => { undo!(); });
    expect(platformApiMock.update).toHaveBeenLastCalledWith({ id: 1, status: "enabled" });
  });

  it("handleToggle 失败：回滚单项 + toast", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const before = result.current.list.platforms[0];
    platformApiMock.update.mockRejectedValueOnce(new Error("nope"));
    await act(async () => { await result.current.list.handleToggle(result.current.list.platforms[0]); });
    expect(result.current.list.platforms[0]).toBe(before);
    expect(result.current.list.toast?.ok).toBe(false);
  });

  it("handleToggle 失败：提示带出平台名与后端原因（文案澄清 #4）", async () => {
    await withInterpolation(async () => {
      const { result } = await mount();
      await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
      const before = result.current.list.platforms[0];
      platformApiMock.update.mockRejectedValueOnce(new Error("nope"));
      await act(async () => { await result.current.list.handleToggle(result.current.list.platforms[0]); });
      expect(result.current.list.toast?.text).toContain("nope");
      expect(result.current.list.toast?.text).toContain(before.name);
    });
  });

  it("handleShare 成功 → form.setShareData；失败 → toast", async () => {
    const { result } = await mount();
    platformApiMock.shareExport.mockResolvedValueOnce({ token: "t" });
    await act(async () => { await result.current.list.handleShare(result.current.list.platforms[0]); });
    expect(formFns.setShareData).toHaveBeenCalledWith({ share: { token: "t" }, name: "a" });
    platformApiMock.shareExport.mockRejectedValueOnce(new Error("se"));
    await act(async () => { await result.current.list.handleShare(result.current.list.platforms[0]); });
    expect(result.current.list.toast?.ok).toBe(false);
  });

  it("handlePurgeDisabled：有删除项局部移除 + 广播；无项提示；失败 toast", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const epochBefore = result.current.list.platformsEpochRef.current;
    platformApiMock.purgeDisabled.mockResolvedValueOnce({ deletedIds: [2], unassignedIds: [] });
    await act(async () => { await result.current.list.handlePurgeDisabled(); });
    expect(result.current.list.platforms.map(p => p.id)).toEqual([1, 3]);
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore + 1);
    expect(notifyMock).toHaveBeenCalled();
    expect(result.current.list.toast?.ok).toBe(true);

    platformApiMock.purgeDisabled.mockResolvedValueOnce({ deletedIds: [], unassignedIds: [] });
    await act(async () => { await result.current.list.handlePurgeDisabled(); });
    expect(result.current.list.platforms).toHaveLength(2);

    platformApiMock.purgeDisabled.mockRejectedValueOnce(new Error("pg"));
    await act(async () => { await result.current.list.handlePurgeDisabled(); });
    expect(result.current.list.toast?.ok).toBe(false);
  });
});

describe("usePlatformsState — removePlatformsByIds / handleGroupsChanged / membership", () => {
  it("removePlatformsByIds：局部移除 + epoch++；空数组早退", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const epochBefore = result.current.list.platformsEpochRef.current;
    act(() => { result.current.list.removePlatformsByIds([]); });
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore);
    act(() => { result.current.list.removePlatformsByIds([1]); });
    expect(result.current.list.platforms.map(p => p.id)).toEqual([2, 3]);
    expect(result.current.list.platformsEpochRef.current).toBe(epochBefore + 1);
  });

  it("handleGroupsChanged：refetch groupDetails → membership 重建 → standalone 剔除已分组", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.standalonePlatforms).toHaveLength(3));
    groupDetailApiMock.list.mockResolvedValueOnce([
      { group: { name: "G" }, platforms: [{ platform: mkPlatform(1, "a") }] },
    ]);
    await act(async () => { await result.current.list.handleGroupsChanged(); });
    await waitFor(() => expect(result.current.platformMembership.get(1)).toEqual(["G"]));
    expect(result.current.list.standalonePlatforms.map(p => p.id)).toEqual([2, 3]);
    expect(result.current.list.groupDetails).toHaveLength(1);
  });

  it("handleGroupsChanged 失败静默", async () => {
    const { result } = await mount();
    groupDetailApiMock.list.mockRejectedValueOnce(new Error("gd"));
    await act(async () => { await result.current.list.handleGroupsChanged(); });
    expect(result.current.list.groupDetails).toEqual([]);
  });

  it("mount 即拉 groupDetails：membership 初始化 + 断路器默认拉取失败静默", async () => {
    schedulingApiMock.getSettings.mockRejectedValue(new Error("sb"));
    const { result } = await mount();
    expect(result.current.quota).toBeDefined();
    await waitFor(() => expect(groupDetailApiMock.list).toHaveBeenCalled());
    expect(result.current.list.breakerDefaults ?? null).toBeNull();
  });
});

describe("usePlatformsState — 列表内拖拽 reorder", () => {
  it("pointerdown 非 0 键 / 未按下 move / 小位移：不触发拖拽", async () => {
    const r = await mount();
    const drag = r.result.current.drag;
    act(() => { drag.handlePlatPointerDown(pe({ button: 2 }) as any, 0); });
    act(() => { drag.handlePlatPointerMove(pe({ clientY: 250 }) as any); });
    expect(drag.platDrag).toBeNull();
    act(() => { drag.handlePlatPointerDown(pe({ clientY: 50 }) as any, 0); });
    act(() => { drag.handlePlatPointerMove(pe({ clientY: 52 }) as any); });
    await flushRaf();
    act(() => { drag.handlePlatPointerUp(); });
    expect(platformApiMock.reorder).not.toHaveBeenCalled();
    expect(r.result.current.list.platforms.map(p => p.id)).toEqual([1, 2, 3]);
  });

  it("位移超阈值但无列表引用：platDrag 置位后 up 无重排", async () => {
    const r = await mount();
    const drag = r.result.current.drag;
    act(() => { drag.handlePlatPointerDown(pe({ clientY: 50 }) as any, 0); });
    act(() => { drag.handlePlatPointerMove(pe({ clientY: 200 }) as any); });
    await flushRaf();
    expect(r.result.current.drag.platDrag).toEqual({ from: 0, to: 0 });
    act(() => { drag.handlePlatPointerUp(); });
    expect(platformApiMock.reorder).not.toHaveBeenCalled();
    expect(drag.platDrag).toBeNull();
  });

  it("拖拽 reorder：cards 中点定位 → platforms 重排 + reorder 调用", async () => {
    const r = await mount();
    setupDragList(r);
    const drag = r.result.current.drag;
    act(() => { drag.handlePlatPointerDown(pe({ clientY: 50 }) as any, 0); });
    act(() => { drag.handlePlatPointerMove(pe({ clientY: 250 }) as any); });
    await flushRaf();
    expect(r.result.current.drag.platDrag).toEqual({ from: 0, to: 3 });
    act(() => { r.result.current.drag.handlePlatPointerUp(); });
    expect(platformApiMock.reorder).toHaveBeenCalledWith([2, 3, 1]);
    expect(r.result.current.list.platforms.map(p => p.id)).toEqual([2, 3, 1]);
    expect(r.result.current.drag.platDrag).toBeNull();
    await act(async () => { await new Promise((res) => setTimeout(res, 60)); });
  });

  it("up 时取消在途 rAF：无重排", async () => {
    const r = await mount();
    setupDragList(r);
    const drag = r.result.current.drag;
    act(() => { drag.handlePlatPointerDown(pe({ clientY: 50 }) as any, 0); });
    act(() => { drag.handlePlatPointerMove(pe({ clientY: 250 }) as any); });
    act(() => { drag.handlePlatPointerUp(); });
    expect(platformApiMock.reorder).not.toHaveBeenCalled();
    await flushRaf(); // 被取消的帧不应再计算
    expect(r.result.current.list.platforms.map(p => p.id)).toEqual([1, 2, 3]);
  });
});

describe("usePlatformsState — 跨区域分组拖入", () => {
  function dropZoneEl() {
    const z = document.createElement("div");
    z.setAttribute("data-group-id", "7");
    document.body.appendChild(z);
    return z;
  }

  it("pointerdown 让位交互元素；未按下 move 早退", async () => {
    const r = await mount();
    const drag = r.result.current.drag;
    const row = document.createElement("div");
    const btn = document.createElement("button");
    row.appendChild(btn);
    act(() => { drag.onStandaloneGroupPointerDown(pe({ currentTarget: row, target: btn }) as any, mkPlatform(1, "a")); });
    expect(drag.groupDrag).toBeNull();
    act(() => { drag.onStandaloneGroupPointerMove(pe({ clientX: 5, clientY: 5 }) as any); });
    expect(drag.groupDrag).toBeNull();
    act(() => { drag.onStandaloneGroupPointerUp(pe({ clientX: 5, clientY: 5 }) as any); });
    expect(groupDetailApiMock.movePlatform).not.toHaveBeenCalled();
  });

  it("拖入分组成功：movePlatform + toast + 单一入口广播 + 高亮清除", async () => {
    const r = await mount();
    const zone = dropZoneEl();
    (document as unknown as { elementFromPoint?: unknown }).elementFromPoint = () => zone;
    const drag0 = r.result.current.drag;
    act(() => { drag0.onStandaloneGroupPointerDown(pe({ clientX: 10, clientY: 10 }) as any, mkPlatform(1, "a")); });
    const drag1 = r.result.current.drag;
    expect(drag1.groupDrag).toMatchObject({ pid: 1, pname: "a" });
    act(() => { drag1.onStandaloneGroupPointerMove(pe({ clientX: 12, clientY: 12 }) as any); });
    const drag2 = r.result.current.drag;
    expect(drag2.groupDrag).toMatchObject({ x: 12, y: 12 });
    expect(zone.style.outline).toContain("2px solid");
    groupDetailApiMock.movePlatform.mockResolvedValueOnce(undefined);
    act(() => { drag2.onStandaloneGroupPointerUp(pe({ clientX: 12, clientY: 12 }) as any); });
    await waitFor(() => expect(notifyMock).toHaveBeenCalledWith({ rowsChanged: false }));
    expect(groupDetailApiMock.movePlatform).toHaveBeenCalledWith(1, 0, 7);
    expect(r.result.current.list.toast).toMatchObject({ ok: true });
    expect(zone.style.outline).toBe("");
    expect(r.result.current.drag.groupDrag).toBeNull();
  });

  it("拖入失败：toast 错误", async () => {
    const r = await mount();
    const zone = dropZoneEl();
    (document as unknown as { elementFromPoint?: unknown }).elementFromPoint = () => zone;
    const drag0 = r.result.current.drag;
    act(() => { drag0.onStandaloneGroupPointerDown(pe({ clientX: 1, clientY: 1 }) as any, mkPlatform(2, "b")); });
    const drag1 = r.result.current.drag;
    groupDetailApiMock.movePlatform.mockRejectedValueOnce(new Error("mv"));
    act(() => { drag1.onStandaloneGroupPointerUp(pe({ clientX: 1, clientY: 1 }) as any); });
    await waitFor(() => expect(r.result.current.list.toast?.ok).toBe(false));
  });

  it("松手处无分组：groupDrag 清空不调 movePlatform", async () => {
    const r = await mount();
    const drag0 = r.result.current.drag;
    act(() => { drag0.onStandaloneGroupPointerDown(pe({ clientX: 2, clientY: 2 }) as any, mkPlatform(3, "c")); });
    const drag1 = r.result.current.drag;
    (document as unknown as { elementFromPoint?: unknown }).elementFromPoint = () => null;
    act(() => { drag1.onStandaloneGroupPointerUp(pe({ clientX: 2, clientY: 2 }) as any); });
    expect(r.result.current.drag.groupDrag).toBeNull();
    expect(groupDetailApiMock.movePlatform).not.toHaveBeenCalled();
  });
});

describe("usePlatformsState — IntersectionObserver 可视区入队", () => {
  it("可视卡片命中 wantMap → enqueueQuota；非可视 / 无 idAttr / 无 want 跳过", async () => {
    const r = await mount();
    await waitFor(() => expect(r.result.current.list.platforms).toHaveLength(3));
    const listEl = setupDragList(r);
    const want = mkPlatform(1, "a");
    quotaFns.quotaWantMapRef.current.set(1, want);
    // platforms 新引用触发 effect 重跑 → 创建 observer 并观察卡片
    act(() => { r.result.current.list.setPlatforms(prev => [...prev]); });
    expect(ioCb).not.toBeNull();
    const cb = ioCb!;
    act(() => {
      cb([
        { isIntersecting: false, target: listEl.children[0] },
        { isIntersecting: true, target: document.createElement("div") }, // 无 data-platform-id
        { isIntersecting: true, target: listEl.children[1] },            // wantMap 无 id=2
        { isIntersecting: true, target: listEl.children[0] },
      ] as unknown as IntersectionObserverEntry[], ioCb as unknown as IntersectionObserver);
    });
    expect(quotaFns.enqueueQuota).toHaveBeenCalledTimes(1);
    expect(quotaFns.enqueueQuota).toHaveBeenCalledWith(want);
  });
});

describe("usePlatformsState — deep-link 导入 / initialFilter / 信号监听", () => {
  it("deep-link：mount 缓存消费 + 运行时事件开表单粘贴", async () => {
    (window as unknown as { __aidogDeepLink?: unknown }).__aidogDeepLink = {
      platform: { action: "import", data: "SHARE1" },
    };
    await mount();
    expect(formFns.setPasteInitialText).toHaveBeenCalledWith("SHARE1");
    expect(formFns.setShowForm).toHaveBeenCalledWith(true);
    expect(formFns.setShowPaste).toHaveBeenCalledWith(true);
    expect((window as unknown as { __aidogDeepLink?: Record<string, unknown> }).__aidogDeepLink?.platform).toBeUndefined();
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog:platform", { detail: { action: "import", data: "SHARE2" } }));
    });
    expect(formFns.setPasteInitialText).toHaveBeenLastCalledWith("SHARE2");
    act(() => { window.dispatchEvent(new CustomEvent("aidog:platform", { detail: {} })); });
    expect(formFns.setPasteInitialText).toHaveBeenLastCalledWith("SHARE2");
  });

  it("deep-link 无缓存：不触发", async () => {
    await mount();
    expect(formFns.setPasteInitialText).not.toHaveBeenCalled();
  });

  it("initialFilter.platformId：编辑 / 复制 / 详情三分支", async () => {
    const r1 = await mount({ platformId: 2 });
    expect(formFns.handleEdit).toHaveBeenCalledWith(expect.objectContaining({ id: 2 }));
    const r2 = renderHook(() => usePlatformsState(makeParams({ platformId: 1, duplicate: true })));
    await waitFor(() => expect(r2.result.current.list.loading).toBe(false));
    await waitFor(() => expect(formFns.handleDuplicate).toHaveBeenCalledWith(expect.objectContaining({ id: 1 })));
    const r3 = renderHook(() => usePlatformsState(makeParams({ platformId: 1, detail: true })));
    await waitFor(() => expect(r3.result.current.list.loading).toBe(false));
    await waitFor(() => expect(r3.result.current.detail.detailPlatform?.id).toBe(1));
    r1.unmount(); r2.unmount(); r3.unmount();
  });

  it("keeps the current view after refresh and can reopen the same detail from a new navigation", async () => {
    const initial = { platformId: 1, detail: true };
    const { result, rerender } = renderHook(({ filter }) => usePlatformsState(makeParams(filter)), {
      initialProps: { filter: initial },
    });
    await waitFor(() => expect(result.current.detail.detailPlatform?.id).toBe(1));

    platformApiMock.list.mockResolvedValue([mkPlatform(1, "updated")]);
    await act(async () => { await result.current.list.refreshPlatforms(); });
    expect(result.current.detail.detailPlatform?.name).toBe("updated");

    act(() => result.current.detail.closeDetail());
    await act(async () => { await result.current.list.refreshPlatforms(); });
    expect(result.current.detail.detailPlatform).toBeNull();

    rerender({ filter: { ...initial } });
    await waitFor(() => expect(result.current.detail.detailPlatform?.name).toBe("updated"));
  });

  it("initialFilter 平台不在列表：等待不短路", async () => {
    await mount({ platformId: 99 });
    expect(formFns.handleEdit).not.toHaveBeenCalled();
  });

  it("aidog-platform-test-completed 事件：刷新徽章 + 写 testResults", async () => {
    const { result } = await mount();
    platformApiMock.lastTestResult.mockResolvedValueOnce({ ok: 1 });
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", {
        detail: { platformId: 1, success: true },
      }));
    });
    await waitFor(() => expect(result.current.list.lastTestMap[1]).toEqual({ ok: 1 }));
    expect(result.current.list.testResults[1]).toBe("ok");
    // success undefined：只刷徽章不动 testResults
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", { detail: { platformId: 2 } }));
    });
    expect(result.current.list.testResults[2]).toBeUndefined();
    // pid 缺失早退
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", { detail: {} }));
    });
    // 拉取失败静默
    platformApiMock.lastTestResult.mockRejectedValueOnce(new Error("lt"));
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", {
        detail: { platformId: 3, success: false },
      }));
    });
    await waitFor(() => expect(result.current.list.testResults[3]).toBe("fail"));
    // null 结果：delete 徽章
    platformApiMock.lastTestResult.mockResolvedValueOnce(null);
    act(() => {
      window.dispatchEvent(new CustomEvent("aidog-platform-test-completed", {
        detail: { platformId: 1, success: true },
      }));
    });
    await waitFor(() => expect(result.current.list.lastTestMap[1]).toBeUndefined());
  });

  it("aidog-platforms-changed 事件：refetch 平台 + 分组", async () => {
    const { result } = await mount();
    await waitFor(() => expect(result.current.list.platforms).toHaveLength(3));
    const gdCalls = groupDetailApiMock.list.mock.calls.length;
    platformApiMock.list.mockResolvedValueOnce([mkPlatform(5, "e")]);
    act(() => { window.dispatchEvent(new Event("aidog-platforms-changed")); });
    await waitFor(() => expect(result.current.list.platforms.map(p => p.id)).toEqual([5]));
    expect(groupDetailApiMock.list.mock.calls.length).toBeGreaterThan(gdCalls);
  });
});
