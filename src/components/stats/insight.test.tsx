import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent } from "../../test/render";
import { compactParts, MiniBars, HeadBtn, SectionHead } from "./insight";
import { TrendChart } from "./TrendChart";

describe("compactParts", () => {
  it("十亿起用 B，保留三位小数", () => {
    expect(compactParts(1_000_000_000)).toEqual({ value: "1.000", unit: "B" });
    expect(compactParts(10_919_190_000)).toEqual({ value: "10.919", unit: "B" });
  });

  it("<1 万千分位整数；K 1 位；M 2 位", () => {
    expect(compactParts(1846)).toEqual({ value: "1,846" });
    expect(compactParts(612400)).toEqual({ value: "612.4", unit: "K" });
    expect(compactParts(4310000)).toEqual({ value: "4.31", unit: "M" });
  });
});

describe("MiniBars", () => {
  it("末柱浅色，Y 轴最大值取 nice 数", () => {
    const { container } = render(<MiniBars data={[{ label: "a", value: 380 }, { label: "b", value: 100 }]} color="red" fmt={(n) => String(n)} testId="mb" />);
    const bars = container.querySelectorAll(".bars i");
    expect(bars).toHaveLength(2);
    expect((bars[1] as HTMLElement).style.opacity).toBe("0.55");
    expect(container.querySelector(".y")!.textContent).toContain("400");
  });
});

describe("HeadBtn", () => {
  it("带图标插槽并触发点击；无 icon 时不渲染 svg", () => {
    const fn = vi.fn();
    const { container } = render(<><HeadBtn icon="refresh" onClick={fn}>go</HeadBtn><HeadBtn>plain</HeadBtn></>);
    expect(container.querySelectorAll("button svg")).toHaveLength(1);
    fireEvent.click(screen.getByText("go"));
    expect(fn).toHaveBeenCalled();
  });
});

describe("TrendChart", () => {
  const H = 3600_000;
  const d0 = new Date(2026, 0, 1).getTime();
  const rows = [{ x: d0, s0: 5, s1: 3 }, { x: d0 + H, s0: 2, s1: 1 }];
  const mk = (over: Record<string, unknown> = {}) => render(
    <TrendChart
      testId="tc" rows={rows} series={[{ key: "s0", label: "A" }, { key: "s1", label: "B" }]}
      domain={[d0, d0 + 24 * H]} bucketMs={H} otherLabel={(n) => `o${n}`} tickLabel={(x) => String(new Date(x).getHours())} valueFormat={String}
      {...over}
    />,
  );
  it("堆叠柱 + 图例；有 prev 画虚线，有 nowMs 画竖线", () => {
    const { container } = mk({ prev: [{ x: d0, v: 4 }, { x: d0 + H, v: 6 }], nowMs: d0 + H, nowLabel: "now" });
    expect(container.querySelectorAll(".tc-col")).toHaveLength(2);
    expect(container.querySelectorAll(".ins-leg span")).toHaveLength(2);
    expect(container.querySelector('[data-testid="trend-prev"]')).not.toBeNull();
    expect(container.querySelector('[data-testid="trend-now"]')).not.toBeNull();
  });
  it("无 prev / nowMs 时不画", () => {
    const { container } = mk();
    expect(container.querySelector('[data-testid="trend-prev"]')).toBeNull();
    expect(container.querySelector('[data-testid="trend-now"]')).toBeNull();
  });
  it("序列超过 6 条并入「其他」", () => {
    const series = Array.from({ length: 8 }, (_, i) => ({ key: `s${i}`, label: `L${i}` }));
    const { container } = mk({ series, rows: [{ x: d0, s0: 1, s1: 1, s5: 2, s6: 3, s7: 4 }] });
    expect(container.querySelectorAll(".ins-leg span")).toHaveLength(6);
    expect(container.querySelector(".ins-leg")!.textContent).toContain("o3");
  });
});

describe("TrendChart 窗口外的桶", () => {
  it("起点早于横轴窗口的桶不画（不压到 Y 轴刻度区），窗口内的照画", () => {
    const { container } = render(
      <TrendChart rows={[{ x: 700, v: 5 }, { x: 1000, v: 3 }, { x: 1100, v: 4 }]} series={[{ key: "v", label: "V" }]}
        domain={[1000, 1400]} bucketMs={100} otherLabel={(n) => String(n)} tickLabel={(x) => String(x)} valueFormat={(n) => String(n)} />,
    );
    expect(container.querySelector('.tc-col[data-x="700"]')).toBeNull();
    expect(container.querySelector('.tc-col[data-x="1000"]')).not.toBeNull();
    expect(container.querySelector('.tc-col[data-x="1100"]')).not.toBeNull();
  });
});

describe("SectionHead 标题层级", () => {
  it("区块标题用 h2，紧接页面 h1 不跳级", () => {
    render(<SectionHead title="区块" />);
    expect(screen.getByRole("heading", { level: 2, name: "区块" })).toBeInTheDocument();
  });
});

describe("TrendChart 裁剪区 id", () => {
  it("同页两个实例的裁剪区 id 不重复", () => {
    const props = { rows: [{ x: 1000, v: 3 }], series: [{ key: "v", label: "V" }], domain: [1000, 1400] as [number, number], bucketMs: 100, otherLabel: (n: number) => String(n), tickLabel: (x: number) => String(x), valueFormat: (n: number) => String(n) };
    const { container } = render(<><TrendChart {...props} /><TrendChart {...props} /></>);
    const ids = [...container.querySelectorAll("clipPath")].map((c) => c.id);
    expect(ids).toHaveLength(2);
    expect(new Set(ids).size).toBe(2);
  });
});
