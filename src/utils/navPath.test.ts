import { describe, expect, it } from "vitest";
import { navIdFromPath, routerBasename } from "./navPath";

describe("navIdFromPath", () => {
  it("一级 id", () => {
    expect(navIdFromPath("/logs")).toBe("logs");
    expect(navIdFromPath("/home")).toBe("home");
    expect(navIdFromPath("/middleware")).toBe("middleware");
  });

  it("settings 两段 id", () => {
    expect(navIdFromPath("/settings/api")).toBe("settings/api");
    expect(navIdFromPath("/settings/client_usage")).toBe("settings/client_usage");
  });

  it("尾斜杠归一", () => {
    expect(navIdFromPath("/logs/")).toBe("logs");
    expect(navIdFromPath("/settings/api/")).toBe("settings/api");
  });

  it("空段 / 无效段 / 多余层级 → null", () => {
    expect(navIdFromPath("/")).toBeNull();
    expect(navIdFromPath("")).toBeNull();
    expect(navIdFromPath("/bogus")).toBeNull();
    expect(navIdFromPath("/logs/extra")).toBeNull();
  });

  it("裸 settings 是合法父 id（回退 system tab）", () => {
    expect(navIdFromPath("/settings")).toBe("settings");
  });
});

describe("routerBasename", () => {
  it("浏览器 /ui 托管 → /ui，其余（webview 协议根）→ /", () => {
    // jsdom 默认 pathname 为 "/"
    expect(routerBasename()).toBe("/");
  });
});
