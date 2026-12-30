// transport.ts — 前端传输层分流。
//
// 1. **桌面版**：命令与事件走桌面外壳通道（`desktop.ts`）。
// 2. **浏览器版**（`aidog-kernel --ui` 托管同一份 dist）：命令走 `POST /api/rpc/<命令名>`
//    （args 作 JSON body），事件走 SSE `/api/events`（代理端口上的管理接口，ADR 0010）。
//
// 每次调用都用 `isDesktop()` 重新探测。两条路的签名与错误值一致：
// `invoke` 失败时 reject 的是后端错误值本身（桌面是错误 body，HTTP 是非 2xx 响应的 JSON body）。
// 参数键名两条路也一致（lowerCamelCase）。

import { desktopInvoke, desktopListen, isDesktop, type EventCallback, type UnlistenFn } from "./desktop";

export { isDesktop };
export type { EventCallback, UnlistenFn };

/** 管理接口 RPC 前缀，与代理端口 `/api/rpc/{*cmd}` 路由一致。 */
const RPC_PREFIX = "/api/rpc/";

/** 管理接口 SSE 端点（代理端口 `/api/events`）。 */
const EVENTS_PATH = "/api/events";

/**
 * 未授权时管理面 reject 的值（代理端口管理接口）。
 *
 * 配了访问令牌但请求没带对 Bearer 时，`invoke` 抛的就是这个字符串。判断方式：
 * `e === RPC_UNAUTHORIZED`。
 */
export const RPC_UNAUTHORIZED = "unauthorized";

/** HTTP 形态的命令调用：`POST /api/rpc/<cmd>`，body = args。 */
async function httpInvoke<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  const res = await fetch(`${RPC_PREFIX}${cmd}`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(args ?? {}),
  });
  // 无返回值的命令body 是 "null"；空 body 也按 null 处理。
  const text = await res.text();
  let data: unknown = null;
  if (text.length > 0) {
    try {
      data = JSON.parse(text);
    } catch {
      // 这是网络边界，回什么都可能：命中静态资源 fallback 拿到 index.html、被反向代理
      // 拦下拿到它自己的错误页，都不是 JSON。此时把原文当错误值抛出去，别让 SyntaxError
      // 顶替掉真正的失败原因（真错误被掩盖过一次，见 UNAUTHORIZED_BODY 的注释）。
      throw text;
    }
  }
  if (!res.ok) {
    // 与桌面通道的 reject 对齐：抛出的就是错误值本身（`Result<_, String>` 即字符串，
    // 结构化错误即对象 —— `isProxyStartError` 这类类型守卫两条路都成立）。
    throw data;
  }
  return data as T;
}

/**
 * 调命令。桌面版走桌面外壳，浏览器版走 `POST /api/rpc/<cmd>`。
 */
export function invoke<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  if (isDesktop()) return desktopInvoke<T>(cmd, args);
  return httpInvoke<T>(cmd, args);
}

// ─── SSE 事件（浏览器形态） ──────────────────────────────────
// 整个 JS 上下文共用一条 `/api/events` 连接，按事件名 `addEventListener` 扇出。
// 语义与桌面事件一致：内核把 `emit(name, payload)` 原样广播成 SSE 具名事件
// ，data 就是 payload 的 JSON 原文。

let eventSource: EventSource | null = null;

function ensureEventSource(): EventSource {
  if (!eventSource) {
    eventSource = new EventSource(EVENTS_PATH);
    // EventSource 自带重连（内核重启 / 网络抖动后自动恢复），这里只记一条日志，
    // 不销毁实例 —— 销毁反而会掐掉浏览器的自动重连。
    eventSource.onerror = () => {
      console.warn("[transport] /api/events stream interrupted, browser will retry");
    };
  }
  return eventSource;
}

/** 测试用：丢弃当前 SSE 连接。生产代码不要调。 */
export function __resetEventSourceForTests(): void {
  eventSource?.close();
  eventSource = null;
}

function httpListen<T>(event: string, handler: EventCallback<T>): Promise<UnlistenFn> {
  const source = ensureEventSource();
  const wrapped = (e: MessageEvent<string>) => {
    let payload: T;
    try {
      payload = JSON.parse(e.data) as T;
    } catch {
      // keep-alive 注释帧不会走到这里（EventSource 自己吃掉），能到这里的是坏帧，跳过。
      console.warn("[transport] dropped malformed SSE frame", event);
      return;
    }
    handler({ event, id: 0, payload });
  };
  source.addEventListener(event, wrapped as EventListener);
  return Promise.resolve(() => source.removeEventListener(event, wrapped as EventListener));
}

/**
 * 订阅后端事件。桌面版走桌面外壳事件，浏览器版走 SSE `/api/events`。
 */
export function listen<T>(event: string, handler: EventCallback<T>): Promise<UnlistenFn> {
  if (isDesktop()) return Promise.resolve(desktopListen<T>(event, handler));
  return httpListen<T>(event, handler);
}

// ─── 统一 WS 事件通道（2026-11-21 日志统计-会话列表 票） ─────────────────
// 端点 = 代理端口管理面 `GET /api/ws`（闸门与 /api/rpc、/api/events 同层）。
// 协议：连上后发 {"subscribe":"<topic>"}，服务端按 topic 推 {"topic","data"}。
// topic = 后端事件名：桌面版 emit 同进外壳事件通道（topic 即事件名，listen 直收）；
// 浏览器版走本 WS 客户端（断线 3s 退避重连）。订阅方按 status 决定降级（"down" 不画流图）。

/** 管理接口 WS 端点（代理端口 `/api/ws`）。 */
const WS_PATH = "/api/ws";

/** WS 连接状态：connecting = 握手中；open = 可用；down = 断开（重连中）。 */
export type WsStatus = "connecting" | "open" | "down";

/** WS 断线重连间隔（ms）。 */
const WS_RECONNECT_MS = 3000;

/**
 * 订阅统一 WS 通道的一个 topic。桌面版 topic 即事件名（后端 emit 同时进
 * 外壳事件通道），浏览器版连 `/api/ws` 断线自动重连。返回退订函数（同步）。
 */
export function subscribeTopic<T>(
  topic: string,
  onData: (payload: T) => void,
  onStatus?: (s: WsStatus) => void,
): () => void {
  if (isDesktop()) {
    const unlisten = desktopListen<T>(topic, (e) => onData(e.payload));
    onStatus?.("open");
    return unlisten;
  }
  let ws: WebSocket | null = null;
  let closed = false;
  let timer: ReturnType<typeof setTimeout> | null = null;
  const scheduleReconnect = () => {
    if (closed) return;
    timer = setTimeout(connect, WS_RECONNECT_MS);
  };
  const connect = () => {
    if (closed) return;
    onStatus?.("connecting");
    const proto = location.protocol === "https:" ? "wss" : "ws";
    let sock: WebSocket;
    try {
      sock = new WebSocket(`${proto}://${location.host}${WS_PATH}`);
    } catch {
      onStatus?.("down");
      scheduleReconnect();
      return;
    }
    ws = sock;
    sock.onopen = () => {
      onStatus?.("open");
      sock.send(JSON.stringify({ subscribe: topic }));
    };
    sock.onmessage = (ev) => {
      try {
        const frame = JSON.parse(ev.data as string) as { topic: string; data: T };
        if (frame.topic === topic) onData(frame.data);
      } catch {
        // 坏帧跳过（对齐 SSE 分支口径）
      }
    };
    sock.onclose = () => {
      if (closed) return;
      onStatus?.("down");
      scheduleReconnect();
    };
    sock.onerror = () => sock.close();
  };
  connect();
  return () => {
    closed = true;
    if (timer !== null) clearTimeout(timer);
    if (ws) {
      // 摘掉 handler：close() 不拦已排队消息，退订后一律不再分发
      ws.onopen = null;
      ws.onmessage = null;
      ws.onclose = null;
      ws.onerror = null;
      ws.close();
    }
  };
}
