import { beforeEach, describe, expect, it, vi } from "vitest";
import { loadUiState, resetUiState, uiGet, uiRemove, uiSet } from "./uiState";

const api = vi.hoisted(() => ({ get: vi.fn(), set: vi.fn(), delete: vi.fn() }));
vi.mock("../services/api/settings", () => ({ settingsApi: api }));

beforeEach(() => {
  resetUiState();
  vi.clearAllMocks();
  api.set.mockResolvedValue(undefined);
  api.delete.mockResolvedValue(undefined);
});

describe("uiState", () => {
  it("启动读库，不把默认值写回库", async () => {
    api.get.mockImplementation(async (_scope: string, key: string) => (key === "aidog.lastNav" ? "logs" : null));
    await loadUiState();
    expect(uiGet("aidog.lastNav")).toBe("logs");
    expect(uiGet("aidog.platforms.view")).toBeNull();
    expect(api.get).toHaveBeenCalledWith("ui", "aidog.sidebar.collapsed");
    expect(api.get).toHaveBeenCalledTimes(6);
    expect(api.set).not.toHaveBeenCalled();
  });

  it("写与删直达库", async () => {
    uiSet("aidog.platforms.view", "platform");
    expect(uiGet("aidog.platforms.view")).toBe("platform");
    await vi.waitFor(() => expect(api.set).toHaveBeenCalledWith("ui", "aidog.platforms.view", "platform"));
    uiRemove("aidog.platforms.view");
    expect(uiGet("aidog.platforms.view")).toBeNull();
    await vi.waitFor(() => expect(api.delete).toHaveBeenCalledWith("ui", "aidog.platforms.view"));
  });

  it("读库失败或卡住不阻断启动；迟到的读值不盖掉本次写入", async () => {
    api.get.mockRejectedValue(new Error("down"));
    await loadUiState();
    expect(uiGet("aidog.lastNav")).toBeNull();

    let late!: (v: string) => void;
    api.get.mockReturnValue(new Promise((resolve) => { late = resolve; }));
    await loadUiState(["aidog.lastNav"], 1);
    uiSet("aidog.lastNav", "home");
    late("logs");
    await Promise.resolve();
    expect(uiGet("aidog.lastNav")).toBe("home");
  });
});
