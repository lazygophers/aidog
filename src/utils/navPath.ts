import { NAV_IDS } from "../navItems";

// 路由 basename：浏览器托管在代理端口 /ui/ 下（ADR 0010），桌面 webview 从协议根加载——
// 按文档 URL 现场判，同一份 dist 两处都不用改。
export function routerBasename(): string {
  return window.location.pathname.startsWith("/ui") ? "/ui" : "/";
}

// 路由内 pathname（已剥 basename）→ 导航 id（settings/xxx 天然两段）；
// 不在 NAV_IDS 清单内（无效段 / 多余层级 / 空段）→ null，由调用方兜底。
export function navIdFromPath(pathname: string): string | null {
  const id = pathname.replace(/^\/+|\/+$/g, "");
  return NAV_IDS.includes(id) ? id : null;
}
