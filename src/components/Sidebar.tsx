import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useApp } from "../context/AppContext";
import { ALL_LOCALES } from "../locales";
import { IconGlobe } from "./icons";
import { Button } from "@/components/ui/button";
import { makeRipple } from "../utils/motion";
import { useThemeMode } from "../themes/useThemeMode";

// ── SVG Icons ──

const icons = {
  home: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M2.5 8 9 2.5 15.5 8" />
      <path d="M4 7v8h10V7" />
      <path d="M7 15v-4h4v4" />
    </svg>
  ),
  proxy: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 9h12M7 5l-4 4 4 4M13 5l4 4-4 4" />
    </svg>
  ),
  platforms: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <rect x="2" y="2" width="6" height="6" rx="1.5" />
      <rect x="10" y="2" width="6" height="6" rx="1.5" />
      <rect x="2" y="10" width="6" height="6" rx="1.5" />
      <rect x="10" y="10" width="6" height="6" rx="1.5" />
    </svg>
  ),
  groups: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M6 3h10M6 9h10M6 15h10M2 3h.01M2 9h.01M2 15h.01" />
    </svg>
  ),
  settings: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M7.2 1.5h3.6l.6 2.2a6 6 0 012 1.15l2.2-.55 1.8 3.12-1.8 1.48a6 6 0 010 2.4l1.8 1.48-1.8 3.12-2.2-.55a6 6 0 01-2 1.15l-.6 2.2H7.2l-.6-2.2a6 6 0 01-2-1.15l-2.2.55-1.8-3.12 1.8-1.48a6 6 0 010-2.4L.6 7.42l1.8-3.12 2.2.55a6 6 0 012-1.15z" />
      <circle cx="9" cy="9" r="2.5" />
    </svg>
  ),
  logs: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 3h12v12H3z" />
      <path d="M6 6h6M6 9h4M6 12h5" />
    </svg>
  ),
  codex: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M10 2L3 10h4l-1 6 7-8h-4l1-6z" />
    </svg>
  ),
  stats: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 15V8M7 15V5M11 15V10M15 15V3" />
    </svg>
  ),
  notifications: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M9 2a5 5 0 00-5 5c0 4-1.5 5-1.5 5h13S14 11 14 7a5 5 0 00-5-5z" />
      <path d="M7.5 15a1.5 1.5 0 003 0" />
    </svg>
  ),
  clientUsage: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <rect x="2" y="3" width="14" height="11" rx="2" />
      <path d="M6 8h6M6 11h4" />
    </svg>
  ),
  sessions: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 3.5h12a1 1 0 0 1 1 1V11a1 1 0 0 1-1 1H8l-3.5 3v-3H3a1 1 0 0 1-1-1V4.5a1 1 0 0 1 1-1z" />
      <path d="M5.5 7h7M5.5 9.5h4" />
    </svg>
  ),
  skills: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M9 1.5l2 4.5 4.5.5-3.4 3 1 4.5L9 13.5 4.9 16l1-4.5L2.5 6.5 7 6z" />
    </svg>
  ),
  mcp: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <rect x="2" y="2.5" width="5.5" height="5.5" rx="1" />
      <rect x="10.5" y="10" width="5.5" height="5.5" rx="1" />
      <path d="M7.75 5.25h2.5a2 2 0 0 1 2 2v2.75" />
    </svg>
  ),
  subagents: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <circle cx="9" cy="5" r="2.5" />
      <path d="M4 15.5a5 5 0 0 1 10 0" />
      <path d="M2 9.5h2M14 9.5h2" />
    </svg>
  ),
  contextCompress: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 3l4 4M7 3.5V7H3.5M15 15l-4-4M11 14.5V11h3.5M15 3l-4 4M11 3.5V7h3.5M3 15l4-4M7 14.5V11H3.5" />
    </svg>
  ),
  variables: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M2 3h4l3 5-3 7H2M16 3h-4l-3 5 3 7h4" />
    </svg>
  ),
  plugins: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M7 2.5h4v2.2a1.8 1.8 0 1 0 2.3 1.8V8.5h2.2v4H13.3v2.3a1.8 1.8 0 1 1-1.8 2.3H9.5v-2.2H5.5V11H3.2a1.8 1.8 0 1 1 0-3.6V5.5H7v-3z" />
    </svg>
  ),
  tools: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M11.5 2.5a3.5 3.5 0 0 0-3.2 4.9L2.7 13a1.4 1.4 0 0 0 2 2l5.6-5.6a3.5 3.5 0 0 0 4.9-3.2l-2.2 2.2-1.9-.4-.4-1.9z" />
    </svg>
  ),
  middleware: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M9 2 2 5.5 9 9l7-3.5z" />
      <path d="m2 9 7 3.5L16 9" />
      <path d="m2 12.5 7 3.5 7-3.5" />
    </svg>
  ),
  about: (
    <svg width="18" height="18" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <circle cx="9" cy="9" r="7" />
      <path d="M9 8v4.5" />
      <path d="M9 5.5h.01" />
    </svg>
  ),
  chevron: (
    <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M3 4.5L6 7.5L9 4.5" />
    </svg>
  ),
  sun: (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
      <circle cx="8" cy="8" r="3" />
      <path d="M8 1v2M8 13v2M1 8h2M13 8h2M3.05 3.05l1.41 1.41M11.54 11.54l1.41 1.41M3.05 12.95l1.41-1.41M11.54 4.46l1.41-1.41" />
    </svg>
  ),
  moon: (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
      <path d="M14 8.5A6 6 0 018.5 2 6.5 6.5 0 1014 8.5z" />
    </svg>
  ),
};

// ── Types ──

/** 折叠子菜单项（如 settings 下的子页）。id 用 "<parent>/<sub>" 复合形式。 */
export interface NavChild {
  id: string;
  labelKey: string;
  /** 分组标题 i18n key；相邻同 group 的子项归为一节。 */
  group: string;
}

export interface NavItem {
  id: string;
  icon: string;
  labelKey: string;
  /** 所属 section（顶级分组）i18n key；相邻同 section 归为一节，节头可折叠。 */
  section?: string;
  /** 该 section 初始折叠（当前页所在分组仍展开）；放在 section 内任一项上即可。 */
  defaultClosed?: boolean;
  /** 可选未读 badge 计数（> 0 时显示）。 */
  badge?: number;
  /** 可选折叠子菜单；存在时该项渲染为可展开分组。 */
  children?: NavChild[];
}

/** 跨页快捷跳转携带的筛选上下文（平台→日志 / 分组→统计 等）。 */
export interface NavContext {
  platformId?: number;
  platformName?: string;
  groupId?: string;
  groupKey?: string;
  model?: string;
  /** 进入日志页后自动打开的 proxy_log id（分组「最近请求」跳转用）。 */
  logId?: string;
  /** 进入日志页后按 session_key 过滤（magpie 票 09 会话统计下钻）。 */
  sessionKey?: string;
  /** 进入日志页后按客户端码过滤（issue #66 统计页会话下钻）。 */
  clients?: string[];
  /** 经导航进入平台页时以「复制」（新建态）而非「编辑」打开目标平台。 */
  duplicate?: boolean;
  /** 经导航进入平台页时打开详情全页（分组页卡片「详情」入口，T2）。 */
  detail?: boolean;
}

interface SidebarProps {
  navItems: NavItem[];
  activeId: string;
  onNavigate: (id: string, context?: NavContext) => void;
  /** 打开 ⌘K 命令对话框（App 层挂 CommandPalette）。 */
  onOpenSearch?: () => void;
}

// ── Dropdown Component ──

function Dropdown({
  trigger,
  children,
  open,
  onToggle,
  align = "left",
}: {
  trigger: React.ReactNode;
  children: React.ReactNode;
  open: boolean;
  onToggle: () => void;
  align?: "left" | "right";
}) {
  return (
    <div style={{ position: "relative" }}>
      <div onClick={onToggle} style={{ cursor: "pointer" }}>
        {trigger}
      </div>
      {open && (
        <>
          <div
            style={{ position: "fixed", inset: 0, zIndex: 99 }}
            onClick={onToggle}
          />
          <div
            className="animate-fade-in-200"
            style={{
              background: "var(--popover)",
              borderRadius: "var(--radius-md)",
              boxShadow: "var(--shadow-lg), 0 0 0 1px var(--border)",
              position: "absolute",
              bottom: "100%",
              [align]: 0,
              marginBottom: 6,
              minWidth: 180,
              padding: 6,
              zIndex: 100,
            }}
          >
            {children}
          </div>
        </>
      )}
    </div>
  );
}

function DropdownItem({
  active,
  children,
  onClick,
}: {
  active?: boolean;
  children: React.ReactNode;
  onClick: () => void;
}) {
  return (
    <Button
      variant="ghost"
      className={active ? "ripple" : "ripple hover-lift"}
      style={{
        width: "100%",
        justifyContent: "flex-start",
        gap: 8,
        padding: "8px 10px",
        fontSize: 14,
        fontWeight: active ? 600 : 400,
        // 选中项的字与左侧竖条走 --accent / --accent-edge，不走 --primary：
        // --primary 是「填充色」，深色下是近黑（#101012），拿它当字色 = 近黑字压在
        // 近黑底上，整条菜单项看不见（用户 2026-09-23 实机报的就是这个）。
        // --accent 映射的是 token 的 accent-text（深色更亮 / 浅色更暗），是给字用的那档。
        color: active ? "var(--accent)" : "var(--text-primary)",
        background: active ? "var(--accent-subtle)" : "transparent",
        borderRadius: "var(--radius-sm)",
        height: "auto",
        boxShadow: active ? "inset 2px 0 0 var(--accent-edge), 0 0 8px color-mix(in srgb, var(--accent) 22%, transparent)" : "none",
      }}
      onClick={(e) => { makeRipple(e); onClick(); }}
    >
      <span style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
        {children}
      </span>
    </Button>
  );
}

// ── Main Sidebar ──

const MINI_W = 64;
const FULL_W = 232;
const NARROW_PX = 900;

function readCollapsed(): boolean {
  if (window.innerWidth <= NARROW_PX) return true;
  try { return localStorage.getItem("aidog.sidebar.collapsed") === "1"; } catch { return false; }
}

export function Sidebar({ navItems, activeId, onNavigate, onOpenSearch }: SidebarProps) {
  const { t } = useTranslation();
  const { locale, setLocale } = useApp();
  const mode = useThemeMode();
  const [langOpen, setLangOpen] = useState(false);
  // 64px 图标栏 ↔ 232px；窗口 ≤900px 默认收起（不写 localStorage，宽窗口回来仍按用户记忆）。
  const [collapsed, setCollapsed] = useState(readCollapsed);
  const toggleCollapsed = () => setCollapsed((v) => {
    try { localStorage.setItem("aidog.sidebar.collapsed", v ? "0" : "1"); } catch { /* 私有模式等 */ }
    return !v;
  });
  useEffect(() => {
    const onResize = () => { if (window.innerWidth <= NARROW_PX) setCollapsed(true); };
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  // 当前页所在项滚进可见区（窗口矮、分组展开多时 nav 会溢出）。
  const navRef = useRef<HTMLElement>(null);
  useEffect(() => {
    navRef.current?.querySelector<HTMLElement>('[data-state="active"]')?.scrollIntoView?.({ block: "nearest" });
  }, [activeId, collapsed]);
  // 分组折叠态：用户 toggle 覆盖；当前页所在分组不可折叠。
  const [collapsedSection, setCollapsedSection] = useState<Record<string, boolean>>(() => {
    const init: Record<string, boolean> = {};
    for (const it of navItems) if (it.section && it.defaultClosed) init[it.section] = true;
    return init;
  });

  // 顶级分组：相邻同 section key 聚为一节。
  const sections: { key: string; items: NavItem[] }[] = [];
  for (const it of navItems) {
    const sk = it.section ?? "";
    const last = sections[sections.length - 1];
    if (last && last.key === sk) last.items.push(it);
    else sections.push({ key: sk, items: [it] });
  }

  const itemStyle = (on: boolean): React.CSSProperties => ({
    justifyContent: collapsed ? "center" : "flex-start",
    gap: collapsed ? 0 : 10,
    padding: collapsed ? 0 : "0 10px",
    height: 34,
    width: "100%",
    fontWeight: on ? 600 : 500,
    color: on ? "var(--primary)" : "var(--text-secondary)",
    background: on ? "var(--accent-subtle)" : "transparent",
    borderRadius: "var(--radius-md)",
    fontSize: 14,
    position: "relative",
    flexShrink: 0,
  });
  const onBar: React.CSSProperties = { position: "absolute", insetInlineStart: -4, top: 9, bottom: 9, width: 3, borderRadius: 3, background: "var(--primary)" };

  return (
    <aside
      id="g3-sidebar"
      data-state={collapsed ? "collapsed" : "expanded"}
      style={{
        width: collapsed ? MINI_W : FULL_W,
        minWidth: collapsed ? MINI_W : FULL_W,
        height: "100%",
        display: "flex",
        flexDirection: "column",
        padding: collapsed ? "12px 6px" : "12px 8px",
        gap: 4,
        background: "var(--bg-chrome)",
        borderRadius: "var(--radius-lg)",
        boxShadow: "var(--shadow-md), 0 0 0 1px var(--border)",
        transition: "width 180ms cubic-bezier(0.4, 0, 0.2, 1)",
        overflow: "hidden",
      }}
    >
      {/* 品牌行 + 折叠开关 */}
      <div style={{
        padding: collapsed ? "4px 0 10px" : "4px 8px 12px",
        display: "flex",
        flexDirection: collapsed ? "column" : "row",
        alignItems: "center",
        gap: collapsed ? 8 : 10,
      }}>
        <img
          src={`${import.meta.env.BASE_URL}logo-${mode}.svg`}
          alt="logo"
          style={{ width: 32, height: 32, flexShrink: 0 }}
        />
        {!collapsed && (
          <span style={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: "var(--text-primary)", fontFamily: "var(--font-display)", fontSize: 15, fontWeight: 700, letterSpacing: "-0.01em" }}>{t("app.title")}</span>
        )}
        <Button
          id="g3-sidebar-collapse"
          variant="ghost"
          title={collapsed ? t("sidebar.expand", "Expand sidebar") : t("sidebar.collapse", "Collapse sidebar")}
          aria-label={collapsed ? t("sidebar.expand", "Expand sidebar") : t("sidebar.collapse", "Collapse sidebar")}
          onClick={toggleCollapsed}
          style={{ padding: 0, width: 28, height: 28, minWidth: 0, fontSize: 14, color: "var(--text-secondary)", borderRadius: "var(--radius-md)" }}
        >
          {collapsed ? "»" : "«"}
        </Button>
      </div>

      {/* ⌘K：打开居中命令对话框 */}
      <button
        type="button"
        id="g3-sidebar-search"
        onClick={onOpenSearch}
        title={t("sidebar.searchPages", "Search pages")}
        aria-label={t("sidebar.searchPages", "Search pages")}
        style={{
          margin: collapsed ? "0 0 8px" : "0 4px 8px",
          height: 34,
          width: collapsed ? "100%" : "calc(100% - 8px)",
          display: "flex", alignItems: "center", justifyContent: collapsed ? "center" : "flex-start", gap: 8,
          padding: collapsed ? 0 : "0 10px",
          borderRadius: "var(--radius-md)",
          background: "var(--secondary)",
          boxShadow: "inset 0 0 0 1px var(--border)",
          color: "var(--text-secondary)", fontSize: 14, cursor: "pointer", flexShrink: 0,
        }}
      >
        <span aria-hidden>⌕</span>
        {!collapsed && <span style={{ flex: 1, textAlign: "start" }}>{t("sidebar.searchPages", "Search pages")}</span>}
        {!collapsed && (
          <kbd style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, padding: "0 5px", borderRadius: 5, background: "var(--card)", boxShadow: "0 0 0 1px var(--border)", color: "var(--text-tertiary)" }}>⌘K</kbd>
        )}
      </button>

      {/* 导航：窗口矮时纵向滚动（minHeight:0 让 flex 子项 overflow 生效） */}
      <nav ref={navRef} style={{ flex: 1, minHeight: 0, display: "flex", flexDirection: "column", gap: 2, overflowY: "auto", padding: "0 4px", scrollbarWidth: "none" }}>
        {sections.map((sec) => {
          const activeInSection = sec.items.some((it) => it.id === activeId || activeId.startsWith(it.id + "/"));
          const sectionCollapsed = (collapsedSection[sec.key] ?? false) && !activeInSection;
          const hasHeader = sec.key !== "";
          const childOwners = sec.items.filter((it) => it.children && it.children.length > 0);
          const showBody = !hasHeader || collapsed || !sectionCollapsed;
          return (
            <div key={sec.key || `_${sec.items[0].id}`} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
              {hasHeader && (collapsed ? (
                <div aria-hidden style={{ height: 10, marginTop: 8, borderTop: "1px solid var(--border)" }} />
              ) : (
                <Button
                  variant="ghost"
                  data-testid={`nav-section-${sec.key}`}
                  aria-expanded={!sectionCollapsed}
                  disabled={activeInSection}
                  style={{
                    justifyContent: "space-between",
                    marginTop: 10,
                    height: 28,
                    padding: "0 10px",
                    fontSize: 14,
                    fontWeight: 600,
                    color: "var(--text-tertiary)",
                    letterSpacing: "0.08em",
                    background: "transparent",
                    opacity: 1,
                  }}
                  onClick={() => setCollapsedSection((s) => ({ ...s, [sec.key]: !sectionCollapsed }))}
                >
                  <span style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{t(sec.key)}</span>
                  {/* 当前页所在分组不可折叠：不画箭头 */}
                  {!activeInSection && (
                    <span style={{ opacity: 0.6, transform: sectionCollapsed ? "rotate(-90deg)" : "none", transition: "transform 200ms", display: "inline-flex" }}>{icons.chevron}</span>
                  )}
                </Button>
              ))}
              {showBody && sec.items.map((item) => {
                // 带子页的项（设置总览）只在恰为该 id 时高亮；子页高亮在子项上。
                const isActive = item.children ? activeId === item.id : item.id === activeId.split("/")[0];
                return (
                  <Button
                    key={item.id}
                    variant="ghost"
                    data-testid={`nav-item-${item.id}`}
                    data-state={isActive ? "active" : "idle"}
                    className={isActive ? "ripple" : "ripple hover-lift"}
                    title={collapsed ? t(item.labelKey) : undefined}
                    style={itemStyle(isActive)}
                    onClick={(e) => { makeRipple(e); onNavigate(item.id); }}
                  >
                    {isActive && <i aria-hidden style={onBar} />}
                    <span style={{ display: "flex", alignItems: "center", opacity: isActive ? 1 : 0.7 }}>
                      {(icons as Record<string, React.ReactNode>)[item.icon]}
                    </span>
                    {!collapsed && <span style={{ flex: 1, minWidth: 0, textAlign: "start", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{t(item.labelKey)}</span>}
                    {item.badge != null && item.badge > 0 && (collapsed ? (
                      <i data-testid={`nav-badge-dot-${item.id}`} aria-hidden style={{ position: "absolute", top: 5, insetInlineEnd: 9, width: 7, height: 7, borderRadius: "50%", background: "var(--warn)" }} />
                    ) : (
                      <span
                        data-testid={`nav-badge-${item.id}`}
                        style={{ fontSize: 14, fontWeight: 600, minWidth: 18, height: 18, padding: "0 6px", borderRadius: 999, background: "var(--warn-bg)", color: "var(--warn)", display: "inline-flex", alignItems: "center", justifyContent: "center" }}
                      >
                        {item.badge > 99 ? "99+" : item.badge}
                      </span>
                    ))}
                  </Button>
                );
              })}
              {/* 设置子页：按小标题分组，常显于分组内；图标栏不显示 */}
              {showBody && !collapsed && childOwners.map((owner) => {
                const groups: { key: string; items: NavChild[] }[] = [];
                for (const c of owner.children!) {
                  const last = groups[groups.length - 1];
                  if (last && last.key === c.group) last.items.push(c);
                  else groups.push({ key: c.group, items: [c] });
                }
                return groups.map((g) => (
                  <div key={g.key} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
                    <div style={{ padding: "8px 10px 2px 38px", fontSize: 14, color: "var(--text-tertiary)" }}>{t(g.key)}</div>
                    {g.items.map((c) => {
                      const childActive = activeId === c.id;
                      return (
                        <Button
                          variant="ghost"
                          key={c.id}
                          data-testid={`nav-child-${c.id}`}
                          data-state={childActive ? "active" : "idle"}
                          className={childActive ? "ripple" : "ripple hover-lift"}
                          style={{ ...itemStyle(childActive), paddingInlineStart: 38, height: 30, fontSize: 14 }}
                          onClick={(e) => { makeRipple(e); onNavigate(c.id); }}
                        >
                          {childActive && <i aria-hidden style={onBar} />}
                          <span style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{t(c.labelKey)}</span>
                        </Button>
                      );
                    })}
                  </div>
                ));
              })}
            </div>
          );
        })}
      </nav>

      {/* 底部：用户区行 + 语言 */}
      <div style={{ display: "flex", flexDirection: "column", gap: 4, paddingTop: 10, borderTop: "1px solid var(--border)" }}>
        <div id="g3-sidebar-user" style={{
          display: "flex", gap: 8, alignItems: "center", justifyContent: collapsed ? "center" : "flex-start",
          padding: collapsed ? "6px 0" : "6px 8px", fontSize: 14, color: "var(--text-secondary)", whiteSpace: "nowrap",
        }}>
          <span style={{
            width: 26, height: 26, borderRadius: "50%",
            background: "color-mix(in srgb, var(--primary) 14%, transparent)", color: "var(--primary)",
            display: "inline-flex", alignItems: "center", justifyContent: "center", fontWeight: 700, fontSize: 14, flexShrink: 0,
          }}>L</span>
          {!collapsed && (
            <>
              <span style={{ overflow: "hidden", textOverflow: "ellipsis" }}>{t("sidebar.localInstance", "Local instance")}</span>
              <span style={{ marginInlineStart: "auto", display: "inline-flex", alignItems: "center", gap: 4, flexShrink: 0 }}>
                <span style={{ width: 6, height: 6, borderRadius: "50%", background: "var(--color-success)", display: "inline-block" }} />
                {t("sidebar.running", "Running")}
              </span>
            </>
          )}
        </div>

        {!collapsed && (
          <Dropdown
            open={langOpen}
            onToggle={() => setLangOpen((v) => !v)}
            trigger={
              <Button variant="ghost" className="ripple hover-lift" style={{
                width: "100%", justifyContent: "space-between", fontSize: 14, padding: "7px 10px",
                color: "var(--text-secondary)", height: "auto",
              }}
              onClick={makeRipple}
              >
                <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}><IconGlobe size={14} /> {t(`lang.${locale}`)}</span>
                <span style={{ opacity: 0.4 }}>{icons.chevron}</span>
              </Button>
            }
          >
            {ALL_LOCALES.map((loc) => (
              <DropdownItem
                key={loc}
                active={loc === locale}
                onClick={() => { setLocale(loc); setLangOpen(false); }}
              >
                {t(`lang.${loc}`)}
              </DropdownItem>
            ))}
          </Dropdown>
        )}
      </div>
    </aside>
  );
}
