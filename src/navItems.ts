import type { NavItem } from "./components/Sidebar";

// J2c 信息架构：一级「首页」+ 四组（路由 / 洞察 / 工作台 / 设置与关于）。id 不变（NAV_IDS 是深链与持久化真值）。
// 无 section = 一级入口，不出节头。platforms 的显示名为「分组与平台」（nav.platforms）。
const ROUTING = "nav.section.routing";
const INSIGHT = "nav.section.insight";
const WORKBENCH = "nav.section.workbench";
const SETTINGS_ABOUT = "nav.section.settingsAbout";

export const WORKBENCH_IDS = new Set([
  "sessions", "skills", "mcp", "subagents", "variables", "plugins", "tools",
  "tool-log", "client-usage", "settings/client_usage",
]);

export const BASE_NAV: NavItem[] = [
  { id: "home", icon: "home", labelKey: "nav.home" },
  { id: "platforms", icon: "platforms", labelKey: "nav.platforms", section: ROUTING },
  { id: "platform-plugins", icon: "plugins", labelKey: "nav.platformPlugins", section: ROUTING },
  { id: "middleware", icon: "middleware", labelKey: "appSettings.middlewareTab", section: ROUTING },
  { id: "stats", icon: "stats", labelKey: "nav.stats", section: INSIGHT },
  { id: "client-usage", icon: "clientUsage", labelKey: "nav.clientUsage", section: INSIGHT },
  { id: "logs", icon: "logs", labelKey: "nav.logs", section: INSIGHT },
  { id: "request-log", icon: "logs", labelKey: "nav.requestLog", section: INSIGHT },
  { id: "tool-log", icon: "logs", labelKey: "nav.toolLog", section: INSIGHT },
  { id: "notifications", icon: "notifications", labelKey: "nav.notifications", section: INSIGHT },
  { id: "sessions", icon: "sessions", labelKey: "nav.sessions", section: WORKBENCH },
  { id: "skills", icon: "skills", labelKey: "nav.skills", section: WORKBENCH },
  { id: "mcp", icon: "mcp", labelKey: "nav.mcp", section: WORKBENCH },
  { id: "subagents", icon: "subagents", labelKey: "nav.subagents", section: WORKBENCH },
  { id: "context-compress", icon: "contextCompress", labelKey: "nav.contextCompress", section: WORKBENCH },
  { id: "variables", icon: "variables", labelKey: "nav.variables", section: WORKBENCH },
  { id: "plugins", icon: "plugins", labelKey: "nav.plugins", section: WORKBENCH },
  { id: "tools", icon: "tools", labelKey: "nav.tools", section: WORKBENCH },
  {
    id: "settings",
    icon: "settings",
    labelKey: "nav.settings",
    section: SETTINGS_ABOUT,
    children: [
      { id: "settings/system", labelKey: "appSettings.systemTab", group: "nav.settingsGroup.general" },
      { id: "settings/api", labelKey: "appSettings.apiTab", group: "nav.settingsGroup.general" },
      { id: "settings/client_usage", labelKey: "appSettings.clientUsageTab", group: "nav.settingsGroup.general" },
      { id: "settings/coding_tools", labelKey: "appSettings.cliIntegrationTab", group: "nav.settingsGroup.integration" },
      { id: "settings/claude", labelKey: "appSettings.claudeTab", group: "nav.settingsGroup.integration" },
      { id: "settings/codex", labelKey: "appSettings.codexTab", group: "nav.settingsGroup.integration" },
      { id: "settings/pi", labelKey: "appSettings.piTab", group: "nav.settingsGroup.integration" },
      { id: "settings/scheduling", labelKey: "appSettings.schedulingTab", group: "nav.settingsGroup.rulesNotify" },
      { id: "settings/notifications", labelKey: "appSettings.notificationsTab", group: "nav.settingsGroup.rulesNotify" },
      { id: "settings/pricing", labelKey: "appSettings.modelInfoTab", group: "nav.settingsGroup.config" },
      { id: "settings/tray", labelKey: "appSettings.trayTab", group: "nav.settingsGroup.config" },
      { id: "settings/popover", labelKey: "appSettings.popoverTab", group: "nav.settingsGroup.config" },
      { id: "settings/importexport", labelKey: "appSettings.importExportTab", group: "nav.settingsGroup.config" },
    ],
  },
  { id: "about", icon: "about", labelKey: "nav.about", section: SETTINGS_ABOUT },
];

// 持久化的导航 id 须在清单内（含 settings 子页）。
export const NAV_IDS = BASE_NAV.flatMap((n) => [n.id, ...(n.children?.map((c) => c.id) ?? [])]);


// 旧持久化 id → 新 id。
export const NAV_ALIASES: Record<string, string> = { "settings/middleware": "middleware" };
