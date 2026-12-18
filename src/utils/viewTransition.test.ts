import { describe, it, expect, vi, afterEach } from "vitest";
import { withViewTransition } from "./viewTransition";

const setMatch = (reduce: boolean) => { window.matchMedia = ((q: string) => ({ matches: reduce && q.includes("reduce") })) as never; };
afterEach(() => { delete (document as { startViewTransition?: unknown }).startViewTransition; });

describe("withViewTransition", () => {
  it("不支持 View Transitions：直接执行更新", () => {
    setMatch(false);
    const update = vi.fn();
    withViewTransition(update);
    expect(update).toHaveBeenCalledTimes(1);
  });
  it("支持且未减弱动效：走 startViewTransition，来源元素临时挂 view-transition-name 并在回调后清掉", () => {
    setMatch(false);
    const update = vi.fn();
    const el = document.createElement("div");
    let nameDuring = "";
    (document as never as { startViewTransition: (cb: () => void) => void }).startViewTransition = vi.fn((cb: () => void) => { nameDuring = el.style.getPropertyValue("view-transition-name"); cb(); });
    withViewTransition(update, el);
    expect(nameDuring).toBe("platform-morph");
    expect(update).toHaveBeenCalledTimes(1);
    expect(el.style.getPropertyValue("view-transition-name")).toBe("");
  });
  it("prefers-reduced-motion：不调 startViewTransition，直接更新", () => {
    setMatch(true);
    const start = vi.fn();
    (document as never as { startViewTransition: unknown }).startViewTransition = start;
    const update = vi.fn();
    withViewTransition(update);
    expect(start).not.toHaveBeenCalled();
    expect(update).toHaveBeenCalledTimes(1);
  });
});
