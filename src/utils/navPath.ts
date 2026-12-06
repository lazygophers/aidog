import { NAV_IDS, NAV_ALIASES } from "../navItems";
import { PAGE_TABS, isValidTabRest } from "./pageTabs";

// 路由 basename：浏览器托管在代理端口 /ui/ 下（ADR 0010），桌面 webview 从协议根加载——
// 按文档 URL 现场判，同一份 dist 两处都不用改。
export function routerBasename(): string {
  return window.location.pathname.startsWith("/ui") ? "/ui" : "/";
}

// 路由内 pathname（已剥 basename）→ 导航 id（settings/xxx 天然两段）；
// 旧 id 经 NAV_ALIASES 归一（settings/middleware → middleware）；
// 不在 NAV_IDS 清单内（无效段 / 多余层级 / 空段）→ null，由调用方兜底。
// 页面级 tab 段（PAGE_TABS 登记的页面）：`<nav id>/<tab>[/<详情>]` 解析回该 nav id，
// 最长前缀优先（settings/pricing/models 先按 2 段试）。
export function navIdFromPath(pathname: string): string | null {
  const id = pathname.replace(/^\/+|\/+$/g, "");
  const resolved = NAV_ALIASES[id] ?? id;
  if (NAV_IDS.includes(resolved)) return resolved;
  const segs = id.split("/");
  for (const k of [2, 1]) {
    if (segs.length <= k) continue;
    const nav = segs.slice(0, k).join("/");
    const def = PAGE_TABS[nav];
    if (def && NAV_IDS.includes(nav) && isValidTabRest(def, segs.slice(k))) return nav;
  }
  return null;
}

// 非空无效段 = 404 页；空段不算（webview 协议根回落 localStorage 页、/ui 托管 replace 回 home）。
export function isNotFoundPath(pathname: string): boolean {
  return pathname.replace(/^\/+|\/+$/g, "") !== "" && navIdFromPath(pathname) === null;
}
