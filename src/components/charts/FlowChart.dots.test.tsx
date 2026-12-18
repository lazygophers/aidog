// 流向图光点：避让标签包围盒、标签底色块（无描边）、reduced-motion 不渲染光点。
import { describe, it, expect, afterEach, vi } from "vitest";
import { waitFor } from "@testing-library/react";
import { render } from "../../test/render";
import { FlowChart, dotRoute, type Box } from "./FlowChart";

const col = (key: string) => ({ key, title: key });
const rows = [
  { a: "x", b: "p", tokens: 60, requests: 1, cost: 0 },
  { a: "y", b: "q", tokens: 30, requests: 5, cost: 0 },
  { a: "y", b: "p", tokens: 10, requests: 4, cost: 0 },
];
const inBox = (p: [number, number], b: Box, pad = 0) => p[0] >= b.x - pad && p[0] <= b.x + b.w + pad && p[1] >= b.y - pad && p[1] <= b.y + b.h + pad;
const nums = (d: string) => (d.match(/-?\d+(\.\d+)?/g) ?? []).map(Number);

afterEach(() => { vi.unstubAllGlobals(); });

describe("dotRoute", () => {
  it("路径点全部落在标签包围盒之外，且仍有足够长度", () => {
    const boxes: Box[] = [{ x: 16, y: 85, w: 110, h: 30 }, { x: 200, y: 180, w: 80, h: 30 }];
    const r = dotRoute(10, 100, 300, 200, boxes)!;
    expect(r).not.toBeNull();
    expect(r.pts.length).toBeGreaterThan(5);
    for (const p of r.pts) for (const b of boxes) expect(inBox(p, b)).toBe(false);
    expect(r.d.startsWith("M")).toBe(true);
  });
  it("无处可走（整段被标签盖住）返回 null", () => {
    expect(dotRoute(10, 100, 300, 100, [{ x: 0, y: 50, w: 400, h: 100 }])).toBeNull();
  });
});

describe("FlowChart 光点与标签", () => {
  it("渲染出的光点路径点都不在任何标签底块内", async () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    await waitFor(() => expect(document.querySelector('[data-testid="flow-dot"]')).toBeTruthy());
    const bgs = [...document.querySelectorAll('[data-testid="flow-label-bg"]')].map(e => ({
      x: Number(e.getAttribute("x")), y: Number(e.getAttribute("y")), w: Number(e.getAttribute("width")), h: Number(e.getAttribute("height")),
    }));
    expect(bgs.length).toBeGreaterThan(0);
    for (const dot of document.querySelectorAll('[data-testid="flow-dot"]')) {
      const n = nums(dot.querySelector("animateMotion")!.getAttribute("path")!);
      expect(n.length).toBeGreaterThan(4);
      for (let i = 0; i + 1 < n.length; i += 2) for (const b of bgs) expect(inBox([n[i], n[i + 1]], b)).toBe(false);
    }
  });
  it("标签无描边光晕，改用底色块", () => {
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    const names = document.querySelectorAll('[data-testid="flow-label-name"], [data-testid="flow-label-value"]');
    expect(names.length).toBeGreaterThan(0);
    for (const t of names) expect(t.getAttribute("stroke")).toBeNull();
    expect(document.querySelectorAll('[data-testid="flow-label-bg"]').length).toBeGreaterThan(0);
  });
  it("prefers-reduced-motion: reduce 时不渲染光点", () => {
    vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("reduce"), media: q, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {} }));
    render(<FlowChart columns={[col("a"), col("b")]} rows={rows} metric="tokens" />);
    expect(document.querySelectorAll('[data-testid="flow-dot"]')).toHaveLength(0);
  });
});
