// Flow3DChart 链路聚合纯函数：按列元组聚合完整链路、每列 Top N 外合并为「其他」、占比相对全部。
import { describe, it, expect, vi, afterEach } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "../../../test/render";
import { aggregateFlowPaths, FLOW3D_OTHER, Flow3DChart } from "../Flow3DChart";
import type { FlowChartColumn, FlowChartRow } from "../FlowChart";

const cols = [{ key: "a", title: "A" }, { key: "b", title: "B" }];

describe("aggregateFlowPaths", () => {
  it("同列元组的行合并成一条链路，按度量值降序，占比相对全部", () => {
    const rows = [
      { a: "x", b: "m1", requests: 3, tokens: 30, cost: 0 },
      { a: "x", b: "m1", requests: 1, tokens: 10, cost: 0 },
      { a: "y", b: "m2", requests: 4, tokens: 5, cost: 0 },
    ];
    const r = aggregateFlowPaths(rows, cols, "requests");
    expect(r.total).toBe(8);
    expect(r.paths.map(p => [p.ids, p.value, p.share])).toEqual([
      [["x", "m1"], 4, 50],
      [["y", "m2"], 4, 50],
    ]);
    expect(aggregateFlowPaths(rows, cols, "tokens").paths[0]).toMatchObject({ ids: ["x", "m1"], value: 40 });
  });

  it("值为 0 的行不成链路", () => {
    const r = aggregateFlowPaths([{ a: "x", b: "m", requests: 0, tokens: 0, cost: 0 }], cols, "requests");
    expect(r.paths).toEqual([]);
    expect(r.total).toBe(0);
  });

  it("每列超过 Top N 的节点合并为「其他」，链路随之合并", () => {
    const rows = Array.from({ length: 8 }, (_, i) => ({ a: "x", b: `m${i}`, requests: 10 - i, tokens: 0, cost: 0 }));
    const r = aggregateFlowPaths(rows, cols, "requests", 6);
    expect(r.layers[1].map(n => n.id)).toEqual(["m0", "m1", "m2", "m3", "m4", "m5", FLOW3D_OTHER]);
    const other = r.paths.find(p => p.ids[1] === FLOW3D_OTHER)!;
    expect(other.value).toBe(4 + 3);
    expect(r.paths).toHaveLength(7);
    expect(r.total).toBe(52);
    expect(other.share).toBeCloseTo(7 / 52 * 100);
  });
});

// ── 渲染引擎（jsdom 无 canvas：stub 2D context + rAF，逐帧驱动；不验证像素，只验证执行路径与 DOM 分支）──
describe("Flow3DChart 渲染引擎（canvas stub）", () => {
  let rafCb: ((t: number) => void) | null = null;
  let ctx: ReturnType<typeof makeCtx>;

  function makeCtx() {
    const calls: Record<string, number> = {};
    const c: Record<string, unknown> = { canvas: null };
    c.measureText = (t: string) => ({ width: t.length * 7 + 4 });
    for (const m of ["beginPath", "moveTo", "lineTo", "closePath", "stroke", "fill", "arc", "fillText", "setTransform", "clearRect", "roundRect"]) {
      c[m] = () => { calls[m] = (calls[m] ?? 0) + 1; };
    }
    (c as { __calls?: Record<string, number> }).__calls = calls;
    return c as unknown as CanvasRenderingContext2D & { __calls: Record<string, number> };
  }

  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  function installStubs() {
    ctx = makeCtx();
    vi.stubGlobal("requestAnimationFrame", (cb: (t: number) => void) => { rafCb = cb; return 1; });
    vi.stubGlobal("cancelAnimationFrame", () => { rafCb = null; });
    vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
    vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(() => ctx);
    HTMLCanvasElement.prototype.getBoundingClientRect = () =>
      ({ x: 0, y: 0, top: 0, left: 0, right: 800, bottom: 500, width: 800, height: 500, toJSON: () => ({}) });
    Object.defineProperty(window, "devicePixelRatio", { configurable: true, value: 1 });
  }

  const cols: FlowChartColumn[] = [
    { key: "src", title: "colA" },
    { key: "dst", title: "colB", labelOf: (id) => (id === FLOW3D_OTHER ? id : `mdl-${id}`) },
  ];
  // 12 条独立链路（6 src × 2 dst 全保留，列 Top 6 不触发合并）：top 8 + rest 4（rest 图例 / others 卡）；
  // 首列 6 节点堆叠总宽超限触发等比收窄分支。
  const rows12: FlowChartRow[] = Array.from({ length: 12 }, (_, i) => ({
    src: `s${i % 6}`, dst: `d${Math.floor(i / 6)}`, requests: 12 - i, tokens: 0, cost: 0,
  }));
  // 空 id 行（「未指定」分支）+ labelOf 命中行
  const rowsMixed: FlowChartRow[] = [
    ...rows12,
    { src: "", dst: "z9", requests: 3, tokens: 0, cost: 0 },
  ];

  const T = () => performance.now();

  /** 推进若干帧：t 传真实时钟偏移。 */
  function frames(...offsets: number[]) {
    for (const o of offsets) {
      const cb = rafCb;
      act(() => { cb?.(T() + o); });
    }
  }

  it("入场动画完整跑完：画布绘制 + 图例 + 链路信息卡 + others 卡", async () => {
    installStubs();
    const { container, unmount } = render(<Flow3DChart columns={cols} rows={rows12} metric="requests" />);
    expect(container.querySelector("[data-testid='flow-3d']")).toBeTruthy();
    expect(container.querySelector("canvas")).toBeTruthy();
    frames(50, 400);
    // 等 colors 500ms 缓存过期后再推一帧 → 触发主题色重读分支
    await new Promise(r => setTimeout(r, 550));
    frames(1600);
    // 入场完成：管道 / 节点 / 标签都画过
    expect(ctx.__calls.stroke).toBeGreaterThan(0);
    expect(ctx.__calls.fillText).toBeGreaterThan(0);
    expect(ctx.__calls.arc).toBeGreaterThan(0); // 流动光点
    // 图例：top 8 + rest
    for (let i = 0; i < 8; i++) expect(screen.getByTestId(`flow-3d-legend-${i}`)).toBeTruthy();
    expect(screen.getByTestId("flow-3d-legend-rest")).toBeTruthy();

    // 悬停 top1 图例 → path 信息卡（pathCard）
    fireEvent.mouseEnter(screen.getByTestId("flow-3d-legend-0"));
    expect(screen.getByTestId("flow-3d-info").textContent).toContain("flow.3d.rank");
    frames(50); // 高亮态帧：halo + 其余管道淡出
    // 悬停 rest → others 卡
    fireEvent.mouseEnter(screen.getByTestId("flow-3d-legend-rest"));
    expect(screen.getByTestId("flow-3d-info").textContent).toContain("flow.3d.others");
    fireEvent.mouseLeave(screen.getByTestId("flow-3d-legend-rest"));
    // 离开 → 提示文案回归
    await waitFor(() => expect(screen.getByTestId("flow-3d-info").textContent).toContain("flow.3d.hint"));
    // 重置视角按钮
    fireEvent.click(screen.getByTestId("flow-3d-reset"));
    unmount();
  });

  it("空数据渲染空场景不炸 + 重置按钮存在", () => {
    installStubs();
    const { unmount } = render(<Flow3DChart columns={cols} rows={[]} metric="requests" />);
    expect(screen.getByTestId("flow-3d-reset")).toBeTruthy();
    frames(50, 1600);
    expect(screen.getByTestId("flow-3d-info").textContent).toContain("flow.3d.hint");
    unmount();
  });

  it("节点悬停（pointer 拾取）→ 节点信息卡；拖拽旋转 / 滚轮缩放事件路径", async () => {
    installStubs();
    const { container, unmount } = render(<Flow3DChart columns={cols} rows={rowsMixed} metric="requests" />);
    frames(60, 500);
    await new Promise(r => setTimeout(r, 550));
    frames(1700);
    const cv = container.querySelector("canvas")!;
    // 网格扫描 pointermove 找节点（inPoly 命中 → applyFocus(node)）→ 节点卡渲染
    const info = () => screen.getByTestId("flow-3d-info").textContent ?? "";
    let hitNode = false;
    outer:
    for (let x = 12; x < 560 && !hitNode; x += 14) {
      for (let y = 20; y < 480; y += 14) {
        fireEvent.pointerMove(cv, { clientX: x, clientY: y, pointerId: 1 });
        if (info().includes("flow.3d.via")) { hitNode = true; break outer; }
      }
    }
    expect(hitNode).toBe(true);
    expect(info()).toContain("flow.3d.via");
    frames(30); // hoverNode 命中 → 节点描边 hot 分支
    fireEvent.pointerLeave(cv, { clientX: 5, clientY: 5, pointerId: 1 });
    await waitFor(() => expect(info()).toContain("flow.3d.hint"));

    // 拖拽旋转（位移 > 2px 才生效）+ 滚轮缩放
    fireEvent.pointerDown(cv, { clientX: 300, clientY: 250, pointerId: 1, button: 0 });
    fireEvent.pointerMove(cv, { clientX: 340, clientY: 270, pointerId: 1, buttons: 1 });
    expect((cv as HTMLElement).style.cursor).toBe("grabbing");
    frames(30); // 拖拽期帧循环持续
    fireEvent.pointerUp(cv, { clientX: 340, clientY: 270, pointerId: 1 });
    expect((cv as HTMLElement).style.cursor).toBe("grab");
    const wheel = new WheelEvent("wheel", { deltaY: 240, bubbles: true, cancelable: true });
    fireEvent(cv, wheel);
    // 小位移 pointermove（≤2px）不触发旋转、按悬停拾取走
    fireEvent.pointerMove(cv, { clientX: 341, clientY: 270, pointerId: 1 });
    unmount();
  });
});
