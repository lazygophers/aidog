// QuotaRings：已用 0% 不画环上的圆点，图例标「未使用」而不是孤零零的 0%。
import { describe, it, expect } from "vitest";
import { render } from "../../test/render";
import { QuotaRings } from "./QuotaRings";

const q = (id: string) => [...document.querySelectorAll(`[data-testid="${id}"]`)];

describe("QuotaRings", () => {
  it("已用 0%：不画进度环，图例状态为 unused", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 0 }]} />);
    expect(q("home-quota-ring")).toHaveLength(0);
    expect(q("home-quota-pct")[0]).toHaveAttribute("data-state", "unused");
  });

  it("已用不足 1%：不画环（圆头线帽只会剩一个点），图例显示 <1%", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 0.42 }]} />);
    expect(q("home-quota-ring")).toHaveLength(0);
    expect(q("home-quota-pct")[0].textContent).toBe("<1%");
  });

  it("已用 40%：画环，图例显示百分比", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 40 }]} />);
    expect(q("home-quota-ring")).toHaveLength(1);
    expect(q("home-quota-pct")[0]).toHaveAttribute("data-state", "used");
    expect(q("home-quota-pct")[0].textContent).toBe("40%");
  });
});
