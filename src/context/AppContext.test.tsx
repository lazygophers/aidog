// AppContext 就近测试（覆盖率批次 12）：storage/DB 双源加载与迁移、normalizeLocale、
// 持久化双写失败兜底、toggleMode/setLocale/setThemeMode/reloadFromDB、useApp 越界抛错。
// settingsApi / locales / themes / domains 平台派生全 mock。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { act, render, screen, waitFor } from "../test/render";
import type { ReactElement } from "react";

const h = vi.hoisted(() => ({
  settingsGet: vi.fn(),
  settingsSet: vi.fn(),
  ensureLocaleLoaded: vi.fn(async () => {}),
  isRTL: vi.fn((l: string) => l === "ar-SA"),
  applyTheme: vi.fn(),
}));

vi.mock("../services/api", () => ({
  settingsApi: { get: h.settingsGet, set: h.settingsSet },
}));
vi.mock("../locales", () => ({
  ALL_LOCALES: ["zh-Hans", "en-US", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES"],
  isRTL: h.isRTL,
  ensureLocaleLoaded: h.ensureLocaleLoaded,
}));
vi.mock("../themes", () => ({ applyTheme: h.applyTheme, DEFAULT_MODE: "dark" }));
vi.mock("../domains/platforms", () => ({
  buildProtocolsFromPresets: vi.fn(async () => ({})),
  buildClientTypesFromPresets: vi.fn(async () => ({})),
}));

import { AppProvider, useApp } from "./AppContext";

let latest: ReturnType<typeof useApp> | undefined;
function Probe() {
  latest = useApp();
  return <div data-testid="probe">{`${latest.locale}|${latest.themeMode}`}</div>;
}

const renderApp = () => render(<AppProvider><Probe /></AppProvider>);
const settle = () => act(async () => { await Promise.resolve(); });

beforeEach(() => {
  vi.clearAllMocks();
  window.localStorage.clear();
  h.settingsSet.mockResolvedValue(undefined);
  h.settingsGet.mockResolvedValue(null);
});
afterEach(() => {
  vi.restoreAllMocks();
  document.documentElement.dir = "";
  document.documentElement.lang = "";
});

describe("AppContext — 启动加载", () => {
  it("localStorage 首渲染兜底 → DB 权威覆盖（theme + locale）", async () => {
    window.localStorage.setItem("aidog-settings", JSON.stringify({ locale: "en-US", themeMode: "dark" }));
    h.settingsGet.mockImplementation(async (_scope: string, key: string) =>
      key === "theme" ? { mode: "light" } : { locale: "fr-FR" });
    renderApp();
    // 首渲染：storage 态
    expect(screen.getByTestId("probe").textContent).toBe("en-US|dark");
    await waitFor(() => expect(screen.getByTestId("probe").textContent).toBe("fr-FR|light"));
    // locale 副作用：i18n 切换 + RTL 判定 + 持久化
    await waitFor(() => expect(h.settingsSet).toHaveBeenCalledWith("app", "locale", { locale: "fr-FR" }));
    expect(h.ensureLocaleLoaded).toHaveBeenCalledWith("fr-FR");
    expect(h.isRTL).toHaveBeenCalled();
    expect(document.documentElement.lang).toBe("fr-FR");
    // DB 完整 theme → 不迁移（无 theme set 调用）
    expect(h.settingsSet).not.toHaveBeenCalledWith("app", "theme", expect.anything());
    // localStorage 双写同步
    expect(JSON.parse(window.localStorage.getItem("aidog-settings")!)).toEqual({ locale: "fr-FR", themeMode: "light" });
  });

  it("storage 脏值 / DB 缺 theme → 归一化 + 首启迁移物化到 DB", async () => {
    window.localStorage.setItem("aidog-settings", "{broken json");
    h.settingsGet.mockResolvedValue(null);
    renderApp();
    expect(screen.getByTestId("probe").textContent).toBe("zh-Hans|dark");
    await waitFor(() => expect(h.settingsSet).toHaveBeenCalledWith("app", "theme", { mode: "dark" }));
    expect(JSON.parse(window.localStorage.getItem("aidog-settings")!)).toEqual({ locale: "zh-Hans", themeMode: "dark" });
  });

  it("DB locale 脏值归一化 zh-Hans；DB 读失败回空对象", async () => {
    h.settingsGet.mockRejectedValue(new Error("db down"));
    renderApp();
    await waitFor(() => expect(screen.getByTestId("probe").textContent).toBe("zh-Hans|dark"));
  });

  it("DB locale 非法值 → normalizeLocale 回落 zh-Hans", async () => {
    h.settingsGet.mockImplementation(async (_s: string, key: string) =>
      key === "theme" ? { mode: "light" } : { locale: "zh-CN" });
    renderApp();
    await waitFor(() => expect(screen.getByTestId("probe").textContent).toBe("zh-Hans|light"));
  });

  it("RTL locale：documentElement.dir = rtl", async () => {
    window.localStorage.setItem("aidog-settings", JSON.stringify({ locale: "ar-SA" }));
    renderApp();
    await waitFor(() => expect(document.documentElement.dir).toBe("rtl"));
  });
});

describe("AppContext — 更新与持久化", () => {
  it("setLocale：update → 双写（DB locale + localStorage）", async () => {
    renderApp();
    await settle();
    await act(async () => { latest!.setLocale("ar-SA"); });
    await waitFor(() => {
      expect(h.settingsSet).toHaveBeenCalledWith("app", "locale", { locale: "ar-SA" });
      expect(JSON.parse(window.localStorage.getItem("aidog-settings")!).locale).toBe("ar-SA");
      expect(latest!.locale).toBe("ar-SA");
    });
  });

  it("toggleMode：dark↔light 翻转并双写 + applyTheme", async () => {
    renderApp();
    await settle();
    await act(async () => { latest!.toggleMode(); });
    expect(latest!.themeMode).toBe("light");
    await waitFor(() => expect(h.settingsSet).toHaveBeenCalledWith("app", "theme", { mode: "light" }));
    expect(h.applyTheme).toHaveBeenCalledWith("light");
    await act(async () => { latest!.toggleMode(); });
    expect(latest!.themeMode).toBe("dark");
    expect(h.applyTheme).toHaveBeenLastCalledWith("dark");
  });

  it("setThemeMode 直设", async () => {
    renderApp();
    await settle();
    await act(async () => { latest!.setThemeMode("light"); });
    expect(latest!.themeMode).toBe("light");
    expect(h.applyTheme).toHaveBeenCalledWith("light");
  });

  it("DB 写失败仅吞错，localStorage 兜底；localStorage 写失败同样不炸", async () => {
    h.settingsSet.mockRejectedValue(new Error("db ro"));
    renderApp();
    await settle();
    const setSpy = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new Error("quota"); });
    await act(async () => { latest!.setThemeMode("light"); });
    expect(latest!.themeMode).toBe("light");
    setSpy.mockRestore();
  });

  it("reloadFromDB：从 DB 重读并覆盖本地", async () => {
    renderApp();
    await settle();
    h.settingsGet.mockResolvedValue({ mode: "light" });
    await act(async () => { await latest!.reloadFromDB(); });
    expect(latest!.themeMode).toBe("light");
    expect(JSON.parse(window.localStorage.getItem("aidog-settings")!).themeMode).toBe("light");
  });
});

describe("useApp 越界", () => {
  it("无 Provider 抛错", () => {
    const silence = vi.spyOn(console, "error").mockImplementation(() => {});
    expect(() => render(<Probe /> as ReactElement)).toThrow("useApp must be used within AppProvider");
    silence.mockRestore();
  });
});
