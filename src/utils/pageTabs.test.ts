import { describe, expect, it } from "vitest";
import { SESSION_CLIENTS } from "../components/sessions/ClientIcon";
import { NAV_IDS } from "../navItems";
import { isNotFoundPath, navIdFromPath } from "./navPath";
import { PAGE_TABS, isValidTabRest } from "./pageTabs";

describe("页面级 tab 路由", () => {
  it("PAGE_TABS 的页面都是合法 nav id，默认 tab 在清单内", () => {
    for (const [nav, def] of Object.entries(PAGE_TABS)) {
      expect(NAV_IDS).toContain(nav);
      expect(def.tabs).toContain(def.default);
    }
  });

  it("sessions tab = all + SESSION_CLIENTS", () => {
    expect(PAGE_TABS.sessions.tabs).toEqual(["all", ...SESSION_CLIENTS.map((c) => c.code)]);
  });

  it("<nav>/<tab> 解析回 nav id，含 settings 三段", () => {
    expect(navIdFromPath("/platform-plugins/catalog")).toBe("platform-plugins");
    expect(navIdFromPath("/stats/quota/")).toBe("stats");
    expect(navIdFromPath("/settings/pricing/simulator")).toBe("settings/pricing");
    expect(navIdFromPath("/sessions/codex")).toBe("sessions");
  });

  it("市场详情只允许 markets 带一段", () => {
    expect(navIdFromPath("/platform-plugins/markets/abc123")).toBe("platform-plugins");
    expect(navIdFromPath("/platform-plugins/catalog/abc")).toBeNull();
    expect(navIdFromPath("/platform-plugins/markets/a/b")).toBeNull();
  });

  it("无效 tab / 未登记页面带 tab → 404", () => {
    expect(isNotFoundPath("/platform-plugins/bogus")).toBe(true);
    expect(isNotFoundPath("/logs/trend")).toBe(true);
    expect(isNotFoundPath("/settings/pricing/bogus")).toBe(true);
    expect(isNotFoundPath("/settings/nope/models")).toBe(true);
    expect(isNotFoundPath("/platform-plugins/installed")).toBe(false);
  });
});

describe("platform-plugins 已安装详情段（F11）", () => {
  it("installed/<包 id> 合法，installed 无详情也合法，catalog 不允许详情", () => {
    const def = PAGE_TABS["platform-plugins"];
    expect(isValidTabRest(def, ["installed", "some.pkg"])).toBe(true);
    expect(isValidTabRest(def, ["installed"])).toBe(true);
    expect(isValidTabRest(def, ["catalog", "x"])).toBe(false);
  });
});
