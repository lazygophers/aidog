// 票 B R1：路由行为测试——深链优先、别名兼容、404 不进历史、navGuard 拦后退、弹层不碰 history。
// 渲染真 App（createMemoryRouter），页面 chunk 用桩替身：本文件测的是 App 的路由接线，不是页面内容。
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { useEffect } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryRouter, RouterProvider } from "react-router";
import { resetUiState, uiSet } from "./utils/uiState";

const h = vi.hoisted(() => ({
  listenHandlers: {} as Record<string, (e: { payload: unknown }) => void>,
  isDesktop: vi.fn(() => false),
  listenKernelUpdate: vi.fn(async (cb: (u: unknown) => void) => {
    h.updateCb = cb;
    return () => {};
  }),
  updateCb: null as ((u: unknown) => void) | null,
  emit: vi.fn(async () => undefined),
}));

vi.mock("./services/transport", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./services/transport")>();
  return {
    ...actual,
    // workbench_enabled_get 逐功能查询一律默认启用（feature 参数被 mock 忽略）。
    invoke: vi.fn((cmd: string, args?: Record<string, unknown>) => cmd === "workbench_enabled_get" ? Promise.resolve(true) : actual.invoke(cmd, args)),
    listen: vi.fn(async (evt: string, cb: (e: { payload: unknown }) => void) => {
      h.listenHandlers[evt] = cb;
      return () => {};
    }),
  };
});

vi.mock("./services/platform", () => ({ isDesktop: h.isDesktop }));
vi.mock("./services/updateEvent", () => ({ listenKernelUpdate: h.listenKernelUpdate }));
vi.mock("./services/desktop", async (importOriginal) => ({
  ...(await importOriginal<typeof import("./services/desktop")>()),
  desktopEmit: h.emit,
}));

vi.mock("./services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./services/api")>();
  return {
    ...actual,
    notificationApi: { ...actual.notificationApi, getSettings: async () => ({ enabled: true }) },
    onRegistryUpdated: () => () => {},
  };
});

vi.mock("./pages/Home", () => ({ Home: () => <div data-testid="page-stub-home" /> }));
vi.mock("./pages/Logs", () => ({ Logs: () => <div data-testid="page-stub-logs" /> }));
vi.mock("./pages/AppSettings", () => ({
  AppSettings: ({ onNotifSettingsChanged }: { onNotifSettingsChanged?: (enabled: boolean) => void }) => {
    // stub 挂载即回报开关状态：覆盖 App.tsx 的 onNotifSettingsChanged 接线
    useEffect(() => { onNotifSettingsChanged?.(false); }, [onNotifSettingsChanged]);
    return <div data-testid="page-stub-settings" />;
  },
}));
vi.mock("./pages/Platforms", () => ({ Platforms: () => <div data-testid="page-stub-platforms" /> }));
vi.mock("./pages/PlatformPlugins", () => ({ PlatformPlugins: () => <div data-testid="page-stub-platform-plugins" /> }));
vi.mock("./pages/Mcp", () => ({ Mcp: () => <div data-testid="page-stub-mcp" /> }));
vi.mock("./pages/Skills", () => ({ Skills: () => <div data-testid="page-stub-skills" /> }));
vi.mock("./pages/Notifications", () => ({ Notifications: () => <div data-testid="page-stub-notifications" /> }));
vi.mock("./components/UpdatePromptModal", () => ({
  UpdatePromptModal: ({ onClose }: { onClose: () => void }) => (
    <button data-testid="update-close" onClick={onClose}>close</button>
  ),
}));
vi.mock("./components/settings/MiddlewareRules", () => ({ MiddlewareSettingsTab: () => <div data-testid="page-stub-middleware" /> }));
vi.mock("./components/settings/MiddlewareTryPanel", () => ({ MiddlewareTryPanel: () => <div data-testid="page-stub-middleware-try" /> }));

import App from "./App";
import { AppProvider } from "./context/AppContext";
import { registerNavGuard } from "./utils/navGuard";
import i18n from "./locales";

function renderApp(initial: string[], index = initial.length - 1) {
  const router = createMemoryRouter([{ path: "*", element: <App /> }], {
    initialEntries: initial,
    initialIndex: index,
  });
  // AppProvider 必须包在 RouterProvider 外：放进 route element 会在 data router
  // 状态更新下把 vitest fork worker 挂死（探针实测，见 AppProbe.test.tsx）。
  render(
    <AppProvider>
      <RouterProvider router={router} />
    </AppProvider>,
  );
  return router;
}

it("停用工作台时深链不可达，重新启用后恢复", async () => {
  renderApp(["/mcp"]);
  await screen.findByTestId("page-stub-mcp");
  act(() => h.listenHandlers["workbench-enabled-changed"]({ payload: false }));
  await screen.findByTestId("page-stub-platform-plugins");
  expect(screen.queryByTestId("page-stub-mcp")).toBeNull();
  act(() => h.listenHandlers["workbench-enabled-changed"]({ payload: true }));
  await screen.findByTestId("page-stub-mcp");
});

afterEach(() => {
  cleanup();
  localStorage.clear();
  resetUiState();
  window.history.replaceState({}, "", "/");
});

describe("路由行为（票 B）", () => {
  it("深链优先：URL 有效段优先于 localStorage 上次页", async () => {
    uiSet("aidog.lastNav", "home");
    renderApp(["/logs"]);
    expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
    expect(screen.queryByTestId("page-stub-home")).not.toBeInTheDocument();
  });

  it("别名兼容：/settings/middleware 解析为 middleware 页且网址保留", async () => {
    const router = renderApp(["/settings/middleware"]);
    expect(await screen.findByTestId("page-stub-middleware")).toBeInTheDocument();
    expect(screen.queryByTestId("not-found")).not.toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/settings/middleware");
  });

  it("404 页无上一页面包屑残留", async () => {
    renderApp(["/home", "/bogus/deep"]);
    expect(await screen.findByTestId("not-found")).toBeInTheDocument();
    expect(document.querySelector("#g3-topbar-crumb")?.textContent).toBe("");
  });

  it("404 页：网址保留原样、不写历史", async () => {
    const router = renderApp(["/home", "/bogus/deep"]);
    expect(await screen.findByTestId("not-found")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/bogus/deep");
    // 404 进入没有 push/replace 任何条目：后退一步直达上一条。
    await router.navigate(-1);
    await waitFor(() => expect(router.state.location.pathname).toBe("/home"));
  });

  it("navGuard 拦后退：拦下留原页、history 不回退，确认后才放行", async () => {
    let calls = 0;
    let saved: { proceed: () => void; cancel: () => void } | null = null;
    const unregister = registerNavGuard((proceed, cancel) => {
      calls += 1;
      saved = { proceed, cancel: cancel ?? (() => {}) };
    });
    try {
      const router = renderApp(["/home", "/logs"]);
      expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
      await router.navigate(-1);
      await waitFor(() => expect(calls).toBe(1));
      // 拦下：留在原页，网址未动。
      expect(router.state.location.pathname).toBe("/logs");
      expect(screen.getByTestId("page-stub-logs")).toBeInTheDocument();
      // 取消（弹窗点「取消」）：history 不回退，仍在本页；再退仍被拦。
      saved!.cancel();
      expect(router.state.location.pathname).toBe("/logs");
      await router.navigate(-1);
      await waitFor(() => expect(calls).toBe(2));
      expect(router.state.location.pathname).toBe("/logs");
      // 确认：这才真正退回。
      saved!.proceed();
      await waitFor(() => expect(router.state.location.pathname).toBe("/home"));
      expect(await screen.findByTestId("page-stub-home")).toBeInTheDocument();
    } finally {
      unregister();
    }
  });

  it("无守卫时后退直接放行", async () => {
    const router = renderApp(["/home", "/logs"]);
    expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
    await router.navigate(-1);
    await waitFor(() => expect(router.state.location.pathname).toBe("/home"));
    expect(await screen.findByTestId("page-stub-home")).toBeInTheDocument();
  });

  it("弹层不碰 history：⌘K 开命令面板再关，网址与页面不动", async () => {
    const router = renderApp(["/bogus"]);
    expect(await screen.findByTestId("not-found")).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "k", ctrlKey: true, metaKey: true });
    expect(await screen.findByTestId("command-palette")).toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/bogus");
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() =>
      expect(screen.queryByTestId("command-palette")).not.toBeInTheDocument(),
    );
    expect(router.state.location.pathname).toBe("/bogus");
    expect(screen.getByTestId("not-found")).toBeInTheDocument();
  });

  it("应用内切换 push 进历史（/ui 托管形态，含从 404 页切走）", async () => {
    window.history.replaceState({}, "", "/ui/bogus");
    const router = renderApp(["/bogus"]);
    expect(await screen.findByTestId("not-found")).toBeInTheDocument();
    // 非当前分组默认折叠：先展开「洞察」再点日志。
    fireEvent.click(screen.getByTestId("nav-section-nav.section.insight"));
    fireEvent.click(screen.getByTestId("nav-item-logs"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/logs"));
    expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
  });
});

// ── 批次 13 补测：全局事件接线（deep-link / 更新提示 / nav-reset / topbar）──

describe("App 事件接线（批次 13）", () => {
  afterEach(() => {
    h.isDesktop.mockReturnValue(false);
    h.updateCb = null;
    delete (window as unknown as { __aidogDeepLink?: unknown }).__aidogDeepLink;
  });

  it("aidog-deep-link：缓存 + 分发 + platform/mcp/skill 三路导航；桌面形态 emit ui-ready", async () => {
    h.isDesktop.mockReturnValue(true);
    renderApp(["/home"]);
    await screen.findByTestId("page-stub-home");
    const dl = h.listenHandlers["aidog-deep-link"]!;
    dl({ payload: { entity: "platform", action: "import", data: "d1" } });
    expect(await screen.findByTestId("page-stub-platforms")).toBeInTheDocument();
    dl({ payload: { entity: "mcp", action: "open", data: "d2" } });
    expect(await screen.findByTestId("page-stub-mcp")).toBeInTheDocument();
    dl({ payload: { entity: "skill", action: "import", data: "d3" } });
    expect(await screen.findByTestId("page-stub-skills")).toBeInTheDocument();
    const w = window as unknown as { __aidogDeepLink?: Record<string, { action: string; data: string }> };
    expect(w.__aidogDeepLink?.platform).toEqual({ action: "import", data: "d1" });
    // 监听挂好后通知后端补发（aidog-ui-ready）
    await waitFor(() => expect(h.emit).toHaveBeenCalledWith("aidog-ui-ready"));
  });

  it("关闭会话插件只隐藏会话入口，技能保持启用", async () => {
    renderApp(["/home"]);
    await screen.findByTestId("page-stub-home");
    const group = await screen.findByTestId("nav-section-nav.section.workbench");
    if (group.getAttribute("aria-expanded") !== "true") fireEvent.click(group);
    await screen.findByTestId("nav-item-sessions");
    act(() => h.listenHandlers["workbench-feature-changed"]!({ payload: { feature: "sessions", enabled: false } }));
    expect(screen.queryByTestId("nav-item-sessions")).toBeNull();
    expect(screen.getByTestId("nav-item-skills")).toBeInTheDocument();
  });

  it("点当前菜单项派发 aidog:nav-reset", async () => {
    renderApp(["/logs"]);
    await screen.findByTestId("page-stub-logs");
    const resets: Array<CustomEvent> = [];
    const onReset = (e: Event) => resets.push(e as CustomEvent);
    window.addEventListener("aidog:nav-reset", onReset);
    fireEvent.click(screen.getByTestId("nav-item-logs"));
    await waitFor(() => expect(resets.length).toBe(1));
    expect(resets[0].detail).toEqual({ id: "logs" });
    window.removeEventListener("aidog:nav-reset", onReset);
  });

  it("侧栏搜索按钮开命令面板；顶栏提醒跳通知页", async () => {
    renderApp(["/home"]);
    await screen.findByTestId("page-stub-home");
    fireEvent.click(document.getElementById("g3-sidebar-search")!);
    expect(await screen.findByTestId("command-palette")).toBeInTheDocument();
    fireEvent.click(document.getElementById("g3-topbar-bell")!);
    expect(await screen.findByTestId("page-stub-notifications")).toBeInTheDocument();
  });

  it("内核更新事件弹提示，关闭清 pendingUpdate", async () => {
    h.isDesktop.mockReturnValue(true);
    renderApp(["/home"]);
    await screen.findByTestId("page-stub-home");
    h.updateCb!({ version: "9.9.9", body: "x", currentVersion: "1.0.0" } as never);
    expect(await screen.findByTestId("update-close")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("update-close"));
    await waitFor(() => expect(screen.queryByTestId("update-close")).not.toBeInTheDocument());
  });

  it("settings 页挂载回报通知开关（onNotifSettingsChanged 接线）", async () => {
    renderApp(["/settings"]);
    expect(await screen.findByTestId("page-stub-settings")).toBeInTheDocument();
  });
});

describe("评审修复（乙）：顶栏标题与跳转链接", () => {
  afterEach(async () => { await i18n.changeLanguage("zh-Hans"); });

  it("F18 子路由（catalog）顶栏标题随语言切换重算：语言晚于首帧生效时不停在旧语言", async () => {
    await i18n.changeLanguage("zh-Hans");
    // 设置里存的语言与下面切换的目标一致，AppProvider 不会把语言改回去。
    localStorage.setItem("aidog-settings", JSON.stringify({ locale: "en-US" }));
    renderApp(["/platform-plugins/catalog"]);
    await screen.findByTestId("page-stub-platform-plugins");
    await new Promise((r) => setTimeout(r, 100)); // 等启动期的异步状态更新全部落定
    await act(async () => { await i18n.changeLanguage("en-US"); });
    expect(document.querySelector("#g3-topbar-crumb-page")?.textContent).toBe(i18n.t("nav.platformPlugins", { lng: "en-US" }));
  });

  it("F20 「跳到主内容」是第一个可聚焦元素，回车后焦点移到 main 地标", async () => {
    renderApp(["/home"]);
    await screen.findByTestId("page-stub-home");
    const link = screen.getByTestId("skip-to-main");
    const focusables = Array.from(document.querySelectorAll<HTMLElement>("a[href],button,[tabindex]:not([tabindex='-1'])"));
    expect(focusables[0]).toBe(link);
    const main = document.querySelector("main#g3-main") as HTMLElement;
    expect(main).toBeTruthy();
    fireEvent.click(link);
    expect(document.activeElement).toBe(main);
  });
});
