import { describe, it, expect } from "vitest";
import { BASE_NAV, NAV_IDS, NAV_ALIASES } from "./navItems";

const idsOf = (section: string) => BASE_NAV.filter((n) => n.section === section).map((n) => n.id);

describe("导航：J2c 四组信息架构", () => {
  it("一级首页无分组；四组按 路由 / 洞察 / 工作台 / 设置与关于 排列", () => {
    expect(BASE_NAV[0]).toMatchObject({ id: "home" });
    expect(BASE_NAV[0].section).toBeUndefined();
    const order: string[] = [];
    for (const n of BASE_NAV) if (n.section && order[order.length - 1] !== n.section) order.push(n.section);
    expect(order).toEqual(["nav.section.routing", "nav.section.insight", "nav.section.workbench", "nav.section.settingsAbout"]);
  });

  it("各组成员", () => {
    expect(idsOf("nav.section.routing")).toEqual(["platforms", "platform-plugins", "middleware"]);
    expect(idsOf("nav.section.insight")).toEqual(["stats", "client-usage", "logs", "request-log", "tool-log", "notifications"]);
    expect(idsOf("nav.section.workbench")).toEqual(["sessions", "skills", "mcp", "subagents", "context-compress", "variables", "plugins", "tools"]);
    expect(idsOf("nav.section.settingsAbout")).toEqual(["settings", "about"]);
  });

  it("id 清单固定（深链与持久化真值）：33 个，含设置 13 个子页", () => {
    expect(NAV_IDS).toHaveLength(33);
    expect(NAV_IDS.filter((i) => i.startsWith("settings/"))).toHaveLength(13);
  });

  it("设置子页分 通用 / 集成 / 规则与通知 / 配置 四个小标题", () => {
    const settings = BASE_NAV.find((n) => n.id === "settings")!;
    const groups = [...new Set(settings.children!.map((c) => c.group))];
    expect(groups).toEqual([
      "nav.settingsGroup.general", "nav.settingsGroup.integration", "nav.settingsGroup.rulesNotify", "nav.settingsGroup.config",
    ]);
    expect(settings.children!.map((c) => c.id)).not.toContain("settings/middleware");
  });

  it("旧 id 映射到合法的新 id", () => {
    expect(NAV_IDS).toContain(NAV_ALIASES["settings/middleware"]);
  });
});
