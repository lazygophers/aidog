// transport.test.ts — 传输层分流（票 09）。
//
// 覆盖三件事：
// 1. 探测 `window.mygo` 选中正确实现（有 → 桌面外壳，无 → HTTP）；
// 2. 两条路的参数形状一致（同一次调用，桌面侧收到的 args 与 HTTP body 逐字相同）；
// 3. 错误值形状一致（桌面 reject 值 == HTTP 非 2xx body）。

import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { mockDesktop, emitDesktop, clearDesktop } from "../test/desktopMock";
import {
  invoke,
  listen,
  isDesktop,
  RPC_UNAUTHORIZED,
  __resetEventSourceForTests,
  subscribeTopic,
} from "./transport";

/** 最小 EventSource 桩：只实现 transport 用到的那几个成员。 */
class FakeEventSource {
  static last: FakeEventSource | null = null;
  url: string;
  onerror: (() => void) | null = null;
  closed = false;
  listeners = new Map<string, Set<EventListener>>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.last = this;
  }
  addEventListener(name: string, fn: EventListener) {
    if (!this.listeners.has(name)) this.listeners.set(name, new Set());
    this.listeners.get(name)!.add(fn);
  }
  removeEventListener(name: string, fn: EventListener) {
    this.listeners.get(name)?.delete(fn);
  }
  close() {
    this.closed = true;
  }
  /** 模拟内核推一条具名 SSE 事件。 */
  push(name: string, data: string) {
    this.listeners.get(name)?.forEach((fn) => fn({ data } as MessageEvent));
  }
}

const ARGS = { platformId: 7, filter: { model: "gpt-5" }, limit: 50 };

describe("transport 分流", () => {
  beforeEach(() => {
    clearDesktop();
    __resetEventSourceForTests();
    FakeEventSource.last = null;
    (globalThis as unknown as { EventSource: unknown }).EventSource = FakeEventSource;
  });

  afterEach(() => {
    clearDesktop();
    vi.unstubAllGlobals();
    __resetEventSourceForTests();
  });

  it("桌面外壳存在时走外壳，不发 HTTP 请求", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    const seen: Array<{ cmd: string; args: unknown }> = [];
    mockDesktop((cmd, args) => {
      seen.push({ cmd, args });
      return "ok";
    });

    expect(isDesktop()).toBe(true);
    await expect(invoke<string>("proxy_log_list", ARGS)).resolves.toBe("ok");
    expect(seen).toEqual([{ cmd: "proxy_log_list", args: ARGS }]);
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("桌面外壳不存在时 POST /api/rpc/<命令>，body 就是 args", async () => {
    const fetchSpy = vi.fn().mockResolvedValue(
      new Response(JSON.stringify([{ id: "a" }]), { status: 200 }),
    );
    vi.stubGlobal("fetch", fetchSpy);

    expect(isDesktop()).toBe(false);
    await expect(invoke("proxy_log_list", ARGS)).resolves.toEqual([{ id: "a" }]);

    const [url, init] = fetchSpy.mock.calls[0];
    expect(url).toBe("/api/rpc/proxy_log_list");
    expect(init.method).toBe("POST");
    expect(init.headers).toEqual({ "Content-Type": "application/json" });
    // 参数形状与桌面 路一致（同一个对象原样 JSON 化，键名不做任何转换）。
    expect(JSON.parse(init.body)).toEqual(ARGS);
  });

  it("无 args 时 HTTP body 是空对象（对齐桌面的 args 缺省）", async () => {
    const fetchSpy = vi.fn().mockResolvedValue(new Response("null", { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);

    await expect(invoke("proxy_stop")).resolves.toBeNull();
    expect(JSON.parse(fetchSpy.mock.calls[0][1].body)).toEqual({});
  });

  it("HTTP 非 2xx 抛出 body 本身，与桌面 reject 值同形", async () => {
    // 桌面路：后端返回的 ProxyStartError 原样 reject。
    mockDesktop(() => {
      throw { kind: "addr_in_use", port: 8080 };
    });
    const desktopErr = await invoke("proxy_start", { port: 8080 }).catch((e) => e);
    clearDesktop();

    // HTTP 路：同一个值落在非 2xx 响应 body 里。
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response(JSON.stringify({ kind: "addr_in_use", port: 8080 }), { status: 500 }),
      ),
    );
    const httpErr = await invoke("proxy_start", { port: 8080 }).catch((e) => e);

    expect(httpErr).toEqual(desktopErr);
    expect(httpErr).toEqual({ kind: "addr_in_use", port: 8080 });
  });

  it("401 被认出来是未授权，而不是 JSON 解析报错", async () => {
    // 内核未授权响应回的就是这段 JSON 字符串字面量。
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(
        new Response('"unauthorized"', {
          status: 401,
          headers: { "Content-Type": "application/json" },
        }),
      ),
    );
    const err = await invoke("about_info").catch((e) => e);
    expect(err).toBe(RPC_UNAUTHORIZED);
    expect(err).not.toBeInstanceOf(SyntaxError);
  });

  it("非 JSON 的错误响应抛原文，不被 SyntaxError 顶替", async () => {
    // 反向代理自己的错误页 / 静态资源 fallback 都不是 JSON。
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue(new Response("<html>502 Bad Gateway</html>", { status: 502 })),
    );
    const err = await invoke("about_info").catch((e) => e);
    expect(err).toBe("<html>502 Bad Gateway</html>");
  });

  it("桌面外壳存在时 listen 走事件总线，不开 SSE", async () => {
    mockDesktop(() => 1);
    const seen: unknown[] = [];
    const un = await listen<number>("proxy-log-updated", (e) => seen.push(e.payload));
    expect(FakeEventSource.last).toBeNull();
    emitDesktop("other", 1);
    emitDesktop("proxy-log-updated", 3);
    un();
    emitDesktop("proxy-log-updated", 4);
    expect(seen).toEqual([3]);
  });

  it("桌面外壳不存在时 listen 订阅 /api/events 的具名 SSE 事件，payload 与 emit 同形", async () => {
    const seen: unknown[] = [];
    const un = await listen<number>("proxy-log-updated", (e) => seen.push(e.payload));

    const es = FakeEventSource.last!;
    expect(es.url).toBe("/api/events");
    es.push("proxy-log-updated", "3");
    es.push("other-event", "9");
    expect(seen).toEqual([3]);

    // unlisten 后不再收；同一 JS 上下文只开一条连接。
    un();
    es.push("proxy-log-updated", "4");
    expect(seen).toEqual([3]);

    await listen("aidog-deep-link", () => {});
    expect(FakeEventSource.last).toBe(es);
  });

  it("坏 SSE 帧被跳过，不影响后续事件", async () => {
    const seen: unknown[] = [];
    await listen<number>("proxy-log-updated", (e) => seen.push(e.payload));
    const es = FakeEventSource.last!;
    es.push("proxy-log-updated", "not json");
    es.push("proxy-log-updated", "5");
    expect(seen).toEqual([5]);
  });
});

/** 最小 WebSocket 桩：只实现 transport.subscribeTopic 用到的成员。 */
class FakeWebSocket {
  static last: FakeWebSocket | null = null;
  static instances: FakeWebSocket[] = [];
  url: string;
  sent: string[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((ev: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;
  constructor(url: string) {
    this.url = url;
    FakeWebSocket.last = this;
    FakeWebSocket.instances.push(this);
  }
  send(data: string) {
    this.sent.push(data);
  }
  close() {
    this.closed = true;
  }
}

describe("subscribeTopic（统一 WS 通道）", () => {
  beforeEach(() => {
    clearDesktop();
    FakeWebSocket.last = null;
    FakeWebSocket.instances = [];
    vi.stubGlobal("WebSocket", FakeWebSocket);
  });

  afterEach(() => {
    clearDesktop();
    vi.unstubAllGlobals();
  });

  it("浏览器形态连 /api/ws，open 后发 subscribe 帧", () => {
    const un = subscribeTopic<number>("sessions", () => {});
    expect(FakeWebSocket.last).not.toBeNull();
    expect(FakeWebSocket.last!.url).toContain("/api/ws");
    FakeWebSocket.last!.onopen!();
    expect(FakeWebSocket.last!.sent).toEqual([JSON.stringify({ subscribe: "sessions" })]);
    un();
  });

  it("只分发已订阅 topic 的 data，坏帧跳过", () => {
    const seen: number[] = [];
    const un = subscribeTopic<number>("sessions", (d) => seen.push(d));
    const ws = FakeWebSocket.last!;
    ws.onopen!();
    ws.onmessage!({ data: JSON.stringify({ topic: "sessions", data: 7 }) });
    ws.onmessage!({ data: JSON.stringify({ topic: "other", data: 9 }) });
    ws.onmessage!({ data: "not json" });
    expect(seen).toEqual([7]);
    un();
    // 退订后 handler 被摘掉（onmessage 置空）且连接关闭
    expect(ws.onmessage).toBeNull();
    expect(ws.closed).toBe(true);
  });

  it("断线后 3s 重连并重发 subscribe", () => {
    vi.useFakeTimers();
    try {
      const un = subscribeTopic<number>("sessions", () => {});
      const first = FakeWebSocket.last!;
      first.onopen!();
      first.onclose!();
      expect(FakeWebSocket.instances.length).toBe(1);
      vi.advanceTimersByTime(3000);
      expect(FakeWebSocket.instances.length).toBe(2);
      const second = FakeWebSocket.last!;
      expect(second).not.toBe(first);
      second.onopen!();
      expect(second.sent).toEqual([JSON.stringify({ subscribe: "sessions" })]);
      un();
      // 退订后 handler 被摘掉，onclose 不再触发重连
      expect(second.onclose).toBeNull();
      const n = FakeWebSocket.instances.length;
      vi.advanceTimersByTime(6000);
      expect(FakeWebSocket.instances.length).toBe(n);
    } finally {
      vi.useRealTimers();
    }
  });

  it("status 回调按连接生命周期上报 open / down", () => {
    const states: string[] = [];
    const un = subscribeTopic<number>("sessions", () => {}, (s) => states.push(s));
    expect(states).toEqual(["connecting"]);
    FakeWebSocket.last!.onopen!();
    expect(states).toEqual(["connecting", "open"]);
    FakeWebSocket.last!.onclose!();
    expect(states).toEqual(["connecting", "open", "down"]);
    un();
  });

  it("桌面外壳存在时 topic 走事件总线，不开 WebSocket", () => {
    mockDesktop(() => 1);
    const un = subscribeTopic<number>("sessions", () => {});
    expect(FakeWebSocket.last).toBeNull();
    un();
  });
});
