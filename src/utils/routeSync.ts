import { useEffect, useRef } from "react";
import { useBlocker, useLocation, useNavigate } from "react-router";
import { requestNavigation } from "./navGuard";
import { isNotFoundPath, navIdFromPath } from "./navPath";

// 票 B：URL ↔ 导航态接线的全部规则（App.tsx 只消费）。
//
// 深链优先：URL 有效段 → setActiveNav（网址权威）；
// 应用内切换（侧栏 / 命令面板 / deep-link）：push 网址；webview 协议根（无段）不写网址，
//   保 localStorage 记忆页（票 A R3）；
// 无效段 = 404：网址原样保留，不重写不进历史；
// /ui 托管下无段 → replace 回 home；webview 协议根无段 → 不动；
// 浏览器后退 / 前进（POP）经 navGuard 拦截：拦下留原页、history 不回退，确认后 blocker 放行。
export function useRouteNavSync(
  activeNav: string,
  setActiveNav: (id: string) => void,
): boolean {
  const location = useLocation();
  const navigate = useNavigate();
  const urlDriven = useRef(false);
  const prevNav = useRef<string | null>(null);

  // 网址 → 态：刷新 / 深链 / 前进后退（POP 经 blocker 放行后落回这里）。
  useEffect(() => {
    const id = navIdFromPath(location.pathname);
    if (id && id !== activeNav) {
      urlDriven.current = true;
      setActiveNav(id);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [location.pathname]);

  // 态 → 网址：只处理应用内切换（非 URL 驱动的 activeNav 变化）与首载兜底。
  useEffect(() => {
    const inApp = prevNav.current !== null && prevNav.current !== activeNav && !urlDriven.current;
    urlDriven.current = false;
    prevNav.current = activeNav;
    const id = navIdFromPath(location.pathname);
    if (id === activeNav) return;
    if (inApp) {
      // webview 协议根（无段且非 /ui 托管）不写网址：保 localStorage 记忆页（票 A R3）。
      if (id === null && !window.location.pathname.startsWith("/ui")) return;
      navigate(`/${activeNav}`);
      return;
    }
    if (id !== null) return; // 网址有效：URL 权威，上面的 effect 已同步态，不写第二条历史
    if (isNotFoundPath(location.pathname)) return; // 404 深链：网址保留原样
    if (!window.location.pathname.startsWith("/ui")) return; // webview 协议根无段
    navigate("/home", { replace: true }); // /ui 托管无段 → 默认页
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeNav]);

  // 后退 / 前进拦截（仅 POP；应用内 PUSH 已由 handleNavigate 走 requestNavigation）。
  // 同页内的 history 变化（无 search/hash 使用）不拦。
  const blocker = useBlocker(({ currentLocation, nextLocation, historyAction }) =>
    historyAction === "POP" &&
    navIdFromPath(nextLocation.pathname) !== navIdFromPath(currentLocation.pathname),
  );
  useEffect(() => {
    if (blocker.state !== "blocked") return;
    // 无守卫 → 直接放行；有守卫 → 弹其确认框，确认 proceed / 取消 cancel（history 不回退）。
    // deps 用 blocker 对象而非 blocker.state：重复被拦时 state 不变（blocked→blocked），
    // 只有对象身份更新，靠它重新触发守卫。
    requestNavigation(
      () => blocker.proceed(),
      () => blocker.reset(),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [blocker]);

  return isNotFoundPath(location.pathname);
}
