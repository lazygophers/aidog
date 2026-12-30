import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, waitFor, act } from "@testing-library/react";
import { useCloseGuard } from "./closeGuard";
import { registerNavGuard } from "./navGuard";
import { mockDesktop, emitDesktop } from "../test/desktopMock";

// 假外壳：记录命令顺序（ack → closing → destroy），测试里推 close-requested 模拟「用户点关闭」。
const calls: string[] = [];
const emit = vi.fn();
const destroy = vi.fn();
const guard = vi.fn();

function Harness() {
  useCloseGuard();
  return <div data-testid="harness" />;
}

async function mount() {
  const r = render(<Harness />);
  await waitFor(() => expect(guard).toHaveBeenCalledWith(true));
  return r;
}

function requestClose() {
  act(() => emitDesktop("close-requested"));
}

beforeEach(() => {
  emit.mockClear();
  destroy.mockClear();
  guard.mockClear();
  calls.length = 0;
  mockDesktop((cmd, args) => {
    if (cmd === "desktop_close_guard") guard(args.enabled);
    if (cmd === "desktop_emit") { calls.push(`emit:${args.event}`); emit(args.event); }
    if (cmd === "desktop_window_destroy") { calls.push("destroy"); destroy(args.label); }
  });
});

describe("useCloseGuard", () => {
  it("无未保存改动：关窗请求直接销毁", async () => {
    await mount();
    requestClose();
    await waitFor(() => expect(destroy).toHaveBeenCalledWith("main"));
  });

  it("关窗请求同步 emit ack（后端兜底计时据此放过）", async () => {
    const off = registerNavGuard(() => {});
    await mount();
    requestClose();
    expect(emit).toHaveBeenCalledWith("aidog-close-ack");
    expect(destroy).not.toHaveBeenCalled();
    off();
  });

  it("放行：先通知后端界面即将关闭，再销毁", async () => {
    await mount();
    requestClose();
    await waitFor(() => expect(destroy).toHaveBeenCalledTimes(1));
    expect(calls).toEqual(["emit:aidog-close-ack", "emit:aidog-ui-closing", "destroy"]);
  });

  it("有 guard：拦下关窗，确认前不销毁；确认后销毁", async () => {
    let proceed: (() => void) | undefined;
    const off = registerNavGuard((p) => { proceed = p; });
    await mount();
    requestClose();
    expect(guard).toHaveBeenCalledWith(true);
    expect(destroy).not.toHaveBeenCalled();
    act(() => proceed!());
    await waitFor(() => expect(destroy).toHaveBeenCalledTimes(1));
    off();
  });

  it("有 guard：取消（不调 proceed）则窗口保留", async () => {
    const off = registerNavGuard(() => {});
    await mount();
    requestClose();
    expect(destroy).not.toHaveBeenCalled();
    off();
  });

  it("卸载时取消监听", async () => {
    const r = await mount();
    r.unmount();
    await waitFor(() => expect(guard).toHaveBeenLastCalledWith(false));
    requestClose();
    expect(emit).not.toHaveBeenCalled();
  });
});
