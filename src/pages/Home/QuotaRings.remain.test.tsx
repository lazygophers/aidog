// QuotaRings 剩余额度：环旁直接显示剩余百分比（= 100 - 后端 est_utilization），不足 1% 已用仍不画环。
import { describe, it, expect } from "vitest";
import { render } from "../../test/render";
import { QuotaRings } from "./QuotaRings";

const q = (id: string) => [...document.querySelectorAll(`[data-testid="${id}"]`)];

describe("QuotaRings 剩余额度", () => {
  it("已用 40%：图例行带剩余 60%", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 40 }]} />);
    expect(q("home-quota-remain")[0]).toHaveAttribute("data-value", "60");
  });

  it("已用 100%：剩余 0%，不出现负数", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 100 }]} />);
    expect(q("home-quota-remain")[0]).toHaveAttribute("data-value", "0");
  });

  it("已用 0.42%：仍不画环，剩余向下取整到 99%", () => {
    render(<QuotaRings items={[{ id: "a", name: "A", window: "5h", pct: 0.42 }]} />);
    expect(q("home-quota-ring")).toHaveLength(0);
    expect(q("home-quota-remain")[0]).toHaveAttribute("data-value", "99");
  });
});
