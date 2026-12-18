import { useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { proxyApi } from "../services/api";
import { listen, type UnlistenFn } from "../services/transport";
import { formatUptime } from "../utils/formatters";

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

const foldIcon = (
  <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
    <rect x="2.5" y="3" width="13" height="12" rx="2.5" />
    <path d="M7 3v12" />
  </svg>
);
const searchIcon = (
  <svg width="15" height="15" viewBox="0 0 18 18" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round">
    <circle cx="8" cy="8" r="5" />
    <path d="m12 12 3.5 3.5" />
  </svg>
);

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
  /** 可选未读 badge 计数（> 0 时显示）。 */
  badge?: number;
  /** 设置子页清单（命令面板与深链用；侧栏不渲染，子页只在设置页内导航出现）。 */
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

// ── Main Sidebar ──

const MINI_W = 64;
const FULL_W = 232;
const NARROW_PX = 900;

function readCollapsed(): boolean {
  if (window.innerWidth <= NARROW_PX) return true;
  try { return localStorage.getItem("aidog.sidebar.collapsed") === "1"; } catch { return false; }
}

/** 代理运行态与端口：挂载时取一次并每 15 秒刷新；取不到（浏览器形态 / 内核未起）时 running 为 null。 */
function useProxyState() {
  const [running, setRunning] = useState<boolean | null>(null);
  const [port, setPort] = useState<number | null>(null);
  const [startedAt, setStartedAt] = useState<number>(0);
  useEffect(() => {
    let live = true;
    const load = () => {
      try {
        // setRunning/setPort/setStartedAt 都是原始值，React 对 Object.is 相等自动跳过
        // 重渲染：兜底轮询数据不变时无重渲染、无排版绘制（验收线 0.01%/分钟下
        // 每次轮询的全页排版 + 绘制都会超线）。
        proxyApi.status().then((r) => { if (live) setRunning(r); }).catch(() => { if (live) setRunning(null); });
        proxyApi.getSettings().then((s) => { if (live) setPort(s.port); }).catch(() => {});
        proxyApi.statusDetail?.().then((d) => { if (live) setStartedAt(d.running ? d.started_at_ms : 0); }).catch(() => {});
      } catch { /* 传输层不可用 */ }
    };
    load();
    // 代理启停 / 设置变更已有 tray-refresh 事件，事件驱动即时刷新；常驻轮询只作
    // 兜底。15s / 60s 轮询实测都是可见窗口 WebContent CPU 的常驻大头（验收线
    // 0.01%/分钟下常驻周期唤醒超线），放宽到 30 分钟（A/B 实测见 useShellStatus.ts）。
    let unlisten: UnlistenFn | undefined;
    // listen 在无 EventSource 环境（测试 / 无传输层）同步抛，包 try/catch 吞掉，只剩兜底轮询。
    try {
      listen("tray-refresh", () => { if (live) load(); })
        .then((f) => { if (live) unlisten = f; else f(); })
        .catch(() => { /* 传输层不可用，只剩 30 分钟兜底轮询 */ });
    } catch { /* 同上 */ }
    const id = window.setInterval(load, 30 * 60_000);
    return () => { live = false; window.clearInterval(id); unlisten?.(); };
  }, []);
  return { running, port, startedAt };
}

export function Sidebar({ navItems, activeId, onNavigate, onOpenSearch }: SidebarProps) {
  const { t } = useTranslation();
  const proxy = useProxyState();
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
  // 分组默认全部折叠，只有当前页所在分组展开；用户点节头手动展开的分组记在这里。
  const [openedSection, setOpenedSection] = useState<Record<string, boolean>>({});

  // 顶级分组：相邻同 section key 聚为一节。
  const sections: { key: string; items: NavItem[] }[] = [];
  for (const it of navItems) {
    const sk = it.section ?? "";
    const last = sections[sections.length - 1];
    if (last && last.key === sk) last.items.push(it);
    else sections.push({ key: sk, items: [it] });
  }

  const liveState = proxy.running == null ? "unknown" : proxy.running ? "running" : "stopped";
  const liveTitle = proxy.running == null ? t("sidebar.proxyUnknown") : proxy.running ? t("sidebar.proxyRunning") : t("sidebar.proxyStopped");
  const liveAddr = `127.0.0.1:${proxy.port ?? "—"}`;
  const uptime = proxy.startedAt > 0 ? formatUptime(Date.now() - proxy.startedAt) : "—";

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
        background: "var(--bg-chrome)",
        borderRadius: 18,
        boxShadow: "var(--shadow-lg), 0 0 0 1px var(--border)",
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
        <div aria-hidden style={{
          width: 32, height: 32, borderRadius: 10, flexShrink: 0, display: "grid", placeItems: "center",
          background: "linear-gradient(135deg, var(--primary), color-mix(in srgb, var(--primary) 65%, var(--chart-7)))", color: "var(--primary-foreground)",
          fontFamily: "var(--font-display)", fontSize: 16, fontWeight: 800,
        }}>A</div>
        {!collapsed && (
          <div style={{ flex: 1, minWidth: 0, lineHeight: 1.2 }}>
            <b style={{ display: "block", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", color: "var(--text-primary)", fontFamily: "var(--font-display)", fontSize: 15, fontWeight: 700, letterSpacing: "-0.01em" }}>{t("app.title")}</b>
            <small title={t("sidebar.brandTagline")} style={{ display: "block", color: "var(--text-tertiary)", fontSize: 14, textWrap: "balance" }}>{t("sidebar.brandTagline")}</small>
          </div>
        )}
        <button
          id="g3-sidebar-collapse"
          type="button"
          className="g3-fold"
          title={collapsed ? t("sidebar.expand", "Expand sidebar") : t("sidebar.collapse", "Collapse sidebar")}
          aria-label={collapsed ? t("sidebar.expand", "Expand sidebar") : t("sidebar.collapse", "Collapse sidebar")}
          onClick={toggleCollapsed}
        >
          {foldIcon}
        </button>
      </div>

      {/* 代理状态卡 */}
      <div
        id="g3-sidebar-live"
        data-testid="sidebar-live"
        data-state={liveState}
        className="g3-live"
        title={`${liveTitle} · ${liveAddr}`}
        style={collapsed ? { justifyContent: "center", padding: "10px 0", margin: "0 0 8px" } : undefined}
      >
        <span className="g3-pulse" />
        {!collapsed && (
          <div style={{ minWidth: 0 }}>
            {liveTitle}
            <small style={{ fontVariantNumeric: "tabular-nums" }}><bdi>{liveAddr}</bdi> · <span data-testid="sidebar-uptime" data-value={uptime}>{t("sidebar.uptime", { value: uptime })}</span></small>
          </div>
        )}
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
          borderRadius: 10,
          background: "var(--secondary)",
          boxShadow: "inset 0 0 0 1px var(--border)",
          color: "var(--text-secondary)", fontSize: 14, cursor: "pointer", flexShrink: 0,
        }}
      >
        {searchIcon}
        {!collapsed && <span style={{ flex: 1, textAlign: "start" }}>{t("sidebar.searchPages", "Search pages")}</span>}
        {!collapsed && (
          <kbd dir="ltr" style={{ fontFamily: "var(--font-mono, monospace)", fontSize: 14, padding: "0 5px", borderRadius: 5, background: "var(--card)", boxShadow: "0 0 0 1px var(--border)", color: "var(--text-tertiary)" }}>⌘K</kbd>
        )}
      </button>

      {/* 导航：窗口矮时纵向滚动（minHeight:0 让 flex 子项 overflow 生效） */}
      <nav ref={navRef} style={{ flex: 1, minHeight: 0, display: "flex", flexDirection: "column", gap: 2, overflowY: "auto", padding: "0 4px", scrollbarWidth: "none" }}>
        {sections.map((sec) => {
          const activeInSection = sec.items.some((it) => it.id === activeId || activeId.startsWith(it.id + "/"));
          const sectionOpen = activeInSection || (openedSection[sec.key] ?? false);
          const hasHeader = sec.key !== "";
          const showBody = !hasHeader || collapsed || sectionOpen;
          return (
            <div key={sec.key || `_${sec.items[0].id}`} style={{ display: "flex", flexDirection: "column", gap: 2 }}>
              {hasHeader && (collapsed ? (
                <div aria-hidden style={{ height: 10, marginTop: 8, borderTop: "1px solid var(--border)" }} />
              ) : (
                <button
                  type="button"
                  className="g3-ghead"
                  data-testid={`nav-section-${sec.key}`}
                  aria-expanded={sectionOpen}
                  disabled={activeInSection}
                  onClick={() => setOpenedSection((s) => ({ ...s, [sec.key]: !sectionOpen }))}
                >
                  <span style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{t(sec.key)}</span>
                  {icons.chevron}
                </button>
              ))}
              {showBody && sec.items.map((item) => {
                // 带子页的项（设置总览）在任一子页下也高亮；子页导航只在设置页内。
                const isActive = item.id === activeId.split("/")[0];
                return (
                  <button
                    key={item.id}
                    type="button"
                    className="g3-item"
                    data-testid={`nav-item-${item.id}`}
                    data-state={isActive ? "active" : "idle"}
                    title={collapsed ? t(item.labelKey) : undefined}
                    style={collapsed ? { justifyContent: "center", padding: 0 } : undefined}
                    onClick={() => onNavigate(item.id)}
                  >
                    {(icons as Record<string, React.ReactNode>)[item.icon]}
                    {!collapsed && <span className="g3-item-t">{t(item.labelKey)}</span>}
                    {item.badge != null && item.badge > 0 && (collapsed ? (
                      <i data-testid={`nav-badge-dot-${item.id}`} aria-hidden style={{ position: "absolute", top: 5, insetInlineEnd: 9, width: 7, height: 7, borderRadius: "50%", background: "var(--warn)" }} />
                    ) : (
                      <span data-testid={`nav-badge-${item.id}`} className="g3-item-badge">
                        {item.badge > 99 ? "99+" : item.badge}
                      </span>
                    ))}
                  </button>
                );
              })}
            </div>
          );
        })}
      </nav>
    </aside>
  );
}
