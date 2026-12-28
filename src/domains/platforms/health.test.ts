// health.ts 全量导出纯函数测试（批次 10 覆盖率）：健康态派生 / 配额展示合并 / 手动预算 / 重置时间格式化。
import { describe, it, expect, vi } from "vitest";
import {
  healthStatus,
  keyInvalidFromStatus,
  deriveHealth,
  allModelValues,
  allConfiguredModelValues,
  computeQuotaDisplay,
  tierLabel,
  formatResetCountdown,
  formatResetClock,
  newManualBudget,
  computeManualBudgetDisplay,
  primaryModelValues,
} from "./health";
import type { Platform, PlatformQuota, ManualBudget } from "../../services/api";

const platform = (over: Partial<Platform> = {}): Platform =>
  ({
    id: 1,
    name: "p",
    platform_type: "openai",
    base_url: "https://x",
    api_key: "k",
    extra: "",
    models: {},
    est_balance_remaining: 0,
    est_coding_plan: "",
    status: "enabled",
    ...over,
  }) as unknown as Platform;

describe("healthStatus", () => {
  it("无请求灰 / 全失败红 / 有成功绿", () => {
    expect(healthStatus(0, 0)).toBe("unknown");
    expect(healthStatus(3, 3)).toBe("error");
    expect(healthStatus(5, 4)).toBe("healthy");
    expect(healthStatus(5, 1)).toBe("healthy");
  });
});

describe("keyInvalidFromStatus", () => {
  it("auto_disabled + 401/403 才失效", () => {
    expect(keyInvalidFromStatus("auto_disabled", "HTTP 401 from upstream")).toBe(true);
    expect(keyInvalidFromStatus("auto_disabled", "HTTP 403 x")).toBe(true);
    expect(keyInvalidFromStatus("auto_disabled", "HTTP 429 x")).toBe(false);
    expect(keyInvalidFromStatus("auto_disabled", undefined)).toBe(false);
    expect(keyInvalidFromStatus("enabled", "HTTP 401 x")).toBe(false);
  });
});

describe("deriveHealth", () => {
  it("key 失效红 → last_error 黄 → manual → enabled 绿 → 成功率 → unknown", () => {
    expect(deriveHealth({ status: "auto_disabled", lastError: "HTTP 401", manual: "ok", recentTotal: 3, recentFailures: 0 })).toBe("error");
    expect(deriveHealth({ status: "enabled", lastError: "HTTP 429", manual: undefined })).toBe("warning");
    expect(deriveHealth({ status: "disabled", lastError: undefined, manual: "ok" })).toBe("healthy");
    expect(deriveHealth({ status: "disabled", lastError: undefined, manual: "fail" })).toBe("error");
    expect(deriveHealth({ status: "enabled", lastError: undefined, manual: undefined })).toBe("healthy");
    expect(deriveHealth({ status: "disabled", lastError: undefined, manual: undefined, recentTotal: 2, recentFailures: 2 })).toBe("error");
    expect(deriveHealth({ status: "disabled", lastError: undefined, manual: undefined, recentTotal: 2, recentFailures: 0 })).toBe("healthy");
    expect(deriveHealth({ status: "disabled", lastError: undefined, manual: undefined })).toBe("unknown");
  });
});

describe("allModelValues / primaryModelValues", () => {
  it("跨槽展平去重保序；primary 只取链首", () => {
    const models = { default: ["m1", "m2"], sonnet: "m2", haiku: ["m3"] } as any;
    expect(allModelValues(models)).toEqual(["m1", "m2", "m3"]);
    expect(primaryModelValues(models)).toEqual(["m1", "m2", "m3"]);
    const primDup = { default: ["a", "b"], sonnet: ["a"] } as any;
    expect(primaryModelValues(primDup)).toEqual(["a"]);
    expect(allModelValues({})).toEqual([]);
  });
});

describe("allConfiguredModelValues", () => {
  it("合并时段档模型并去重；关掉的档不并入；非法 extra 只取默认", () => {
    const models = { default: ["m1"] } as any;
    const extra = JSON.stringify({
      time_windows: [
        { enabled: true, windows: [{ start_hour: 9, end_hour: 12 }], models: { default: ["m2", "m1"] } },
        { enabled: false, windows: [{ start_hour: 0, end_hour: 1 }], models: { default: ["m3"] } },
      ],
    });
    expect(allConfiguredModelValues({ models, extra })).toEqual(["m1", "m2"]);
    expect(allConfiguredModelValues({ models, extra: "{bad" })).toEqual(["m1"]);
    expect(allConfiguredModelValues({ models })).toEqual(["m1"]);
  });
});

describe("tierLabel", () => {
  it("档名短标签", () => {
    expect(tierLabel("five_hour")).toBe("5h");
    expect(tierLabel("weekly_limit")).toBe("week");
    expect(tierLabel("monthly")).toBe("month");
    expect(tierLabel("mcp_monthly")).toBe("MCP");
    expect(tierLabel("other")).toBe("other");
  });
});

describe("formatResetCountdown", () => {
  it("null / 非法 / 已过期 → 空；未来按 天/时/分", () => {
    expect(formatResetCountdown(null)).toBe("");
    expect(formatResetCountdown("not-a-date")).toBe("");
    expect(formatResetCountdown(new Date(Date.now() - 1000).toISOString())).toBe("");
    expect(formatResetCountdown(new Date(Date.now() + 5 * 60000).toISOString())).toBe("5m");
    expect(formatResetCountdown(new Date(Date.now() + 3 * 3600000 + 30 * 60000).toISOString())).toBe("3h 30m");
    expect(formatResetCountdown(new Date(Date.now() + 26 * 3600000).toISOString())).toBe("1d 2h");
  });
});

describe("formatResetClock", () => {
  it("null / 非法 / 已过期 → 空；当天 HH:mm，跨天 M/D HH:mm", () => {
    // 固定在本地正午：「+1 小时仍是当天」不随实际运行时刻（23 点后跨午夜）变化。
    vi.useFakeTimers({ now: new Date(2026, 0, 15, 12, 0, 0) });
    expect(formatResetClock(null)).toBe("");
    expect(formatResetClock("bad")).toBe("");
    expect(formatResetClock(new Date(Date.now() - 1000).toISOString())).toBe("");
    const inHour = new Date(Date.now() + 3600000);
    const clock = formatResetClock(inHour.toISOString());
    expect(clock).toMatch(/^\d{2}:\d{2}$/);
    // 跨天：+40 天必然不同日 → 带 M/D 前缀
    const far = new Date(Date.now() + 40 * 24 * 3600000);
    const farClock = formatResetClock(far.toISOString());
    expect(farClock).toContain("/");
    expect(farClock.endsWith(farClock.slice(-5))).toBe(true);
    vi.useRealTimers();
  });
});

describe("newManualBudget", () => {
  it("默认字段与唯一 id", () => {
    const a = newManualBudget();
    const b = newManualBudget();
    expect(a.id).not.toBe(b.id);
    expect(a.kind).toBe("total");
    expect(a.unit).toBe("usd");
    expect(a.amount).toBe(0);
    expect(a.enabled).toBe(true);
    expect(a.window_hours).toBeNull();
    expect(a.window_unit).toBe("hour");
    expect(a.consumed).toBe(0);
    expect(a.window_start_at).toBeNull();
  });
});

describe("computeManualBudgetDisplay", () => {
  const budget = (over: Partial<ManualBudget>): ManualBudget =>
    ({ id: "x", kind: "total", unit: "usd", amount: 100, window_hours: null, window_unit: "hour", consumed: 0, window_start_at: null, enabled: true, ...over }) as ManualBudget;

  it("undefined / 空 / 全禁用 / 零额 → null", () => {
    expect(computeManualBudgetDisplay(undefined)).toBeNull();
    expect(computeManualBudgetDisplay([])).toBeNull();
    expect(computeManualBudgetDisplay([budget({ enabled: false }), budget({ amount: 0 })])).toBeNull();
  });

  it("取剩余比例最低条；耗尽 depleted；ratio 夹 0-1", () => {
    const d = computeManualBudgetDisplay([
      budget({ id: "a", amount: 100, consumed: 10 }),
      budget({ id: "b", amount: 50, consumed: 45 }),
    ]);
    expect(d?.hasData).toBe(true);
    expect(d?.remaining).toBe(5);
    expect(d?.amount).toBe(50);
    expect(d?.ratio).toBe(0.1);
    expect(d?.depleted).toBe(false);

    const dep = computeManualBudgetDisplay([budget({ amount: 10, consumed: 12 })]);
    expect(dep?.depleted).toBe(true);
    expect(dep?.ratio).toBe(0);
  });
});

describe("computeQuotaDisplay", () => {
  it("无预估无真查 → 空结果", () => {
    const r = computeQuotaDisplay(platform(), undefined, false);
    expect(r).toEqual({ estimated: false, balanceRemaining: null, balanceTotal: null, currency: "USD", tiers: [], hasData: false });
  });

  it("预估分支：余额 + coding plan 档（带窗口起点）", () => {
    const now = Date.now();
    const p = platform({
      est_balance_remaining: 12.5,
      est_coding_plan: JSON.stringify({
        tiers: [
          { name: "five_hour", est_utilization: 40, coef_per_token: 1, util_at_last_real: 0, tokens_since_real: 0, has_base: true, limit: 100, window_start: now - 3600000, window_end: now + 3600000 },
          { name: "weekly_limit", est_utilization: 0, coef_per_token: 1, util_at_last_real: 0, tokens_since_real: 0, has_base: true },
        ],
        level: null,
      }),
    });
    const r = computeQuotaDisplay(p, undefined, false, "USD");
    expect(r.estimated).toBe(true);
    expect(r.hasData).toBe(true);
    expect(r.balanceRemaining).toBe(12.5);
    expect(r.currency).toBe("USD");
    expect(r.tiers).toHaveLength(2);
    expect(r.tiers[0].remainPct).toBe(60);
    expect(r.tiers[0].remaining).toBe(60);
    expect(r.tiers[0].resetsAt).not.toBeNull();
    // 无周期起点 → resetsAt null、remainPct 100
    expect(r.tiers[1].remainPct).toBe(100);
    expect(r.tiers[1].resetsAt).toBeNull();
  });

  it("ACU 币种余额保留原值（币种标签仅在真查 ACU 时置 ACU）", () => {
    const p = platform({ est_balance_remaining: 3, est_coding_plan: "" });
    const r = computeQuotaDisplay(p, undefined, false, "ACU");
    expect(r.balanceRemaining).toBe(3);
    expect(r.currency).toBe("USD");
  });

  it("真查分支：balance 非 ACU 折 USD、coding_plan tiers、balanceTotal", () => {
    const q: PlatformQuota = {
      success: true,
      error: null,
      queried_at: 0,
      balance: { remaining: 100, total: 200, used: 100, currency: "USD", is_valid: true },
      coding_plan: {
        tiers: [{ name: "five_hour", utilization: 50, resets_at: new Date(Date.now() + 3600000).toISOString(), limit: 10, remaining: 5 }],
        level: null,
      },
    };
    const r = computeQuotaDisplay(platform(), q, true);
    expect(r.estimated).toBe(false);
    expect(r.balanceRemaining).toBe(100);
    expect(r.balanceTotal).toBe(200);
    expect(r.hasData).toBe(true);
    expect(r.tiers).toHaveLength(1);
    expect(r.tiers[0].remainPct).toBe(50);
    expect(r.tiers[0].resetsAt).not.toBeNull();
  });

  it("ACU 真查：used 当余额、total 抑制、resets_at 非法 → 中性档", () => {
    const q: PlatformQuota = {
      success: true,
      error: null,
      queried_at: 0,
      balance: { remaining: 0, total: null, used: 42, currency: "ACU", is_valid: true },
      coding_plan: { tiers: [{ name: "five_hour", utilization: 20, resets_at: "bad-date", limit: null, remaining: null }], level: null },
    };
    const r = computeQuotaDisplay(platform({ est_balance_remaining: 0 }), q, true);
    expect(r.balanceRemaining).toBe(42);
    expect(r.balanceTotal).toBeNull();
    expect(r.currency).toBe("ACU");
    expect(r.tiers[0].resetsAt).toBe("bad-date");
  });

  it("真查无 balance 无 coding_plan → hasData false；仅 balance 也有数据", () => {
    const empty: PlatformQuota = { success: true, error: null, queried_at: 0, balance: null, coding_plan: null };
    expect(computeQuotaDisplay(platform(), empty, false).hasData).toBe(false);
    const balOnly: PlatformQuota = { success: true, error: null, queried_at: 0, balance: { remaining: 5, total: null, used: null, currency: "USD", is_valid: true }, coding_plan: null };
    const r = computeQuotaDisplay(platform({ est_balance_remaining: 0 }), balOnly, false);
    expect(r.hasData).toBe(true);
    expect(r.balanceTotal).toBeNull();
  });

  it("未校准时优先预估；校准后真查压过预估", () => {
    const p = platform({ est_balance_remaining: 9, est_coding_plan: "" });
    const q: PlatformQuota = { success: true, error: null, queried_at: 0, balance: { remaining: 1, total: null, used: null, currency: "USD", is_valid: true }, coding_plan: null };
    expect(computeQuotaDisplay(p, q, false).estimated).toBe(true);
    expect(computeQuotaDisplay(p, q, true).balanceRemaining).toBe(1);
  });
});
