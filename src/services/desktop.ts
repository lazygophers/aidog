// desktop.ts — 桌面外壳通道，页面里唯一直接访问 `window.mygo` 的模块。
// 命令：`window.mygo.call("Desktop.Invoke", cmd, argsJSON)` → `{ok, body}`，body 是 JSON 文本。
// 事件：外壳经 `"aidog"` 通道推 `{event, payload}`，payload 是 JSON 文本。

interface MyGo {
  call(method: string, ...args: string[]): Promise<{ ok: boolean; body: string }>;
  on(channel: "aidog", handler: (message: { event: string; payload: string }) => void): unknown;
}

declare global {
  interface Window {
    mygo?: MyGo;
  }
}

export type UnlistenFn = () => void;
export interface DesktopEvent<T> {
  event: string;
  id: number;
  payload: T;
}
export type EventCallback<T> = (event: DesktopEvent<T>) => void;

/** 每次调用重新探测：测试在模块加载之后才装假外壳。 */
export function isDesktop(): boolean {
  return typeof window !== "undefined" && !!window.mygo;
}

/** 调外壳命令；失败时 reject 的值就是错误 body 本身。 */
export async function desktopInvoke<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  const r = await window.mygo!.call("Desktop.Invoke", cmd, JSON.stringify(args ?? {}));
  const value: unknown = r.body ? JSON.parse(r.body) : null;
  if (!r.ok) throw value;
  return value as T;
}

/** 发事件给后端事件总线。 */
export function desktopEmit(event: string, payload: unknown = null): Promise<void> {
  return desktopInvoke("desktop_emit", { event, payload });
}

const listeners = new Set<{ event: string; callback: EventCallback<unknown> }>();
let subscribed: MyGo | undefined;

/** 订阅外壳事件。整个页面只向外壳订阅一次，按事件名分发。 */
export function desktopListen<T>(event: string, callback: EventCallback<T>): UnlistenFn {
  const mygo = window.mygo!;
  if (subscribed !== mygo) {
    subscribed = mygo;
    listeners.clear();
    mygo.on("aidog", (message) => {
      const payload: unknown = JSON.parse(message.payload);
      for (const l of listeners) if (l.event === message.event) l.callback({ event: message.event, id: 0, payload });
    });
  }
  const entry = { event, callback: callback as EventCallback<unknown> };
  listeners.add(entry);
  return () => {
    listeners.delete(entry);
  };
}

/** 本地文件的页面可访问地址。Windows 下自定义协议挂在 `http://<scheme>.localhost/`。 */
export function assetUrl(path: string): string {
  const base = location.hostname.endsWith(".localhost") ? "http://aidog-asset.localhost/" : "aidog-asset://localhost/";
  return base + encodeURIComponent(path);
}
