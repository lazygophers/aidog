// 票 C R2：生产入口回归——真实 main.tsx 用 createBrowserRouter（data router），
// useBlocker 才能工作；旧 BrowserRouter 入口在此显式失败（反证）。
// 独立文件：main 的 createRoot 挂载无法 cleanup，不与 App.test.tsx 同环境。
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { BrowserRouter } from "react-router";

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

import App from "./App";
import { AppProvider } from "./context/AppContext";

afterEach(() => {
  cleanup();
  localStorage.clear();
  window.history.replaceState({}, "", "/");
});

describe("生产入口（票 C）", () => {
  it("旧 BrowserRouter 入口显式失败：useBlocker 要求 data router", () => {
    const consoleErr = vi.spyOn(console, "error").mockImplementation(() => {});
    let thrown: unknown = null;
    try {
      render(
        <BrowserRouter>
          <AppProvider>
            <App />
          </AppProvider>
        </BrowserRouter>,
      );
    } catch (e) {
      thrown = e;
    }
    consoleErr.mockRestore();
    expect(thrown).toBeInstanceOf(Error);
    expect((thrown as Error).message).toMatch(/useBlocker must be used within a data router/);
  });

  it("真实 main.tsx 入口（createBrowserRouter）深链 /ui/logs 直达", async () => {
    window.history.replaceState({}, "", "/ui/logs");
    const root = document.createElement("div");
    root.id = "root";
    document.body.appendChild(root);
    await import("./main");
    expect(await screen.findByTestId("page-stub-logs")).toBeInTheDocument();
    expect(screen.queryByTestId("not-found")).not.toBeInTheDocument();
  });
});
