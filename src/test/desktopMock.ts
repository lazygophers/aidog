// 假桌面外壳：装一个 window.mygo，命令按名分给测试的处理函数，事件由测试触发。
// setup.ts 在每个用例后 clearDesktop()。

type Handler = (cmd: string, args: Record<string, unknown>) => unknown;

let push: ((message: { event: string; payload: string }) => void) | undefined;

export function mockDesktop(handler: Handler = () => null): void {
  push = undefined;
  window.mygo = {
    async call(_method, cmd, args) {
      try {
        const value = await handler(cmd!, JSON.parse(args!) as Record<string, unknown>);
        return { ok: true, body: JSON.stringify(value ?? null) };
      } catch (e) {
        return { ok: false, body: JSON.stringify(e instanceof Error ? e.message : e) };
      }
    },
    on(_channel, h) {
      push = h;
    },
  };
}

/** 模拟外壳推一个事件给页面。 */
export function emitDesktop(event: string, payload: unknown = null): void {
  push?.({ event, payload: JSON.stringify(payload) });
}

export function clearDesktop(): void {
  push = undefined;
  delete window.mygo;
}
