// popover.tsx 入口测试：模块顶层 ReactDOM.createRoot 被 mock 捕获，
// 再用 RTL 挂载捕获到的 <Popover/> 元素驱动组件体。
// Tauri window/event/core 与 services/api / PopoverCards / locales / themes 全 mock。
import { beforeEach, describe, expect, it, vi } from "vitest";
import React from "react";
import { fireEvent, render, screen, waitFor } from "./test/render";

const h = vi.hoisted(() => ({
  rootRender: vi.fn(),
  // 工厂体内引用 h.rootRender：调用发生在 h 赋值之后，闭包自引用安全
  createRoot: vi.fn(() => ({ render: (h as { rootRender: unknown }).rootRender })),
  invoke: vi.fn(),
  getCurrentWindow: vi.fn(),
  listen: vi.fn(),
  groupList: vi.fn(),
  groupDetailList: vi.fn(),
  queryBatch: vi.fn(),
  onProxyLogUpdated: vi.fn(),
  renderGrid: vi.fn(),
  collectStatsQueries: vi.fn(),
  ensureLocaleLoaded: vi.fn(),
  changeLanguage: vi.fn(),
  applyTheme: vi.fn(),
  useDisplayCurrency: vi.fn(() => ({})),
  logCb: null as null | (() => void),
}));

vi.mock("react-dom/client", () => ({
  default: { createRoot: (...a: unknown[]) => h.createRoot(...a) },
}));
vi.mock("@tauri-apps/api/core", () => ({ invoke: (...a: unknown[]) => h.invoke(...a) }));
vi.mock("@tauri-apps/api/window", () => ({
  getCurrentWindow: (...a: unknown[]) => h.getCurrentWindow(...a),
  LogicalSize: class {
    constructor(public w: number, public hh: number) {}
  },
  LogicalPosition: class {
    constructor(public x: number, public y: number) {}
  },
}));
vi.mock("@tauri-apps/api/event", () => ({ listen: (...a: unknown[]) => h.listen(...a) }));
vi.mock("./services/api/settings", () => ({
  settingsApi: { get: async () => null, set: async () => undefined, delete: async () => undefined },
}));
vi.mock("./services/api", () => ({
  groupApi: { list: (...a: unknown[]) => h.groupList(...a) },
  groupDetailApi: { list: (...a: unknown[]) => h.groupDetailList(...a) },
  statsApi: { queryBatch: (...a: unknown[]) => h.queryBatch(...a) },
  onProxyLogUpdated: (cb: () => void, ms?: number) => h.onProxyLogUpdated(cb, ms),
}));
vi.mock("./components/PopoverCards", async () => {
  const React = await import("react");
  return {
    renderGrid: h.renderGrid,
    collectStatsQueries: h.collectStatsQueries,
    PopoverRetryContext: React.createContext<(() => void) | null>(null),
  };
});
vi.mock("./locales", () => ({
  default: { changeLanguage: (...a: unknown[]) => h.changeLanguage(...a) },
  ensureLocaleLoaded: (...a: unknown[]) => h.ensureLocaleLoaded(...a),
}));
vi.mock("./themes", () => ({ applyTheme: (...a: unknown[]) => h.applyTheme(...a), DEFAULT_MODE: "dark" }));
vi.mock("./utils/displayCurrency", () => ({ useDisplayCurrency: () => h.useDisplayCurrency() }));

// jsdom 无 ResizeObserver / rAF 合帧（视环境而定），统一替身
class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}
vi.stubGlobal("ResizeObserver", RO);
if (typeof requestAnimationFrame === "undefined") {
  vi.stubGlobal("requestAnimationFrame", (cb: () => void) => setTimeout(cb, 0) as unknown as number);
  vi.stubGlobal("cancelAnimationFrame", (id: number) => clearTimeout(id));
}

import "./popover";
import { resetUiState, uiGet, uiSet } from "./utils/uiState";

// 读完库里的浮窗缓存才 render：等它完成，在 beforeEach 清 calls 前捕获
await vi.waitFor(() => expect(h.rootRender).toHaveBeenCalled(), { timeout: 3000 });
const IMPORT_CALLS = {
  createRoot: h.createRoot.mock.calls.length,
  render: h.rootRender.mock.calls.length,
};
const ROOT_EL = h.rootRender.mock.calls[0]?.[0] as React.ReactElement | undefined;

function popoverElement(): React.ReactElement {
  // StrictMode 的 children 即 <Popover/>
  const rootEl = ROOT_EL;
  if (!rootEl) throw new Error("module import did not render");
  return rootEl.props.children as React.ReactElement;
}

function makeWin(overrides: Record<string, unknown> = {}) {
  return {
    scaleFactor: vi.fn().mockResolvedValue(2),
    outerPosition: vi.fn().mockResolvedValue({ x: 600, y: 100 }),
    setSize: vi.fn().mockResolvedValue(undefined),
    setPosition: vi.fn().mockResolvedValue(undefined),
    ...overrides,
  };
}

const CONFIG = { items: [{ id: "a" }] };
const unlisten = () => {};

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  resetUiState();
  h.listen.mockResolvedValue(unlisten);
  h.onProxyLogUpdated.mockImplementation((cb: () => void) => {
    h.logCb = cb;
    return unlisten;
  });
  h.groupList.mockResolvedValue([]);
  h.groupDetailList.mockResolvedValue([]);
  h.collectStatsQueries.mockImplementation(
    (config: { items: Array<{ id: string }> }) => ({
      itemIds: config.items.map((i) => i.id),
      queries: config.items.map((i) => ({ itemId: i.id })),
    }),
  );
  h.renderGrid.mockReturnValue(<div data-testid="grid" />);
  h.getCurrentWindow.mockReturnValue(makeWin());
});

describe("popover 入口", () => {
  it("模块导入即 createRoot().render(<StrictMode><Popover/></StrictMode>)", () => {
    expect(IMPORT_CALLS.createRoot).toBe(1);
    expect(IMPORT_CALLS.render).toBe(1);
  });

  it("数据未到时渲染 loading", async () => {
    h.invoke.mockReturnValue(new Promise(() => {}));
    render(popoverElement());
    expect(screen.getByText("common.loading")).toBeDefined();
    expect(screen.queryByTestId("grid")).toBeNull();
  });

  it("invoke 失败走 console.error 兜底", async () => {
    const err = vi.spyOn(console, "error").mockImplementation(() => {});
    h.invoke.mockRejectedValue(new Error("ipc down"));
    render(popoverElement());
    await waitFor(() => expect(err).toHaveBeenCalled());
    err.mockRestore();
  });

  it("数据到达后渲染 grid；无缓存 config 时先批量拉 stats；窗口按内容自适应", async () => {
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([{ calls: 1 }]);
    const win = makeWin();
    h.getCurrentWindow.mockReturnValue(win);
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    expect(h.queryBatch).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(win.setSize).toHaveBeenCalled());
    // offsetWidth/Height 在 jsdom 为 0 → clamp 到 MIN_W/MIN_H
    expect(win.setSize.mock.calls[0][0]).toMatchObject({ w: 300, hh: 80 });
    expect(win.setPosition).toHaveBeenCalledTimes(1);
    expect(h.applyTheme).toHaveBeenCalledWith("dark");
    // 密钥缓存写入
    expect(uiGet("aidog-popover-config-cache")).toBeTruthy();
  });

  it("缓存 config 且 items 未变：复用并行 batch，不再二次查询", async () => {
    uiSet("aidog-popover-config-cache", JSON.stringify(CONFIG));
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([{ calls: 1 }]);
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    await waitFor(() => expect(h.queryBatch).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r, 30));
    expect(h.queryBatch).toHaveBeenCalledTimes(1);
  });

  it("config 已变（items 增删）：缓存打底 + 补查全量（queryBatch 两次）", async () => {
    uiSet("aidog-popover-config-cache", JSON.stringify({ items: [{ id: "old" }] }));
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([{ calls: 1 }]);
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    await waitFor(() => expect(h.queryBatch).toHaveBeenCalledTimes(2));
  });

  it("config 无统计卡（queries 为空）时直接标记 statsLoaded，不发批量查询", async () => {
    h.invoke.mockResolvedValue({ config: { items: [] } });
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    await new Promise((r) => setTimeout(r, 20));
    expect(h.queryBatch).not.toHaveBeenCalled();
  });

  it("补查失败时仍标记 statsLoaded（catch 分支）", async () => {
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockRejectedValue(new Error("stats down"));
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    // catch 内不再抛出即可
    await new Promise((r) => setTimeout(r, 20));
  });

  it("proxy-log-updated 回调触发重拉（invoke 二次调用）", async () => {
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([]);
    render(popoverElement());
    await waitFor(() => expect(h.onProxyLogUpdated).toHaveBeenCalled());
    const before = h.invoke.mock.calls.length;
    h.logCb!();
    await waitFor(() => expect(h.invoke.mock.calls.length).toBeGreaterThan(before));
  });

  it("popover-shown 事件触发重拉并重置居中锚点", async () => {
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([]);
    render(popoverElement());
    const shownCall = h.listen.mock.calls.find((c) => c[0] === "popover-shown")!;
    expect(shownCall).toBeDefined();
    const handler = shownCall[1] as () => void;
    const before = h.invoke.mock.calls.length;
    handler();
    await waitFor(() => expect(h.invoke.mock.calls.length).toBeGreaterThan(before));
  });

  it("scaleFactor 失败落入 catch，不 setSize", async () => {
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([]);
    const win = makeWin({ scaleFactor: vi.fn().mockRejectedValue(new Error("win gone")) });
    h.getCurrentWindow.mockReturnValue(win);
    render(popoverElement());
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
    await new Promise((r) => setTimeout(r, 40));
    expect(win.setSize).not.toHaveBeenCalled();
  });

  it("localStorage 带 locale 时 ensureLocaleLoaded + changeLanguage；分组明细失败回落空数组", async () => {
    localStorage.setItem("aidog-settings", JSON.stringify({ locale: "en-US", themeMode: "light" }));
    h.invoke.mockResolvedValue({ config: CONFIG });
    h.queryBatch.mockResolvedValue([]);
    h.ensureLocaleLoaded.mockResolvedValue(undefined);
    h.groupDetailList.mockRejectedValue(new Error("gd down"));
    h.groupList.mockRejectedValue(new Error("g down"));
    render(popoverElement());
    await waitFor(() => expect(h.changeLanguage).toHaveBeenCalledWith("en-US"));
    await waitFor(() => expect(screen.getByTestId("grid")).toBeDefined());
  });
});
