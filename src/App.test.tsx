// 票 B R1：路由行为测试——深链优先、别名兼容、404 不进历史、navGuard 拦后退、弹层不碰 history。
// 渲染真 App（createMemoryRouter），页面 chunk 用桩替身：本文件测的是 App 的路由接线，不是页面内容。
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryRouter, RouterProvider } from "react-router";

vi.mock("./services/transport", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./services/transport")>();
  return { ...actual, listen: vi.fn(async () => () => {}) };
});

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
vi.mock("./pages/AppSettings", () => ({ AppSettings: () => <div data-testid="page-stub-settings" /> }));
vi.mock("./components/settings/MiddlewareRules", () => ({ MiddlewareSettingsTab: () => <div data-testid="page-stub-middleware" /> }));
vi.mock("./components/settings/MiddlewareTryPanel", () => ({ MiddlewareTryPanel: () => <div data-testid="page-stub-middleware-try" /> }));

import App from "./App";
import { AppProvider } from "./context/AppContext";
import { registerNavGuard } from "./utils/navGuard";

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
  render(<RouterProvider router={router} />);
  return router;
}

afterEach(() => {
  cleanup();
  localStorage.clear();
  window.history.replaceState({}, "", "/");
});

describe("路由行为（票 B）", () => {
  it("深链优先：URL 有效段优先于 localStorage 上次页", async () => {
    localStorage.setItem("aidog.lastNav", "home");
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
    fireEvent.click(screen.getByTestId("nav-item-logs"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/logs"));
    expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
  });
});
