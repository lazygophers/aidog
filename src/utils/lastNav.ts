import { useCallback, useState } from "react";
import { uiGet, uiSet } from "./uiState";

const KEY = "aidog.lastNav";

// 导航页持久化：界面关闭即销毁 webview，重建时读回关窗前那一页（存主库，见 uiState.ts）。
// 读不到 / 不在合法清单 → 回落 fallback。草稿不持久化。
export function usePersistedNav(valid: string[], fallback: string, aliases: Record<string, string> = {}): [string, (id: string) => void] {
  const [nav, setNavState] = useState(() => {
    const v = uiGet(KEY);
    const id = v ? (aliases[v] ?? v) : null;
    return id && valid.includes(id) ? id : fallback;
  });
  const setNav = useCallback((id: string) => {
    setNavState(id);
    uiSet(KEY, id);
  }, []);
  return [nav, setNav];
}
