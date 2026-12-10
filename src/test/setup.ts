import "@testing-library/jest-dom/vitest";
import { afterEach } from "vitest";
import { cleanup } from "@testing-library/react";
import { clearMocks } from "@tauri-apps/api/mocks";

// jsdom 不带 EventSource，而事件驱动刷新让页面组件挂载路径必然触到
// transport 的 HTTP 形态 `listen`（/api/events）。桩只让构造不抛错，
// 不发起网络连接；事件断言仍走 Tauri 侧 mockIPC / 直调回调。
if (typeof globalThis.EventSource === "undefined") {
  class EventSourceStub {
    url: string;
    readyState = 0;
    onopen: ((ev: unknown) => void) | null = null;
    onmessage: ((ev: unknown) => void) | null = null;
    onerror: ((ev: unknown) => void) | null = null;
    constructor(url: string) {
      this.url = url;
    }
    addEventListener(_type: string, _cb: EventListener): void {}
    removeEventListener(_type: string, _cb: EventListener): void {}
    dispatchEvent(_ev: Event): boolean {
      return false;
    }
    close(): void {}
  }
  (globalThis as { EventSource?: unknown }).EventSource = EventSourceStub;
}

// 纯函数测试文件用 `// @vitest-environment node`（无 window/DOM），此时
// cleanup/clearMocks 不适用且会抛 `window is not defined`，按 window 存在性守卫。
afterEach(() => {
  if (typeof window === "undefined") return;
  cleanup(); // 卸载 RTL 渲染的组件
  clearMocks(); // 清 Tauri IPC mock，防跨用例串味
});
