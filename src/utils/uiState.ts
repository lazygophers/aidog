// 6 项界面状态存主库 settings（scope "ui"，键名沿用旧 localStorage 键）：渲染前读进内存，读取点保持同步。
// Go 版首启由 internal/uistate 从旧 webview 存储搬入同样的键。
import { settingsApi } from "../services/api/settings";

const SCOPE = "ui";
// 与 internal/uistate Keys 保持一致。
const KEYS = [
  "aidog.sidebar.collapsed",
  "aidog.lastNav",
  "aidog.platforms.view",
  "aidog.plugins.marketIntroDismissed",
  "aidog.home.startHidden",
  "aidog-popover-config-cache",
];

const cache = new Map<string, string>();

/** 渲染前调用；读不到或超时就用界面默认值，默认值不写回库。 */
export async function loadUiState(keys: readonly string[] = KEYS, timeoutMs = 2000): Promise<void> {
  const reads = Promise.all(keys.map(async (key) => {
    try {
      const value: unknown = await settingsApi.get(SCOPE, key);
      if (typeof value === "string" && !cache.has(key)) cache.set(key, value);
    } catch (e) {
      console.warn("ui state not read", key, e);
    }
  }));
  await Promise.race([reads, new Promise((resolve) => setTimeout(resolve, timeoutMs))]);
}

export const uiGet = (key: string): string | null => cache.get(key) ?? null;

// 写失败只影响下次启动：本次会话读内存值。
const persist = (write: () => Promise<unknown>) => {
  void (async () => write())().catch((e) => console.warn("ui state not saved", e));
};

export function uiSet(key: string, value: string): void {
  cache.set(key, value);
  persist(() => settingsApi.set(SCOPE, key, value as unknown as Record<string, unknown>));
}

export function uiRemove(key: string): void {
  cache.delete(key);
  persist(() => settingsApi.delete(SCOPE, key));
}

/** 仅测试用：清内存值。 */
export const resetUiState = (): void => cache.clear();
