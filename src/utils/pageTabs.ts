import { useEffect, useState } from "react";
import { useInRouterContext, useLocation, useNavigate } from "react-router";

// 页面级 tab 写进网址：`/ui/<nav id>/<tab>`（settings 子页为 `settings/<页>/<tab>`）。
// 表里登记的页面才有 tab 段；`sub` 里的 tab 允许再带一段详情 id（如 platform-plugins/markets/<市场 id>、platform-plugins/installed/<包 id>）。
// navPath.navIdFromPath 与 usePageTab 共用这张表，是 tab 段合法性的唯一来源。
export interface PageTabDef {
  tabs: readonly string[];
  default: string;
  sub?: readonly string[];
}

export const PAGE_TABS: Record<string, PageTabDef> = {
  "platform-plugins": { tabs: ["installed", "catalog", "markets"], default: "installed", sub: ["markets", "installed"] },
  plugins: { tabs: ["claude", "codex"], default: "claude" },
  "context-compress": { tabs: ["rtk", "sqz", "ctxmode"], default: "rtk" },
  stats: { tabs: ["trend", "share", "density", "quota", "sessions"], default: "trend" },
  // 与 components/sessions/ClientIcon.tsx::SESSION_CLIENTS 的 code 同步（pageTabs.test 锁定）。
  sessions: { tabs: ["all", "claude_code", "codex", "gemini_cli", "opencode"], default: "all" },
  "settings/pricing": { tabs: ["models", "platforms", "simulator"], default: "models" },
};

/** `rest` = nav id 之后的段；合法 = 空 / 已登记 tab / 允许详情段的 tab + 一个非空详情段。 */
export function isValidTabRest(def: PageTabDef, rest: string[]): boolean {
  if (rest.length === 0) return true;
  if (!def.tabs.includes(rest[0])) return false;
  if (rest.length === 1) return true;
  return rest.length === 2 && rest[1] !== "" && (def.sub?.includes(rest[0]) ?? false);
}

export interface PageTabState {
  tab: string;
  /** 详情段（如市场 id），无则 undefined。 */
  sub: string | undefined;
  /** 切换 tab（push 历史）；可带详情段。 */
  setTab: (tab: string, sub?: string) => void;
}

/**
 * 页面级 tab ↔ 网址。
 * - 网址 `/<navId>/<tab>[/<sub>]` 是权威；无 tab 段（`/<navId>`）replace 到默认 tab。
 * - webview 协议根（网址不带段、非 /ui 托管）不写网址，沿用本地 state（对齐 routeSync 的记忆页约定）。
 * - 没有 Router 上下文（单元测试直接渲染页面）时退化为本地 state。
 */
export function usePageTab(navId: string): PageTabState {
  const def = PAGE_TABS[navId];
  const inRouter = useInRouterContext();
  // inRouter 在组件生命周期内恒定，条件调用 hook 安全。
  // eslint-disable-next-line react-hooks/rules-of-hooks
  const location = inRouter ? useLocation() : null;
  // eslint-disable-next-line react-hooks/rules-of-hooks
  const navigate = inRouter ? useNavigate() : null;
  const [local, setLocal] = useState<{ tab: string; sub?: string }>({ tab: def.default });

  const segs = (location?.pathname ?? "").replace(/^\/+|\/+$/g, "").split("/");
  const k = navId.split("/").length;
  const inUrl = location !== null && segs.slice(0, k).join("/") === navId;
  const rest = inUrl ? segs.slice(k) : [];
  const urlTab = inUrl && rest[0] && def.tabs.includes(rest[0]) ? rest[0] : null;
  const uiHosted = typeof window !== "undefined" && window.location.pathname.startsWith("/ui");
  const writeUrl = navigate !== null && (inUrl || uiHosted);

  const tab = urlTab ?? local.tab;
  const sub = urlTab ? rest[1] : local.sub;

  useEffect(() => {
    if (navigate && inUrl && rest.length === 0) navigate(`/${navId}/${def.default}`, { replace: true });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inUrl, rest.length, navId]);

  const setTab = (next: string, nextSub?: string) => {
    setLocal({ tab: next, sub: nextSub });
    if (writeUrl) navigate(`/${navId}/${next}${nextSub ? `/${nextSub}` : ""}`);
  };
  return { tab, sub, setTab };
}
