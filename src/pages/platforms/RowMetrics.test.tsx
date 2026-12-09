// RowMetrics 就近测试：额度主角选取（已用比例最高）、限频冷却卡、高峰跨天窗口。
import { describe, it, expect } from "vitest";
import { render, screen } from "../../test/render";
import { buildQuotaItems, QuotaCell, RateCell, computePeakInfo, cooldownSecs } from "./RowMetrics";

const t = ((k: string, f?: string) => f ?? k) as never;
const noQuota = { estimated: false, balanceRemaining: null, balanceTotal: null, currency: "USD", tiers: [], hasData: false } as never;

describe("buildQuotaItems / QuotaCell", () => {
  const windows = [
    { key: "a", dimension: "usd", reset_mode: "calendar_day", used: 6, budget: 20, remaining_ratio: 0.7, resets_at_ms: 0 },
    { key: "b", dimension: "count", reset_mode: "sliding", used: 93, budget: 100, remaining_ratio: 0.07, resets_at_ms: 0 },
  ] as never;
  it("全部窗口逐条完整显示（不再挑最紧张主角）", () => {
    const items = buildQuotaItems({ t, quota: noQuota, mb: null, windows, currencySymbolMoney: (n) => "$" + n });
    expect(items).toHaveLength(2);
    render(<QuotaCell items={items} t={t} />);
    const rows = screen.getAllByTestId("row-quota-item");
    expect(rows).toHaveLength(2);
    expect(rows.map((r) => r.getAttribute("data-tier")).sort()).toEqual(["w:a", "w:b"]);
    expect(screen.getByTestId("row-quota-tier").textContent).toContain("93%");
    expect(screen.getByTestId("row-quota-tier").textContent).toContain("30%"); // 6/20
  });
  it("无任何数据 → 空态破折号", () => {
    render(<QuotaCell items={[]} t={t} />);
    expect(screen.queryByTestId("row-quota-tier")).toBeNull();
  });
});

describe("RateCell", () => {
  it("冷却中：整块换成冷却卡", () => {
    const health = { quota_cooldown_secs: 372, auth_cooldown_secs: 0, balance_cooldown_secs: 0, quota_verdict_secs: 0, breaker_fails: 2 } as never;
    expect(cooldownSecs(health)).toBe(372);
    render(<RateCell limits={{ rpm: 20 }} occ={[]} health={health} t={t} />);
    expect(screen.getByTestId("row-rate-cooldown")).toBeTruthy();
  });
  it("无冷却：RPM / 并发占用条", () => {
    render(<RateCell limits={{ rpm: 50, concurrency: 8 }} occ={[{ model: "", in_flight: 3, rpm_used: 38, tpm_used: 0 }] as never} health={null} t={t} />);
    expect(screen.getByTestId("row-rate").textContent).toContain("38/50");
    expect(screen.getByTestId("row-rate").textContent).toContain("3/8");
  });
});

describe("computePeakInfo", () => {
  it("跨天窗口拆成两段；非高峰给出下次开始小时", () => {
    const w = [{ start_hour: 22, end_hour: 2, multiplier: 3, timezone: "UTC" }] as never;
    const noon = Date.UTC(2026, 0, 7, 12, 0, 0);
    const info = computePeakInfo(w, false, 1, noon);
    expect(info.segments).toEqual([{ from: 22, to: 24 }, { from: 0, to: 2 }]);
    expect(info.state).toBe("off");
    expect(info.edgeHour).toBe(22);
    expect(info.nextMultiplier).toBe(3);
  });
  it("无窗口 → none", () => {
    expect(computePeakInfo([], false, 1, Date.now()).state).toBe("none");
  });
});
