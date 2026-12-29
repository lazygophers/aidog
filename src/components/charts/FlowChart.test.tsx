// FlowChart 测试（请求流向票 04）：选择器只锚 data-testid / data-value，不断言文案。
import { describe, it, expect } from "vitest";
import { fireEvent, waitFor } from "@testing-library/react";
import { render } from "../../test/render";
import { FlowChart, formatPct, computeLayout, countCrossings, orderColumns, type FlowChartRow } from "./FlowChart";

let roWidth = 800;
// 覆盖率批次 14：jsdom 无 ResizeObserver，桩最小实现（observe 即回调一次宽度）→ attachBox 走挂观察器分支。
class ROShim {
  cb: ResizeObserverCallback;
  constructor(cb: ResizeObserverCallback) { this.cb = cb; }
  observe(el: Element) { this.cb([{ contentRect: { width: roWidth } } as ResizeObserverEntry], this as unknown as ResizeObserver); }
  disconnect() {}
  unobserve() {}
}
(globalThis as unknown as { ResizeObserver?: unknown }).ResizeObserver ??= ROShim;

const col = (key: string) => ({ key, title: key });
const rows: FlowChartRow[] = [
  { a: "x", b: "p", c: "m1", d: "z", tokens: 60, requests: 1, cost: 0 },
  { a: "y", b: "q", c: "m2", d: "z", tokens: 30, requests: 5, cost: 0 },
  { a: "y", b: "p", c: "m1", d: "w", tokens: 10, requests: 4, cost: 0 },
];
const pcts = (el: Element) => [...el.querySelectorAll('[data-testid="flow-pct"]')].map(e => Number(e.getAttribute("data-value")));
const q = (id: string) => document.querySelector(`[data-testid="${id}"]`)!;

describe("FlowChart", () => {
  it.each([3, 4, 5])("列数可配：%i 列渲染对应 flow-col-*", n => {
    const keys = ["a", "b", "c", "d", "e"].slice(0, n);
    const data = rows.map(r => ({ ...r, e: "k" }));
    render(<FlowChart columns={keys.map(col)} rows={data} metric="tokens" />);
    expect(document.querySelectorAll('[data-testid^="flow-col-"]')).toHaveLength(n);
    for (const k of keys) expect(q(`flow-col-${k}`)).toBeTruthy();
  });

  it("每列 Top6 + 其他；同列占比之和约 100", () => {
    const many = Array.from({ length: 9 }, (_, i) => ({ a: `n${i}`, b: "p", tokens: 10 + i, requests: 1, cost: 0 }));
    render(<FlowChart columns={[col("a"), col("b")]} rows={many} metric="tokens" />);
    const colA = q("flow-col-a");
    expect(colA.querySelectorAll('[data-testid^="flow-node-a-"]')).toHaveLength(7);
    expect(q("flow-node-a-__other__")).toBeTruthy();
    expect(pcts(colA).reduce((s, v) => s + v, 0)).toBeCloseTo(100, 5);
  });

  it("度量切换：数值与占比同步变化", () => {
    const { rerender } = render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    expect(pcts(q("flow-node-a-x"))).toEqual([60]);
    rerender(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="requests" />);
    expect(pcts(q("flow-node-a-x"))).toEqual([10]);
    expect(pcts(q("flow-node-a-y"))).toEqual([90]);
  });

  it("度量总和为 0：不画任何节点与占比", () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="cost" />);
    expect(document.querySelectorAll('[data-testid="flow-pct"]')).toHaveLength(0);
    expect(document.querySelectorAll('[data-testid^="flow-node-"]')).toHaveLength(0);
  });

  it("值为 0 的节点与连线不画；其他为 0 不出现", () => {
    const data = [
      { a: "x", b: "p", tokens: 50, requests: 0, cost: 0 },
      { a: "z", b: "p", tokens: 0, requests: 3, cost: 0 },
    ];
    render(<FlowChart columns={[col("a"), col("b")]} rows={data} metric="tokens" />);
    expect(document.querySelector('[data-testid="flow-node-a-z"]')).toBeNull();
    expect(document.querySelector('[data-testid="flow-node-a-__other__"]')).toBeNull();
    expect(document.querySelectorAll('[data-testid^="flow-link-"]')).toHaveLength(1);
  });

  it("节点高度与值成比例，连线宽度 = 流量占比 × 比例尺", () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    const h = (id: string) => Number(q(`flow-node-a-${id}`).getAttribute("data-height"));
    expect(h("x") / h("y")).toBeCloseTo(60 / 40, 5);
    const w = Number(q("flow-link-a-x-p").getAttribute("data-width"));
    expect(w).toBeCloseTo(h("x"), 5); // x 的全部流量走 x→p
  });

  it("空 id 有可读显示名", () => {
    const data = [{ a: "", b: "p", tokens: 5, requests: 1, cost: 0 }];
    render(<FlowChart columns={[col("a"), col("b")]} rows={data} metric="tokens" />);
    expect(q("flow-node-a-").textContent?.length).toBeGreaterThan(0);
  });

  it("hover 节点：链路外的连线 data-state=off，链路内 on", () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    fireEvent.mouseEnter(q("flow-node-a-x"));
    expect(q("flow-link-a-x-p").getAttribute("data-state")).toBe("on");
    expect(q("flow-link-a-y-q").getAttribute("data-state")).toBe("off");
    expect((q("flow-link-a-y-q") as unknown as HTMLElement).style.opacity).toBe("0.15");
    expect(q("flow-tooltip")).toBeTruthy();
  });

  it("labelOf 缺省回退原 id；提供则用其结果", () => {
    const cols = [{ key: "a", title: "a", labelOf: (id: string) => (id === "x" ? "显示X" : id) }, col("b")];
    render(<FlowChart columns={cols} rows={rows} metric="tokens" />);
    expect(q("flow-node-a-x").textContent).toContain("显示X");
    expect(q("flow-node-a-y").textContent).toContain("y");
  });

  it("formatPct：1 位小数，<0.1 兜底", () => {
    expect(formatPct(12.345)).toBe("12.3%");
    expect(formatPct(0.05)).toBe("<0.1%");
    expect(formatPct(0)).toBe("0.0%");
  });

  it("空心小点：不透明，周期 5.0s，沿连线 animateMotion；根节点不再带减弱模式标记", async () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    expect(q("flow-chart").getAttribute("data-motion")).toBeNull();
    await waitFor(() => expect(document.querySelector('[data-testid="flow-dot"]')).toBeTruthy());
    const dot = document.querySelector('[data-testid="flow-dot"]')!;
    expect(dot.getAttribute("opacity")).toBeNull();
    expect(dot.querySelector("animateMotion")!.getAttribute("dur")).toBe("5.0s");
    expect(Number(q("flow-node-a-x").querySelector("rect")!.getAttribute("height"))).toBeCloseTo(Number(q("flow-node-a-x").getAttribute("data-height")), 5);
  });

  it("标签完整不截断：长名称原样显示，且每个节点带「数值 · 占比」", () => {
    const long = "claude-opus-4-1-20250805-extended-thinking-preview";
    render(<FlowChart columns={[col("a"), col("b")]} rows={[{ a: long, b: "p", tokens: 80, requests: 1, cost: 0 }, { a: "s", b: "p", tokens: 20, requests: 1, cost: 0 }]} metric="tokens" />);
    const node = q(`flow-node-a-${long}`);
    expect(node.textContent).toContain(long);
    expect(node.textContent).not.toContain("…");
    expect(node.querySelector('[data-testid="flow-label-value"]')!.textContent).toContain("80.0%");
    // 小节点（一行式）同样带占比
    expect(q("flow-node-a-s").querySelector('[data-testid="flow-label-value"]')!.textContent).toContain("20.0%");
  });
});

describe("FlowChart 降交叉", () => {
  // 按流量降序的初始序 a:[a1,a2,a3] b:[b1,b2] c:[c1,c2]，但 a1→b2→c2、a2→b1→c1、a3→b1→c1：初始 2 次交叉，重排后 0
  const rev: FlowChartRow[] = [
    { a: "a1", b: "b2", c: "c2", tokens: 30, requests: 1, cost: 0 },
    { a: "a2", b: "b1", c: "c1", tokens: 20, requests: 1, cost: 0 },
    { a: "a3", b: "b1", c: "c1", tokens: 15, requests: 1, cost: 0 },
  ];
  const cols = ["a", "b", "c"].map(col);
  const edgesOf = (L: ReturnType<typeof computeLayout>) =>
    cols.slice(0, -1).map((_c, ci) => new Map(L.links.filter(l => l.ci === ci).map(l => [`${l.a}\u0000${l.b}`, l.v])));

  it("orderColumns：反向数据交叉数下降，且不会比初始更差", () => {
    const init = [["a1", "a2", "a3"], ["b1", "b2", "b3"], ["c1", "c2", "c3"]];
    const edges = [
      new Map([["a1\u0000b3", 30], ["a2\u0000b2", 20], ["a3\u0000b1", 10]]),
      new Map([["b3\u0000c3", 30], ["b2\u0000c2", 20], ["b1\u0000c1", 10]]),
    ];
    const before = countCrossings(init, edges);
    expect(before).toBeGreaterThan(0);
    expect(countCrossings(orderColumns(init, edges), edges)).toBe(0);
  });

  it("computeLayout：典型数据 0 交叉；节点排序后 ids 仍是原集合", () => {
    const L = computeLayout(cols, rev, "tokens");
    const order = L.cols.map(c => c.ids);
    expect(countCrossings(order, edgesOf(L))).toBe(0);
    expect(order.map(o => [...o].sort())).toEqual([["a1", "a2", "a3"], ["b1", "b2"], ["c1", "c2"]]);
    const init = [["a1", "a2", "a3"], ["b1", "b2"], ["c1", "c2"]];
    expect(countCrossings(init, edgesOf(L))).toBe(2);
  });

  it("「其他」恒在列底，且节点高度比例不变", () => {
    const many = Array.from({ length: 9 }, (_, i) => ({ a: `n${i}`, b: `p${8 - i}`, tokens: 10 + i, requests: 1, cost: 0 }));
    const L = computeLayout([col("a"), col("b")], many, "tokens");
    for (const c of L.cols) expect(c.ids[c.ids.length - 1]).toBe("__other__");
    const ns = L.nodes.filter(n => n.ci === 0);
    for (const n of ns) expect(n.h / n.v).toBeCloseTo(ns[0].h / ns[0].v, 5);
  });
});

// ── 覆盖率批次 14 补测：连线 hover 链路 + tooltip + 补间动画帧推进 ──
describe("FlowChart 补测", () => {
  it("hover 连线：链路高亮 on/off + tooltip（带 →）+ mousemove + mouseleave 清除", () => {
    render(<FlowChart columns={[col("a"), col("b"), col("c")]} rows={rows} metric="tokens" />);
    const link = q("flow-link-a-x-p");
    fireEvent.mouseEnter(link);
    expect(link.getAttribute("data-state")).toBe("on");
    fireEvent.mouseMove(link);
    expect(q("flow-tooltip").textContent).toContain("→");
    fireEvent.mouseLeave(link.closest("svg")!);
    expect(document.querySelector('[data-testid="flow-tooltip"]')).toBeNull();
    expect(link.getAttribute("data-state")).toBe("idle");
  });

  it("补间动画：raf 推进 DUR+delay 后节点高度收敛到目标", async () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    const node = q("flow-node-a-x");
    const want = Number(node.getAttribute("data-height"));
    await new Promise(r => setTimeout(r, 1200));
    const h = Number(node.querySelector("rect")!.getAttribute("height"));
    expect(Math.abs(h - want)).toBeLessThan(0.5);
  });

  it("空 id 节点走「未指定」回退标签", () => {
    const data: FlowChartRow[] = [{ a: "", b: "p", tokens: 12, requests: 0, cost: 0 }];
    render(<FlowChart columns={[col("a"), col("b")]} rows={data} metric="tokens" />);
    expect(q("flow-node-a-").textContent).toContain("flow.model.none");
  });

  it("container 宽度进状态后重渲染不崩（ResizeObserver 回调触发 setCw）", () => {
    const { rerender } = render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    rerender(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="requests" />);
    expect(q("flow-chart")).toBeTruthy();
  });
});

describe("FlowChart 横向滚动容器", () => {
  const natW = () => {
    roWidth = 10;
    const { unmount } = render(<FlowChart columns={["a", "b", "c", "d"].map(col)} rows={rows} metric="tokens" />);
    const w = Number(q("flow-chart").querySelector("svg")!.getAttribute("viewBox")!.split(" ")[2]);
    unmount();
    return w;
  };

  it("容器只比图窄一点（≥85%）时整图缩放放进容器，不横向滚动", () => {
    const w = natW();
    roWidth = Math.floor(w * 0.9);
    render(<FlowChart columns={["a", "b", "c", "d"].map(col)} rows={rows} metric="tokens" />);
    expect(q("flow-chart")).toHaveAttribute("data-overflow", "no");
    expect(q("flow-chart")).toHaveAttribute("data-fit", "yes");
    roWidth = 800;
  });

  it("容器窄太多时保留横向滚动", () => {
    const w = natW();
    roWidth = Math.floor(w * 0.5);
    render(<FlowChart columns={["a", "b", "c", "d"].map(col)} rows={rows} metric="tokens" />);
    expect(q("flow-chart")).toHaveAttribute("data-overflow", "yes");
    expect(q("flow-chart")).toHaveAttribute("data-fit", "no");
    roWidth = 800;
  });

  it("滚动容器固定左到右：RTL 界面下滚动起点、右缘淡出与滚到末端的判断方向不变", () => {
    render(<FlowChart columns={["a", "b", "c", "d"].map(col)} rows={rows} metric="tokens" />);
    expect(q("flow-chart")).toHaveAttribute("dir", "ltr");
  });
});

describe("computeLayout 限高", () => {
  const cols = [col("a"), col("b")];
  const skewed = [{ a: "big", b: "p", tokens: 1e6 }, ...Array.from({ length: 5 }, (_, i) => ({ a: `s${i}`, b: "p", tokens: 10 + i }))];
  const height = (L: ReturnType<typeof computeLayout>) => Math.max(...L.nodes.map(n => n.y + n.h / 2 + Math.max(n.h, 32) / 2)) - 22;
  const layout = (innerH: number) => computeLayout(cols, skewed, "tokens", innerH, () => 32, 230);

  it("放得下：连同小节点标签压在 innerH 内，并用满", () => {
    expect(height(layout(420))).toBeLessThanOrEqual(420);
    expect(height(layout(420))).toBeGreaterThan(418);
  });

  it("放不下：停在下限比例，高度等于上报的 minH", () => {
    const L = layout(240);
    expect(L.minH).toBeGreaterThan(240);
    expect(height(L)).toBeCloseTo(L.minH, 1);
  });

  it("各行都大时不缩放，下限高度就是 minInnerH", () => {
    const L = computeLayout(cols, [{ a: "x", b: "p", tokens: 6 }, { a: "y", b: "p", tokens: 4 }], "tokens", 300, () => 32, 230);
    expect(height(L)).toBeCloseTo(300, 1);
    expect(L.minH).toBeCloseTo(230, 1);
  });
});
