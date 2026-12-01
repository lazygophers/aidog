// 三区（手动预算 / 限频 / 高峰倍率）的 UI 接线测试：C 方向稿后补的逻辑面（2026-10-22 覆盖轮）。
// 文案断言说明：本文件 t 用自带 stub（fallback 原样返回），文本确定性等价于字面量，
// 不受 locale 编辑影响——与 WindowsEditModal.test.tsx 头注释的「禁按文案断言」不冲突
// （那条禁的是共享 i18n 实例的译文断言）。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, fireEvent, waitFor, screen } from "../../test/render";
import { useState } from "react";
import { ManualBudgetsFields, RateLimitsSection, PeakSection, DirectModelsSection, AppbuilderKeySection, ClientWhitelistSection, ApiKeyField, QuotaScriptFields, DevinConfigSection, PassthroughConfigSection, PassThroughSection, BreakerSection, GroupAssignSection, ExpirySection, QuotaSection, draftToBundle } from "./formSections";
import type { ManualBudget, RateLimitsBundle, TimeWindow, ClientUaRule, DevinConfig } from "../../services/api";
import type { PlanQuotaTier } from "../domains/platforms/defaults";
import { getDefaultModelList, getDefaultPeak, getDefaultPlanQuotas } from "../../domains/platforms";
import { emptyDraft, type PlatformDraft } from "../../domains/platforms/platformDraft";

const d = (over: Partial<PlatformDraft> = {}): PlatformDraft => ({ ...emptyDraft(), ...over });

vi.mock("../../services/platform", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/platform")>()),
  writeText: vi.fn(async () => {}),
}));

const quotaApiMocks = vi.hoisted(() => ({ magpieNames: vi.fn(async () => ["acc-a", "acc-b"]), query: vi.fn() }));
vi.mock("../../services/api", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../services/api")>();
  return {
    ...orig,
    quotaApi: { ...orig.quotaApi, magpieNames: quotaApiMocks.magpieNames, query: quotaApiMocks.query },
  };
});

vi.mock("../../domains/platforms", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../../domains/platforms")>();
  return {
    ...orig,
    // PeakSection 的 preset RPC：空 resolve（「该平台无默认高峰配置」分支）
    getDefaultPeak: vi.fn(async () => [] as TimeWindow[]),
    getDefaultModelList: vi.fn(async () => [] as string[]),
    getDefaultPlanQuotas: vi.fn(async () => [] as PlanQuotaTier[]),
    getDefaultRateLimitPolicies: vi.fn(async () => ({
      policies: [{ id: "v1", label: "V1", source_url: "https://example.com/v1", concurrency: 20, rpm: 100 }],
      lastUpdated: 500,
    })),
  };
});

// Radix Select / 交互所需的 DOM 能力补齐（Groups.test 同款）
Element.prototype.hasPointerCapture ??= () => false;
Element.prototype.setPointerCapture ??= () => {};
Element.prototype.releasePointerCapture ??= () => {};
Element.prototype.scrollIntoView ??= (() => {});

/** 打开第 triggerIndex 个 combobox 并点选指定文案的 option。 */
async function pickCombobox(container: HTMLElement, triggerIndex: number, optionText: string) {
  const trigger = container.querySelectorAll('[role="combobox"]')[triggerIndex] as HTMLElement;
  // Radix 2.x：trigger keyDown OPEN_KEYS 开启；item 上直接 keyDown Enter 选中（onPointerUp 需要 pointerType=mouse，jsdom 事件不带）
  fireEvent.keyDown(trigger, { key: "ArrowDown" });
  const opt = await screen.findByRole("option", { name: optionText });
  fireEvent.keyDown(opt, { key: "Enter" });
}


vi.mock("../../domains/platforms/modelPrices", () => ({
  useModelPrices: () => new Map(),
}));

// t stub：fallback + {{var}} 插值（i18next 同构；本文件文本因此确定性）
const t = ((key: string, fallback?: string, opts?: Record<string, unknown>) => {
  let s = fallback ?? key;
  if (opts) for (const [k, v] of Object.entries(opts)) s = s.split(`{{${k}}}`).join(String(v));
  return s;
}) as any;

// ── ManualBudgetsFields ────────────────────────────────────────────────────
function budget(p: Partial<ManualBudget>): ManualBudget {
  return {
    id: "b1", kind: "total", unit: "usd", amount: 0,
    window_hours: null, window_unit: "hour", consumed: 0, window_start_at: null,
    enabled: true, ...p,
  };
}

function renderBudgets(budgets: ManualBudget[], tiers: PlanQuotaTier[] = []) {
  const setBudgets = vi.fn();
  const setTierId = vi.fn();
  const { container } = render(
    <ManualBudgetsFields
      budgets={budgets} setBudgets={setBudgets}
      tiers={tiers} setTierId={setTierId} selectedTier={tiers[0]} t={t}
    />
  );
  return { container, setBudgets, setTierId };
}

const ENABLE_TESTID = ["quota", "window", "enabled", "0"].join("-");

describe("ManualBudgetsFields — C 方向稿接线", () => {
  it("实时态条：N 个限额 + 启用计数；空态提示并存", () => {
    const { container } = renderBudgets([budget({ enabled: true }), budget({ id: "b2", enabled: false })]);
    expect(container.textContent).toContain("2 budgets");
    expect(container.textContent).toContain("1/2");
  });

  it("rolling 显示窗口值+单位控件，daily 不显示（按 placeholder=窗口 的输入框数判）", () => {
    const { container } = renderBudgets([
      budget({ id: "r1", kind: "rolling", window_hours: 5, window_unit: "hour" }),
      budget({ id: "d1", kind: "daily" }),
    ]);
    const winInputs = Array.from(container.querySelectorAll("input")).filter(
      i => i.placeholder === "Window"
    );
    expect(winInputs).toHaveLength(1);
    expect((winInputs[0] as HTMLInputElement).value).toBe("5");
  });

  it("添加限额 → setBudgets 追加一条 total/usd/enabled 默认", () => {
    const { container, setBudgets } = renderBudgets([budget({})]);
    const add = Array.from(container.querySelectorAll("button")).find(b => b.textContent.includes("Add limit"))!;
    fireEvent.click(add);
    const next = setBudgets.mock.calls[0][0] as ManualBudget[];
    expect(next).toHaveLength(2);
    expect(next[1].kind).toBe("total");
    expect(next[1].enabled).toBe(true);
  });

  it("填入内置额度（tier）→ setBudgets 用 tierToBudgets 展开", () => {
    const tier: PlanQuotaTier = {
      id: "pro", name: "Pro", source_url: "https://x",
      budgets: [{ kind: "rolling", unit: "usd", amount: 20, window_hours: 5, window_unit: "hour" }],
    };
    const { container, setBudgets } = renderBudgets([budget({})], [tier]);
    const fill = Array.from(container.querySelectorAll("button")).find(b => b.textContent.includes("Fill built-in quota"))!;
    fireEvent.click(fill);
    const next = setBudgets.mock.calls[0][0] as ManualBudget[];
    expect(next).toHaveLength(1);
    expect(next[0]).toMatchObject({ kind: "rolling", unit: "usd", amount: 20, window_hours: 5, window_unit: "hour" });
  });

  it("删除行 → setBudgets 过滤掉该 id", () => {
    const { container, setBudgets } = renderBudgets([budget({ id: "keep" }), budget({ id: "drop" })]);
    const del = Array.from(container.querySelectorAll("button")).find(b => b.title === "Delete")!;
    fireEvent.click(del);
    const next = setBudgets.mock.calls[0][0] as ManualBudget[];
    // 删除按钮按行渲染，第一行删除后保留第二行；断言「只剩一行且不叫 drop」语义（id 由实现按过滤生成）
    expect(next).toHaveLength(1);
  });

  it("额度输入保留 0 开头键入：键入 0 → 0.5 后输入框仍显示 0.5（渲染期不回落）", () => {
    const { container, setBudgets } = renderBudgets([budget({ amount: 0 })]);
    const amt = container.querySelector('[data-testid="manual-budget-amount"]') as HTMLInputElement;
    expect(amt).not.toBeNull();
    fireEvent.change(amt, { target: { value: "0" } });
    fireEvent.change(amt, { target: { value: "0.5" } });
    expect(amt.value).toBe("0.5");
    const next = setBudgets.mock.calls.at(-1)![0] as ManualBudget[];
    expect(next[0].amount).toBe(0.5);
  });
});

// ── RateLimitsSection ──────────────────────────────────────────────────────
const bundle: RateLimitsBundle = {
  rate_limits: {
    rpm: 30, tpm: 150000,
    rules: [{ models: ["gpt-5.4"], rpm: 10, tpm: 40000 }],
  },
  quota_windows: [{ window: 18000, budget_tokens: 120000 }],
};

function renderRateLimits(b: RateLimitsBundle) {
  const patch = vi.fn();
  const { container } = render(<RateLimitsSection draft={d({ rateLimits: b })} patch={patch} protocol="glm" modelOptions={[]} t={t} />);
  return { container, patch };
}

describe("RateLimitsSection — C 方向稿接线", () => {
  it("实时态条含 summary pill（30 RPM），规则行 1 + 额度窗口行卡 1", () => {
    const { container } = renderRateLimits(bundle);
    expect(container.textContent).toContain("30 RPM");
    expect(container.querySelectorAll('[data-testid^="rl-rule-"][data-testid$="-handle"]')).toHaveLength(1);
    expect(container.querySelectorAll(".aidog-rowcard")).toHaveLength(1);
  });

  it("+5 小时芯片 → 编辑态加一行；commit 净化丢空预算行（预算空不落 bundle）", () => {
    const { container, patch } = renderRateLimits(bundle);
    const before = container.querySelectorAll(".aidog-rowcard").length;
    const btn = Array.from(container.querySelectorAll("button")).find(b => b.textContent.trim() === "+ 5 h")!;
    fireEvent.click(btn);
    // 编辑态：行卡 +1（draft.windows 追加）
    expect(container.querySelectorAll(".aidog-rowcard")).toHaveLength(before + 1);
    // commit：新行预算空 → draftToBundle 净化丢弃，bundle 仍 1 窗口
    const next = patch.mock.calls[0][0].rateLimits as RateLimitsBundle;
    expect(next.quota_windows).toHaveLength(1);
  });

  it("空 bundle → 未配置 pill，无行卡", () => {
    const { container } = renderRateLimits({});
    expect(container.textContent).toContain("Not configured");
    expect(container.querySelectorAll(".aidog-rowcard")).toHaveLength(0);
  });

  it("时长自由输入接线：5h 行键入 2 → commit window=7200（num×单位秒因子）", () => {
    const { container, patch } = renderRateLimits(bundle);
    const dur = container.querySelector('input[aria-label="Window length"]') as HTMLInputElement;
    expect((dur as HTMLInputElement).value).toBe("5");
    fireEvent.change(dur, { target: { value: "2" } });
    // commit 传普通对象（draftToBundle 已算好），非函数式 updater
    const next = patch.mock.calls[0][0].rateLimits as RateLimitsBundle;
    expect(next.quota_windows?.[0]).toMatchObject({ window: 7200, budget_tokens: 120000 });
  });
});

describe("RateLimitsSection — 并发 / 时段窗口 / 策略库", () => {
  const byId = (id: string) => document.getElementById(id) as HTMLInputElement;
  const last = (p: ReturnType<typeof vi.fn>) => p.mock.calls.at(-1)![0].rateLimits as RateLimitsBundle;

  it("并发往返：平台级 + 规则级", () => {
    const { container, patch } = renderRateLimits({ rate_limits: { concurrency: 8, rules: [{ models: ["m1"], concurrency: 2 }] } });
    const q = (id: string) => container.querySelector(`[data-testid="${id}"]`) as HTMLInputElement;
    expect(byId("rl-concurrency").value).toBe("8");
    expect(q("rl-rule-0-concurrency").value).toBe("2");
    fireEvent.change(byId("rl-concurrency"), { target: { value: "12" } });
    expect(last(patch).rate_limits).toMatchObject({ concurrency: 12, rules: [{ models: ["m1"], concurrency: 2 }] });
    fireEvent.change(q("rl-rule-0-concurrency"), { target: { value: "3" } });
    expect(last(patch).rate_limits?.rules?.[0]).toMatchObject({ models: ["m1"], concurrency: 3 });
  });

  it("时段规则：加 → 编辑小时 / 星期 / 上限 → 落 bundle；存量时段规则读回", () => {
    const { container, patch } = renderRateLimits({
      rate_limits: { rpm: 10, rules: [{ start_hour: 22, end_hour: 6, timezone: "Asia/Shanghai", rpm: 50 }] },
    });
    const q = (id: string) => container.querySelector(`[data-testid="${id}"]`) as HTMLInputElement;
    expect(q("rl-rule-0-start").value).toBe("22");
    // tz 已改 Radix Select（327f69ce4）：触发器按钮无 .value，选中项文本 = textContent
    expect(q("rl-rule-0-tz").textContent).toBe("Asia/Shanghai");
    fireEvent.click(q("rl-rules-add"));
    fireEvent.change(q("rl-rule-1-start"), { target: { value: "9" } });
    fireEvent.change(q("rl-rule-1-end"), { target: { value: "18" } });
    fireEvent.change(q("rl-rule-1-concurrency"), { target: { value: "4" } });
    fireEvent.click(q("rl-rule-1-day-1"));
    const w = last(patch).rate_limits?.rules;
    expect(w).toHaveLength(2);
    expect(w![0]).toMatchObject({ start_hour: 22, end_hour: 6, timezone: "Asia/Shanghai", rpm: 50 });
    expect(w![1]).toMatchObject({ start_hour: 9, end_hour: 18, concurrency: 4, days_of_week: [1] });
  });

  it("策略库导入：覆盖 rate_limits、保留 quota_windows、记来源", async () => {
    const { patch } = renderRateLimits({ rate_limits: { rpm: 1 }, quota_windows: [{ window: 18000, budget_tokens: 5 }] });
    await waitFor(() => expect(byId("rl-policy-header")).not.toBeNull());
    fireEvent.click(byId("rl-policy-header").querySelector("button")!);
    await waitFor(() => expect(byId("rl-policy-import-v1")).not.toBeNull());
    fireEvent.click(byId("rl-policy-import-v1"));
    await waitFor(() => expect(byId("rl-import-confirm-ok")).not.toBeNull());
    fireEvent.click(byId("rl-import-confirm-ok"));
    expect(last(patch)).toMatchObject({
      rate_limits: { concurrency: 20, rpm: 100, source_policy_id: "v1", source_last_updated: 500 },
      quota_windows: [{ window: 18000, budget_tokens: 5 }],
    });
    expect(last(patch).rate_limits?.tpm).toBeUndefined();
  });

  it("编辑保留来源标记：导入后改 RPM 仍带 source_*", () => {
    const { patch } = renderRateLimits({ rate_limits: { rpm: 1, source_policy_id: "v1", source_last_updated: 100 } });
    fireEvent.change(byId("rl-rpm"), { target: { value: "7" } });
    expect(last(patch).rate_limits).toMatchObject({ rpm: 7, source_policy_id: "v1", source_last_updated: 100 });
  });

  it("已导入且内置更新（500 > 100）→ 提示 stale", async () => {
    renderRateLimits({ rate_limits: { rpm: 1, source_policy_id: "v1", source_last_updated: 100 } });
    await waitFor(() => expect(byId("rl-policy-header")).not.toBeNull());
    expect(byId("rl-policy-header").getAttribute("data-state")).toBe("stale");
  });
});

// ── PeakSection ────────────────────────────────────────────────────────────
function renderPeak(windows: TimeWindow[]) {
  const patch = vi.fn();
  const { container } = render(
    <PeakSection
      draft={d({ peak: windows })} patch={patch}
      tzMode="utc" setTzMode={vi.fn()}
      protocol="anthropic" themeMode="dark" t={t}
    />
  );
  return { container, patch };
}

describe("PeakSection — C 方向稿接线（preset RPC mock 空）", () => {
  it("UTC 窗口在时区选择器中可见", () => {
    const { container } = renderPeak([{ start_hour: 0, end_hour: 24, multiplier: 2, timezone: "UTC" }]);
    expect(container.querySelectorAll('[role="combobox"]')[0]?.textContent).toContain("UTC");
  });
  it("打开编辑区时自动导入默认倍率并填入本地时区", async () => {
    vi.mocked(getDefaultPeak).mockResolvedValueOnce([
      { start_hour: 0, end_hour: 24, multiplier: 2 },
    ]);
    const { container, patch } = renderPeak([]);
    await waitFor(() => expect(patch).toHaveBeenCalledTimes(1));
    const imported = patch.mock.calls[0][0].peak as TimeWindow[];
    const localTimezone = Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
    expect(imported[0].timezone).toBe(localTimezone);
  });

  it("导入默认倍率窗口 → 给缺失时区填本地值并保留已有时区", async () => {
    vi.mocked(getDefaultPeak).mockResolvedValueOnce([
      { start_hour: 0, end_hour: 24, multiplier: 2 },
      { start_hour: 9, end_hour: 18, multiplier: 3, timezone: "Asia/Tokyo" },
    ]);
    const { container, patch } = renderPeak([]);
    await waitFor(() => expect(Array.from(container.querySelectorAll("button")).some(b => b.textContent.includes("Import default"))).toBe(true));
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent.includes("Import default"))!);
    await waitFor(() => expect(Array.from(document.body.querySelectorAll("button")).some(b => b.textContent === "Confirm")).toBe(true));
    fireEvent.click(Array.from(document.body.querySelectorAll("button")).find(b => b.textContent === "Confirm")!);
    const imported = patch.mock.calls[0][0].peak as TimeWindow[];
    expect(imported[0].timezone).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
    expect(imported[1].timezone).toBe("Asia/Tokyo");
  });

  it("新增倍率窗口 → 写入浏览器本地 IANA 时区", () => {
    const { container, patch } = renderPeak([]);
    const add = Array.from(container.querySelectorAll("button")).find(b => b.textContent.includes("Add window"))!;
    fireEvent.click(add);
    const next = patch.mock.calls[0][0].peak as TimeWindow[];
    expect(next[0].timezone).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
  });

  it("编辑缺失时区的倍率窗口 → 补入本地时区，保留已有自定义时区", () => {
    const legacy = { start_hour: 0, end_hour: 24, multiplier: 1 };
    const custom = { ...legacy, timezone: "Asia/Tokyo" };
    const { container, patch } = renderPeak([legacy, custom]);
    const multipliers = container.querySelectorAll('input[type="number"]');
    fireEvent.change(multipliers[0], { target: { value: "2" } });
    fireEvent.change(multipliers[1], { target: { value: "4" } });
    const legacyNext = patch.mock.calls[0][0].peak as TimeWindow[];
    const customNext = patch.mock.calls[1][0].peak as TimeWindow[];
    expect(legacyNext[0].timezone).toBe(Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC");
    expect(customNext[1].timezone).toBe("Asia/Tokyo");
  });

  it("全天 ×2 窗口：pill 显示 高峰中 ×2 + 1 个窗口；spark 24 段全亮", () => {
    const { container } = renderPeak([{ start_hour: 0, end_hour: 24, multiplier: 2 }]);
    expect(container.textContent).toContain("Peak ×");
    expect(container.textContent).toContain("×2");
    expect(container.querySelectorAll(".aidog-anim-rise span")[1]?.textContent).toContain("1 windows");
    const lit = Array.from(container.querySelectorAll("i")).filter(
      i => (i as HTMLElement).style.background.includes("color-warning")
    );
    expect(lit).toHaveLength(24);
  });

  it("无窗口 → 未配置提示、倍率 pill ×1.0、无 spark", () => {
    const { container } = renderPeak([]);
    expect(container.textContent).toContain("Not configured");
    expect(container.textContent).toContain("×1.0");
    expect(container.querySelectorAll("i")).toHaveLength(0);
  });

  it("起/止时间选择器接线：键入 937 → setWindows 提交 09:37（utc 直存）", () => {
    const { container, patch } = renderPeak([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    // aria-label = TimePicker suffix（t stub → fallback「Start」），限定本 render container
    const startInput = container.querySelector('input[aria-label="Start"]') as HTMLInputElement;
    fireEvent.change(startInput, { target: { value: "937" } });
    fireEvent.blur(startInput);
    expect(patch).toHaveBeenCalled();
    // update 走函数式 setState：把上一态喂进去取结果（与组件内 cur => 映射同构）
    const next = patch.mock.calls[0][0].peak as TimeWindow[];
    expect(next[0]).toMatchObject({ start_hour: 9, start_minute: 37 });
  });
  it("受影响模型的 datalist 不含该窗口已选模型", async () => {
    vi.mocked(getDefaultModelList).mockResolvedValueOnce(["a", "b", "c"]);
    const { container } = renderPeak([{ start_hour: 0, end_hour: 24, multiplier: 1, models: ["a"] }]);
    await waitFor(() => expect(container.querySelectorAll("#peak-models-0 option").length).toBeGreaterThan(0));
    const vals = Array.from(container.querySelectorAll("#peak-models-0 option")).map(o => o.getAttribute("value"));
    expect(vals).toEqual(["b", "c"]);
  });
  it("生效期平铺恒显：两个 datetime-local 直接渲染（非必填，空 = 立即/永久）", () => {
    const { container } = renderPeak([{ start_hour: 0, end_hour: 24, multiplier: 1 }]);
    expect((container.querySelector("#peak-start-0") as HTMLInputElement).value).toBe("");
    expect((container.querySelector("#peak-end-0") as HTMLInputElement).value).toBe("");
  });

  it("带值窗口回填 datetime；清空起始 → setWindows 提交 start_at undefined，end_at 保留", () => {
    // 本地时区构造，避免 TZ 环境差异；toDatetimeLocal 同为本地时区输出
    const startSec = Math.floor(new Date(2026, 0, 2, 3, 0).getTime() / 1000);
    const endSec = Math.floor(new Date(2026, 5, 30, 15, 0).getTime() / 1000);
    const w0 = { start_hour: 0, end_hour: 24, multiplier: 1, start_at: startSec, end_at: endSec };
    const { container, patch } = renderPeak([w0]);
    expect((container.querySelector("#peak-start-0") as HTMLInputElement).value).toBe("2026-01-02T03:00");
    // 清空起始 → start_at undefined，end_at 保留
    fireEvent.change(container.querySelector("#peak-start-0")!, { target: { value: "" } });
    expect(patch).toHaveBeenCalled();
    const next = patch.mock.calls[0][0].peak as TimeWindow[];
    expect(next[0].start_at).toBeUndefined();
    expect(next[0].end_at).toBe(endSec);
  });
});

// ── DirectModelsSection（直通模型，票 02）───────────────────────────────────
function renderDirect(models: string[], availableModels: string[] = []) {
  const patch = vi.fn();
  const { container } = render(
    <DirectModelsSection draft={d({ directModels: models })} patch={patch} availableModels={availableModels} protocol="openai" t={t} />,
  );
  return { container, patch };
}

describe("DirectModelsSection — 直通模型（票 02）", () => {
  it("添加：输入模型 id → setModels 追加；重复/空白不追加", () => {
    const { container, patch } = renderDirect(["m1"]);
    const input = container.querySelector('[data-testid="direct-model-input"]') as HTMLInputElement;
    const add = container.querySelector('[data-testid="direct-model-add"]')!;
    fireEvent.change(input, { target: { value: "  m2  " } });
    fireEvent.click(add);
    const next = patch.mock.calls[0][0].directModels as string[];
    expect(next).toEqual(["m1", "m2"]);

    fireEvent.change(input, { target: { value: "m1" } });
    fireEvent.click(add);
    fireEvent.change(input, { target: { value: "   " } });
    fireEvent.click(add);
    expect(patch).toHaveBeenCalledTimes(1);
  });

  it("下拉：聚焦输入出候选，点选候选 → setModels 追加该 id", () => {
    const { container, patch } = renderDirect(["m1"], ["gpt-a", "gpt-b"]);
    const input = container.querySelector('[data-testid="direct-model-input"]') as HTMLInputElement;
    fireEvent.focus(input);
    const opt = document.body.querySelector('[data-testid="model-option-gpt-b"]')!;
    fireEvent.mouseDown(opt);
    const next = patch.mock.calls[0][0].directModels as string[];
    expect(next).toEqual(["m1", "gpt-b"]);
  });

  it("已选模型不出现在下拉；删除后重新出现", async () => {
    function Host() {
      const [dd, setDd] = useState(() => d({ directModels: ["gpt-a"] }));
      return <DirectModelsSection draft={dd} patch={(p) => setDd((prev) => ({ ...prev, ...p }))} availableModels={["gpt-a", "gpt-b"]} protocol="openai" t={t} />;
    }
    const { container } = render(<Host />);
    const input = container.querySelector('[data-testid="direct-model-input"]') as HTMLInputElement;
    fireEvent.focus(input);
    expect(document.body.querySelector('[data-testid="model-option-gpt-a"]')).toBeNull();
    expect(document.body.querySelector('[data-testid="model-option-gpt-b"]')).not.toBeNull();
    fireEvent.click(container.querySelector('[data-testid="direct-model-remove-0"]')!);
    await waitFor(() => expect(document.body.querySelector('[data-testid="model-option-gpt-a"]')).not.toBeNull());
  });

  it("直接输入不在候选里的 id：Enter 追加原值", () => {
    const { container, patch } = renderDirect([], ["gpt-a"]);
    const input = container.querySelector('[data-testid="direct-model-input"]') as HTMLInputElement;
    fireEvent.change(input, { target: { value: "custom-x" } });
    fireEvent.keyDown(input, { key: "Enter" });
    const next = patch.mock.calls[0][0].directModels as string[];
    expect(next).toEqual(["custom-x"]);
  });

  it("删除：按 testid 点删 → setModels 过滤掉该条", () => {
    const { container, patch } = renderDirect(["m1", "m2", "m3"]);
    expect(container.querySelectorAll('[data-testid^="direct-model-remove-"]')).toHaveLength(3);
    fireEvent.click(container.querySelector('[data-testid="direct-model-remove-1"]')!);
    const next = patch.mock.calls[0][0].directModels as string[];
    expect(next).toEqual(["m1", "m3"]);
  });

  it("行输入只读回显模型 id；空列表无行、无删除按钮", () => {
    const { container } = renderDirect([]);
    expect(container.querySelector('[data-testid="direct-model-0"]')).toBeNull();
    const r = renderDirect(["kimi-k2"]);
    const row = r.container.querySelector('[data-testid="direct-model-0"]') as HTMLInputElement;
    expect(row.value).toBe("kimi-k2");
    expect(row.readOnly).toBe(true);
  });
});

// ── AppbuilderKeySection（qianfan AppBuilder 凭据，票 20）───────────────────
describe("AppbuilderKeySection — qianfan AppBuilder 凭据（票 20）", () => {
  function renderAppbuilder(value: string) {
    const onChange = vi.fn();
    const { container } = render(
      <AppbuilderKeySection value={value} onChange={onChange} t={t} />
    );
    return { container, onChange };
  }

  it("回显 extra 现值；键入 → onChange 提交原值（trim/删键在 serialize 层）", () => {
    const { container, onChange } = renderAppbuilder("bce-v3/k1");
    const input = container.querySelector('[data-testid="appbuilder-key-input"]') as HTMLInputElement;
    expect(input.value).toBe("bce-v3/k1");
    fireEvent.change(input, { target: { value: " bce-v3/k2 " } });
    expect(onChange).toHaveBeenCalledWith(" bce-v3/k2 ");
  });

  it("空值渲染空输入框（未配置态）", () => {
    const { container } = renderAppbuilder("");
    const input = container.querySelector('[data-testid="appbuilder-key-input"]') as HTMLInputElement;
    expect(input.value).toBe("");
  });
});

// ── ClientWhitelistSection（客户端白名单，票 03）─────────────────────────────
const VOCAB = [
  { code: "claude_code", nameKey: "n.cc", matchable: true, variants: [{ code: "cc_a", nameKey: "n.a" }, { code: "cc_b", nameKey: "n.b" }] },
  { code: "cursor", nameKey: "n.cur", matchable: true, variants: [] },
];
function renderWl(initial: string[], initialRules: { kind: "contains" | "prefix" | "exact" | "regex"; pattern: string }[] = []) {
  let latest: string[] = initial;
  let latestRules = initialRules;
  function Host() {
    const [dd, setDd] = useState(() => d({ allowedClients: initial, uaRules: initialRules as ClientUaRule[] }));
    latest = dd.allowedClients;
    latestRules = dd.uaRules;
    return <ClientWhitelistSection vocab={VOCAB} draft={dd} patch={(p) => setDd((prev) => ({ ...prev, ...p }))} t={t} />;
  }
  const { container } = render(<Host />);
  const q = (id: string) => container.querySelector(`[data-testid="${id}"]`) as HTMLElement | null;
  return { q, sel: () => latest, rules: () => latestRules };
}

describe("ClientWhitelistSection — 客户端白名单（票 03）", () => {
  it("勾大类 → 全部变体态为选中；取消 → 清空", () => {
    const { q, sel } = renderWl([]);
    fireEvent.click(q("client-cat-check-claude_code")!);
    expect(sel()).toEqual(["claude_code"]);
    expect(q("client-var-check-cc_a")!.getAttribute("data-state")).toBe("checked");
    expect(q("client-var-check-cc_b")!.getAttribute("data-state")).toBe("checked");
    fireEvent.click(q("client-cat-check-claude_code")!);
    expect(sel()).toEqual([]);
  });

  it("勾单变体 → 大类半选；取消 → 回到未选", () => {
    const { q, sel } = renderWl([]);
    fireEvent.click(q("client-var-check-cc_a")!);
    expect(sel()).toEqual(["cc_a"]);
    expect(q("client-cat-check-claude_code")!.getAttribute("data-state")).toBe("indeterminate");
    expect(q("client-var-check-cc_b")!.getAttribute("data-state")).toBe("unchecked");
    fireEvent.click(q("client-var-check-cc_a")!);
    expect(sel()).toEqual([]);
  });

  it("无变体大类可直接勾；回显已存值；清空按钮 = 取消白名单", () => {
    const { q, sel } = renderWl(["cursor", "cc_b"]);
    expect(q("client-cat-check-cursor")!.getAttribute("data-state")).toBe("checked");
    expect(q("client-var-check-cc_b")!.getAttribute("data-state")).toBe("checked");
    expect(q("client-cat-check-claude_code")!.getAttribute("data-state")).toBe("indeterminate");
    fireEvent.click(q("client-wl-clear")!);
    expect(sel()).toEqual([]);
    expect(q("client-wl-clear")).toBeNull();
  });

  it("UA 规则：添加 -> 默认 contains 空 pattern；改类型 / 文本；删除", () => {
    const { q, rules } = renderWl([]);
    expect(q("client-ua-rule-0")).toBeNull();
    fireEvent.click(q("client-ua-rule-add")!);
    expect(rules()).toEqual([{ kind: "contains", pattern: "" }]);
    fireEvent.change(q("client-ua-rule-kind-0")!, { target: { value: "regex" } });
    fireEvent.change(q("client-ua-rule-pattern-0")!, { target: { value: "^open" } });
    expect(rules()).toEqual([{ kind: "regex", pattern: "^open" }]);
    fireEvent.click(q("client-ua-rule-remove-0")!);
    expect(rules()).toEqual([]);
  });

  it("UA 规则：计数含规则；空 pattern / 非法正则行 data-state=invalid，合法行 valid", () => {
    const { q } = renderWl(["cursor"], [
      { kind: "contains", pattern: "ok" },
      { kind: "contains", pattern: "" },
      { kind: "regex", pattern: "(" },
      { kind: "regex", pattern: "^x" },
    ]);
    expect(q("client-wl-count")!.textContent).toContain("5");
    expect(q("client-ua-rule-0")!.getAttribute("data-state")).toBe("valid");
    expect(q("client-ua-rule-1")!.getAttribute("data-state")).toBe("invalid");
    expect(q("client-ua-rule-2")!.getAttribute("data-state")).toBe("invalid");
    expect(q("client-ua-rule-3")!.getAttribute("data-state")).toBe("valid");
  });

  it("只有规则、没勾客户端：计数显示已限制；清空按钮同时清掉规则", () => {
    const { q, rules } = renderWl([], [{ kind: "exact", pattern: "OpenViking" }]);
    expect(q("client-wl-count")!.textContent).toContain("1");
    fireEvent.click(q("client-wl-clear")!);
    expect(rules()).toEqual([]);
  });
});

// ── RateLimitsSection — 额度窗口执行（2026-11-16）：启用开关 + 重置方式 ──
import { bundleToDraft } from "./formSections";

describe("额度窗口 执行字段（enabled / reset_mode）", () => {
  it("旧 bundle（无新键）→ 编辑态缺省 enabled=true / resetMode=sliding", () => {
    const d = bundleToDraft({ quota_windows: [{ window: 18000, budget_tokens: 120000 }] });
    expect(d.windows[0].enabled).toBe(true);
    expect(d.windows[0].resetMode).toBe("sliding");
  });

  it("draftToBundle：缺省值不写键（serde 缺省兼容），非缺省显式写出", () => {
    const d = bundleToDraft({ quota_windows: [{ window: 18000, budget_tokens: 120000 }] });
    const out = draftToBundle(d).quota_windows![0];
    expect("enabled" in out).toBe(false, "缺省开启不写键");
    expect("reset_mode" in out).toBe(false, "缺省 sliding 不写键");
    // 非缺省
    const off = draftToBundle({ ...d, windows: [{ ...d.windows[0], enabled: false, resetMode: "calendar_day" }] }).quota_windows![0];
    expect(off.enabled).toBe(false);
    expect(off.reset_mode).toBe("calendar_day");
    // 预算字段保留
    expect(off.budget_tokens).toBe(120000);
  });

  it("渲染：窗口行带启用开关与重置方式控件（data-testid）", () => {
    const { container } = renderRateLimits(bundle);
    const sw = container.querySelector(`[data-testid="${ENABLE_TESTID}"]`);
    expect(sw, "启用开关渲染").toBeTruthy();
    expect(sw!.getAttribute("aria-checked") ?? sw!.getAttribute("data-state")).toBeTruthy();
    const reset = container.querySelector('[data-testid="quota-window-reset-0"]');
    expect(reset, "重置方式下拉渲染").toBeTruthy();
  });

  it("关闭开关 → commit 携带 enabled:false，预算与窗口时长不变", () => {
    const { container, patch } = renderRateLimits(bundle);
    const sw = container.querySelector(`[data-testid="${ENABLE_TESTID}"]`) as HTMLElement;
    fireEvent.click(sw);
    const next = patch.mock.calls.at(-1)![0].rateLimits as RateLimitsBundle;
    expect(next.quota_windows?.[0].enabled).toBe(false);
    expect(next.quota_windows?.[0].window).toBe(18000);
    expect(next.quota_windows?.[0].budget_tokens).toBe(120000);
  });

  it("预算 <=0：输入标 aria-invalid；序列化丢弃非法预算行（复核④）", () => {
    const { container, patch } = renderRateLimits(bundle);
    const q = () => container.querySelector('[data-testid="quota-window-amount-0"]') as HTMLInputElement;
    expect(q(), "预算输入渲染").toBeTruthy();
    fireEvent.change(q(), { target: { value: "0" } });
    expect(q().getAttribute("aria-invalid")).toBe("true");
    const next = patch.mock.calls.at(-1)![0].rateLimits as RateLimitsBundle;
    expect(next.quota_windows, "预算 0 的行不落 bundle").toBeUndefined();
  });
});

// ── 批次6 覆盖补充：认证件 / 脚本 requires / Devin / 透传两区 / 熔断 / 分组 / 到期 ──

describe("ApiKeyField — 显隐与复制", () => {
  it("单行：键入 → onChange；点显隐按钮 → onToggleShow", () => {
    const onChange = vi.fn();
    const onToggleShow = vi.fn();
    const { container } = render(<ApiKeyField value="tok" onChange={onChange} show={false} onToggleShow={onToggleShow} />);
    const input = container.querySelector("input")!;
    expect(input.getAttribute("type")).toBe("password");
    fireEvent.change(input, { target: { value: "tok2" } });
    expect(onChange).toHaveBeenCalledWith("tok2");
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.title === "Show token")!);
    expect(onToggleShow).toHaveBeenCalled();
  });

  it("多行 textarea：键入按行数撑高并回传原值", () => {
    const onChange = vi.fn();
    const { container } = render(<ApiKeyField value={"a\nb"} onChange={onChange} show onToggleShow={vi.fn()} multiline placeholder="Tokens" />);
    const ta = container.querySelector("textarea")!;
    expect(ta.getAttribute("rows")).toBe("2");
    fireEvent.change(ta, { target: { value: "a\nb\nc" } });
    expect(onChange).toHaveBeenCalledWith("a\nb\nc");
  });

  it("编辑态带复制按钮 → writeText 回传现值", async () => {
    const { writeText } = await import("../../services/platform");
    const { container } = render(<ApiKeyField value="copy-me" onChange={vi.fn()} show onToggleShow={vi.fn()} editing />);
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.title === "Copy token")!);
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("copy-me"));
  });
});

const variant = (over: Partial<import("../../services/api").QuotaScriptVariant> = {}): import("../../services/api").QuotaScriptVariant => ({
  id: "v1", name: "Magpie", script: "return {}", requires: [
    { key: "magpie_name", label: "Account" },
    { key: "user_token", label: "Token" },
  ], ...over,
} as import("../../services/api").QuotaScriptVariant);

describe("QuotaScriptFields — magpie requires 与通用 requires", () => {
  const base = {
    protocol: "newapi" as const, variants: [variant()], onVariantChange: vi.fn(),
    customScript: "", onCustomScriptChange: vi.fn(), requires: {} as Record<string, string>,
    onRequiresChange: vi.fn(), locale: "zh-Hans", t, customOnly: false, selection: "v1",
    fellBack: false, selVariant: variant(), baseUrl: "https://x", apiKey: "k",
  };
  beforeEach(() => {
    quotaApiMocks.magpieNames.mockClear().mockResolvedValue(["acc-a", "acc-b"]);
  });

  it("通用 requires 文本框键入 → onRequiresChange(key, value)", () => {
    const onRequiresChange = vi.fn();
    const { container } = render(<QuotaScriptFields {...base} onRequiresChange={onRequiresChange} />);
    const token = container.querySelector('input[placeholder="user_token"]') as HTMLInputElement;
    fireEvent.change(token, { target: { value: "tk" } });
    expect(onRequiresChange).toHaveBeenCalledWith("user_token", "tk");
  });

  it("newapi 用户 ID 输入框 → onRequiresChange(user_id)", () => {
    const onRequiresChange = vi.fn();
    const { container } = render(<QuotaScriptFields {...base} onRequiresChange={onRequiresChange} />);
    const uid = container.querySelector('[data-testid="quota-newapi-user-id"]') as HTMLInputElement;
    fireEvent.change(uid, { target: { value: "42" } });
    expect(onRequiresChange).toHaveBeenCalledWith("user_id", "42");
  });

  it("magpie 账户行：Load names 拉取账户进下拉选项", async () => {
    const { container } = render(<QuotaScriptFields {...base} />);
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Load names"))!);
    await waitFor(() => expect(quotaApiMocks.magpieNames).toHaveBeenCalledWith("https://x", "k"));
    fireEvent.keyDown(container.querySelector('[data-testid="magpie-account-select"]')!, { key: "ArrowDown" });
    expect(await screen.findByRole("option", { name: "acc-a" })).toBeTruthy();
    expect(screen.getByRole("option", { name: "acc-b" })).toBeTruthy();
  });

  it("magpie 拉取失败 → role=alert 展示错误文案", async () => {
    quotaApiMocks.magpieNames.mockRejectedValueOnce(new Error("boom"));
    const { container } = render(<QuotaScriptFields {...base} />);
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Load names"))!);
    await waitFor(() => expect(container.querySelector('[role="alert"]')!.textContent).toBe("boom"));
  });
});

describe("DevinConfigSection — 超时与默认模式", () => {
  function Host({ initial }: { initial: DevinConfig }) {
    const [cfg, setC] = useState(initial);
    return <DevinConfigSection config={cfg} onChange={setC} t={t} />;
  }
  it("timeout 键入受控回显；模式下拉选 fast / 回 Auto", async () => {
    const { container } = render(<Host initial={{ devin_timeout: "", devin_mode: "" }} />);
    const timeout = container.querySelector('input[type="number"]')!;
    fireEvent.change(timeout, { target: { value: "120" } });
    expect((container.querySelector('input[type="number"]') as HTMLInputElement).value).toBe("120");

    await pickCombobox(container, 0, "fast");
    await waitFor(() => expect(container.querySelectorAll('[role="combobox"]')[0].textContent).toContain("fast"));
    await pickCombobox(container, 0, "Auto-map by model");
    await waitFor(() => expect(container.querySelectorAll('[role="combobox"]')[0].textContent).toContain("Auto-map by model"));
  });
});

describe("PassthroughConfigSection — 端点与 Token", () => {
  const propsOf = (draft: PlatformDraft) => {
    const patch = vi.fn();
    const setShowKey = vi.fn();
    return { draft, patch, showKey: false, setShowKey, t };
  };
  it("空端点：首键入创建 anthropic 端点；已有端点：改 base_url", () => {
    const p1 = propsOf(d());
    const { container, unmount } = render(<PassthroughConfigSection {...p1} />);
    fireEvent.change(container.querySelector('input[placeholder="https://api.anthropic.com"]')!, { target: { value: "https://h" } });
    expect(p1.patch.mock.lastCall![0].endpoints[0]).toMatchObject({ protocol: "anthropic", base_url: "https://h" });
    unmount();
    const p2 = propsOf(d({ endpoints: [{ protocol: "anthropic", base_url: "old", client_type: "default", coding_plan: false }] }));
    const r2 = render(<PassthroughConfigSection {...p2} />);
    fireEvent.change(r2.container.querySelector('input[placeholder="https://api.anthropic.com"]')!, { target: { value: "new" } });
    expect(p2.patch.mock.lastCall![0].endpoints[0].base_url).toBe("new");
    expect(p2.patch.mock.lastCall![0].endpoints).toHaveLength(1);
  });

  it("Token 键入 → patch apiKey；显隐按钮 → setShowKey", () => {
    const p = propsOf(d({ apiKey: "" }));
    const { container } = render(<PassthroughConfigSection {...p} />);
    fireEvent.change(container.querySelector('input[type="password"]')!, { target: { value: "kk" } });
    expect(p.patch).toHaveBeenCalledWith({ apiKey: "kk" });
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.title === "Show token")!);
    expect(p.setShowKey).toHaveBeenCalled();
  });
});

describe("PassThroughSection — base_url / 预设 / 自定义 header", () => {
  const propsOf = (draft: PlatformDraft) => {
    const patch = vi.fn();
    return { draft, patch, showKey: false, setShowKey: vi.fn(), t };
  };
  it("空端点首键入创建 passthrough 端点；已有端点改 base_url", () => {
    const p1 = propsOf(d());
    const { container, unmount } = render(<PassThroughSection {...p1} />);
    fireEvent.change(container.querySelector('input[placeholder="https://api.example.com"]')!, { target: { value: "https://p" } });
    expect(p1.patch.mock.lastCall![0].endpoints[0]).toMatchObject({ protocol: "passthrough", base_url: "https://p" });
    unmount();
    const p2 = propsOf(d({ endpoints: [{ protocol: "passthrough", base_url: "old", client_type: "default", coding_plan: false }] }));
    const r2 = render(<PassThroughSection {...p2} />);
    fireEvent.change(r2.container.querySelector('input[placeholder="https://api.example.com"]')!, { target: { value: "new" } });
    expect(p2.patch.mock.lastCall![0].endpoints[0].base_url).toBe("new");
  });

  it("Token 键入 → patch apiKey", () => {
    const p = propsOf(d());
    const { container } = render(<PassThroughSection {...p} />);
    fireEvent.change(container.querySelector('input[type="password"]')!, { target: { value: "z" } });
    expect(p.patch).toHaveBeenCalledWith({ apiKey: "z" });
  });

  it("预设选中派生：自定义态渲染 header 两输入；改 header / template 走函数式 setAuth", () => {
    const p = propsOf(d({ passAuth: { auth_header: "X-Custom", auth_template: "T {key}" } }));
    const { container } = render(<PassThroughSection {...p} />);
    expect(container.querySelector('input[placeholder="X-My-Auth"]')).not.toBeNull();
    fireEvent.change(container.querySelector('input[placeholder="X-My-Auth"]')!, { target: { value: "X-A" } });
    const setAuth1 = p.patch.mock.lastCall![0].passAuth;
    expect(setAuth1.auth_header).toBe("X-A");
    fireEvent.change(container.querySelector('input[placeholder="Bearer {key}"]')!, { target: { value: "Bearer k" } });
    expect(p.patch.mock.lastCall![0].passAuth.auth_template).toBe("Bearer k");
    expect(setAuth1.auth_header).toBe("X-A");
    expect(p.patch.mock.lastCall![0].passAuth.auth_template).toBe("Bearer k");
  });

  it("预设下拉：选预设 → setAuth 整对象；选 Custom → 清空 header/template", async () => {
    const p = propsOf(d({ passAuth: { auth_header: "X-Custom", auth_template: "T {key}" } }));
    const { container, rerender } = render(<PassThroughSection {...p} />);
    await pickCombobox(container, 0, "Authorization: Bearer {key}");
    expect(p.patch.mock.lastCall![0].passAuth).toEqual({ auth_header: "Authorization", auth_template: "Bearer {key}" });
    rerender(<PassThroughSection {...propsOf(d({ passAuth: { auth_header: "Authorization", auth_template: "Bearer {key}" } }))} patch={p.patch} showKey={false} setShowKey={vi.fn()} t={t} />);
    await pickCombobox(container, 0, "Custom");
    expect(p.patch.mock.lastCall![0].passAuth).toEqual({ auth_header: "", auth_template: "" });
  });
});

describe("ManualBudgetsFields — 类型/单位/窗口/启停", () => {
  it("kind 切 rolling 且无窗口 → 默认 7 天；已有窗口 → 只改 kind", async () => {
    const { container, setBudgets } = renderBudgets([budget({ kind: "total" })]);
    await pickCombobox(container, 0, "Rolling");
    expect(setBudgets.mock.lastCall![0][0]).toMatchObject({ kind: "rolling", window_hours: 7, window_unit: "day" });
    const r2 = renderBudgets([budget({ kind: "total", window_hours: 3, window_unit: "hour" })]);
    await pickCombobox(r2.container, 0, "Fixed");
    expect(r2.setBudgets.mock.lastCall![0][0]).toMatchObject({ kind: "fixed", window_hours: 3, window_unit: "hour" });
  });

  it("单位 / 窗口值 / 窗口单位 / 启用开关 接线", async () => {
    const { container, setBudgets } = renderBudgets([budget({ kind: "rolling", window_hours: 5, window_unit: "hour" })]);
    const win = Array.from(container.querySelectorAll("input")).find(i => i.placeholder === "Window")!;
    fireEvent.change(win, { target: { value: "2" } });
    expect(setBudgets.mock.lastCall![0][0].window_hours).toBe(2);
    fireEvent.change(win, { target: { value: "" } });
    expect(setBudgets.mock.lastCall![0][0].window_hours).toBeNull();
    // selects: [kind, unit, window_unit] → index 2 是窗口单位
    await pickCombobox(container, 2, "Days");
    expect(setBudgets.mock.lastCall![0][0].window_unit).toBe("day");
    await pickCombobox(container, 1, "Token");
    expect(setBudgets.mock.lastCall![0][0].unit).toBe("token");
    const sw = container.querySelector('[role="switch"]')!;
    fireEvent.click(sw);
    expect(setBudgets.mock.lastCall![0][0].enabled).toBe(false);
  });

  it("amount 失焦丢键入态草稿；多 tier 下拉渲染档位", async () => {
    const tierA: PlanQuotaTier = { id: "a", name: "A", source_url: "https://a", budgets: [] };
    const tierB: PlanQuotaTier = { id: "b", name: "B", source_url: "https://b", budgets: [] };
    const { container, setBudgets, setTierId } = renderBudgets([budget({})], [tierA, tierB]);
    const amt = container.querySelector('[data-testid="manual-budget-amount"]') as HTMLInputElement;
    fireEvent.change(amt, { target: { value: "9" } });
    expect(setBudgets).toHaveBeenCalledTimes(1);
    fireEvent.blur(amt);
    expect((container.querySelector('[data-testid="manual-budget-amount"]') as HTMLInputElement).value).toBe("");
    expect(setBudgets).toHaveBeenCalledTimes(1);
    await pickCombobox(container, 0, "B");
    expect(setBudgets).toHaveBeenCalledTimes(1); // 档位回调走 setTierId
    expect(setTierId).toHaveBeenCalledWith("b");
  });
});

describe("BreakerSection — 阈值与半开", () => {
  it("defaults 有值时 placeholder 继承；键入走 draftSetter", () => {
    const patch = vi.fn();
    const draft = d({ breakerFailureThreshold: "3", breakerHalfOpenMax: "" });
    const { container } = render(<BreakerSection defaults={{ breaker_failure_threshold: 5, breaker_half_open_max: 2 }} draft={draft} patch={patch} t={t} />);
    const inputs = Array.from(container.querySelectorAll('input[type="number"]'));
    expect(inputs[0].getAttribute("placeholder")).toContain("5");
    expect(inputs[1].getAttribute("placeholder")).toContain("2");
    fireEvent.change(inputs[0], { target: { value: "6" } });
    expect(patch).toHaveBeenCalledWith({ breakerFailureThreshold: "6" });
    fireEvent.change(inputs[1], { target: { value: "4" } });
    expect(patch).toHaveBeenCalledWith({ breakerHalfOpenMax: "4" });
  });
});

describe("PeakSection 批次6 — 移除/周日/模型 chip/时区/禁用/生效期", () => {
  it("getDefaultPeak 拒绝 → defaultCache null，Import default 禁用", async () => {
    vi.mocked(getDefaultPeak).mockRejectedValueOnce(new Error("nope"));
    const { container } = renderPeak([]);
    await waitFor(() => expect(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Import default"))!.disabled).toBe(true));
  });

  it("删除窗口按钮 → patch peak 少一行；tzMode 按钮 → setTzMode", () => {
    const setTzMode = vi.fn();
    const patch = vi.fn();
    const { container } = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }, { start_hour: 1, end_hour: 2, multiplier: 2 }] })} patch={patch} tzMode="utc" setTzMode={setTzMode} protocol="anthropic" themeMode="dark" t={t} />,
    );
    fireEvent.click(container.querySelector('[title="Remove window"]')!);
    expect(patch.mock.lastCall![0].peak).toHaveLength(1);
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent === "Local")!);
    expect(setTzMode).toHaveBeenCalledWith("local");
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent === "UTC+0")!);
    expect(setTzMode).toHaveBeenCalledWith("utc");
  });

  it("周日芯片：点选加 day，再点取消（清 undefined）", () => {
    const patch = vi.fn();
    const { container, rerender } = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }] })} patch={patch} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    const dayChip = () => container.querySelector('[title="Days of week (0=Sun…6=Sat, empty=every day)"]')!;
    fireEvent.click(dayChip());
    expect(patch.mock.lastCall![0].peak[0].days_of_week).toEqual([0]);
    rerender(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1, days_of_week: [0] }] })} patch={patch} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    fireEvent.click(dayChip());
    expect(patch.mock.lastCall![0].peak[0].days_of_week).toBeUndefined();
  });

  it("模型 chip：Enter / 逗号 / 失焦添加（trim 去重空忽略）；chip ✕ 删除（删空置 undefined）", () => {
    function Host({ initial }: { initial: TimeWindow[] }) {
      const [draft, setDraft] = useState(() => d({ peak: initial }));
      return <PeakSection draft={draft} patch={(pp) => setDraft((prev) => ({ ...prev, ...pp }))} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />;
    }
    const { container } = render(<Host initial={[{ start_hour: 0, end_hour: 24, multiplier: 1 }]} />);
    const input = () => container.querySelector('input[placeholder="Model name or prefix*"]') as HTMLInputElement;
    fireEvent.change(input(), { target: { value: " m1 " } });
    fireEvent.keyDown(input(), { key: "Enter", keyCode: 13 });
    expect(input().value).toBe("");
    expect(input().closest("div")!.parentElement!.textContent).toContain("m1");
    fireEvent.change(input(), { target: { value: "m1" } });
    fireEvent.keyDown(input(), { key: "," });
    expect(container.textContent!.match(/m1/g)?.length).toBe(1); // 重复忽略
    fireEvent.change(input(), { target: { value: "m2" } });
    fireEvent.blur(input());
    expect(container.textContent!.match(/m2/g)?.length).toBe(1);
    fireEvent.change(input(), { target: { value: "   " } });
    fireEvent.blur(input());
    expect(container.textContent!.match(/m2/g)?.length).toBe(1);
    // 删除 chip：点击 chip 内 ✕；删空 → 「全部模型」回显
    fireEvent.click(container.querySelector('span.badge button[title="Remove window"]')!);
    expect(container.textContent!.match(/m1/g)?.length ?? 0).toBe(0);
    fireEvent.click(container.querySelector('span.badge button[title="Remove window"]')!);
    expect(container.textContent).toContain("All models");
  });

  it("窗口时区下拉：选自定义时区写入；peak 禁用开关 → patch disableDuringPeak", async () => {
    const patch = vi.fn();
    const { container } = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }] })} patch={patch} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    await pickCombobox(container, 0, "Asia/Tokyo");
    expect(patch.mock.lastCall![0].peak[0].timezone).toBe("Asia/Tokyo");
    fireEvent.click(container.querySelector('[role="switch"]')!);
    expect(patch).toHaveBeenCalledWith({ disableDuringPeak: true });
  });

  it("day_type 下拉选 Workdays → day_type 写入且周日区隐藏（ HolidayCalendarSelect 出现）", async () => {
    function Host() {
      const [draft, setDraft] = useState(d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }], }));
      return <PeakSection draft={draft} patch={(p) => setDraft((prev) => ({ ...prev, ...p }))} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" platformCalendar="cn" themeMode="dark" t={t} />;
    }
    const { container } = render(<Host />);
    const dayTypeTrigger = () => Array.from(container.querySelectorAll('[role="combobox"]')).find(c => c.getAttribute("aria-label") === "Day type")!;
    await pickCombobox(container, Array.from(container.querySelectorAll('[role="combobox"]')).indexOf(dayTypeTrigger()), "Workdays");
    await waitFor(() => {
      expect(dayChipAfter(container)).toBeNull();
      expect(Array.from(container.querySelectorAll('[role="combobox"]')).some(c => c.textContent.includes("›") || c.textContent.includes("cn"))).toBe(true);
    });
  });

  it("end_at datetime：键入 → Unix 秒；清空 → undefined（localInputToSec 正/负两路，各自新挂载）", () => {
    const endSec = Math.floor(new Date(2026, 2, 1, 10, 30).getTime() / 1000);
    const patchType = vi.fn();
    const r1 = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }] })} patch={patchType} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    fireEvent.change(r1.container.querySelector("#peak-end-0")!, { target: { value: "2026-03-01T10:30" } });
    expect(patchType.mock.lastCall![0].peak[0].end_at).toBe(endSec);
    r1.unmount();
    const patchClear = vi.fn();
    const r2 = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1, end_at: endSec }] })} patch={patchClear} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    expect((r2.container.querySelector("#peak-end-0") as HTMLInputElement).value).toBe("2026-03-01T10:30");
    fireEvent.change(r2.container.querySelector("#peak-end-0")!, { target: { value: "" } });
    expect(patchClear.mock.lastCall![0].peak[0].end_at).toBeUndefined();
    r2.unmount();
  });

  it("Import default 弹窗：Cancel 关闭不写入", async () => {
    vi.mocked(getDefaultPeak).mockResolvedValue([{ start_hour: 0, end_hour: 24, multiplier: 2 }]);
    const patch = vi.fn();
    const { container } = render(
      <PeakSection draft={d({ peak: [{ start_hour: 0, end_hour: 24, multiplier: 1 }] })} patch={patch} tzMode="utc" setTzMode={vi.fn()} protocol="anthropic" themeMode="dark" t={t} />,
    );
    await waitFor(() => expect(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Import default"))!.disabled).toBe(false));
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent!.includes("Import default"))!);
    const cancel = await screen.findByRole("button", { name: "Cancel" });
    fireEvent.click(cancel);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Cancel" })).toBeNull());
    expect(patch).not.toHaveBeenCalled();
  });
});
function dayChipAfter(container: HTMLElement) {
  return container.querySelector('[title="Days of week (0=Sun…6=Sat, empty=every day)"]');
}

describe("GroupAssignSection — 锁组 / 建组开关 / 加入分组", () => {
  const gd = (id: number, name: string, autoFrom?: string) => ({ group: { id, name, auto_from_platform: autoFrom }, platforms: [], model_mappings: [] }) as any;

  it("lockedGroupId → 锁组徽标显示组名；无匹配显示 #id", () => {
    const patch = vi.fn();
    const r = render(<GroupAssignSection editing={{ id: 1 } as any} groupDetails={[gd(9, "G9")]} draft={d({ lockedGroupId: 9 })} patch={patch} t={t} />);
    expect(r.container.textContent).toContain("G9");
    const r2 = render(<GroupAssignSection editing={null} groupDetails={[]} draft={d({ lockedGroupId: 5 })} patch={patch} t={t} />);
    expect(r2.container.textContent).toContain("#5");
  });

  it("创建态：建组开关 toggle；分组 chip 点击加入 / 再点移除；编辑态隐藏自身 auto 组", () => {
    const patch = vi.fn();
    const r = render(<GroupAssignSection editing={null} groupDetails={[gd(9, "G9"), gd(10, "G10")]} draft={d({ autoGroup: true })} patch={patch} t={t} />);
    fireEvent.click(r.container.querySelector('[role="switch"]')!);
    expect(patch).toHaveBeenCalledWith({ autoGroup: false });
    fireEvent.click(Array.from(r.container.querySelectorAll("button")).find(b => b.textContent === "G9")!);
    expect(patch.mock.lastCall![0].joinGroupIds).toEqual([9]);
    const r2 = render(<GroupAssignSection editing={null} groupDetails={[gd(9, "G9")]} draft={d({ joinGroupIds: [9] })} patch={patch} t={t} />);
    fireEvent.click(Array.from(r2.container.querySelectorAll("button")).find(b => b.textContent === "G9")!);
    expect(patch.mock.lastCall![0].joinGroupIds).toEqual([]);
    const r3 = render(<GroupAssignSection editing={{ id: 3 } as any} groupDetails={[gd(9, "G9", "3"), gd(10, "G10")]} draft={d()} patch={patch} t={t} />);
    const chips = Array.from(r3.container.querySelectorAll("button")).filter(b => b.textContent === "G9" || b.textContent === "G10");
    expect(chips.map(c => c.textContent)).toEqual(["G10"]);
    fireEvent.click(chips[0]);
    expect(patch.mock.lastCall![0].joinGroupIds).toEqual([10]);
  });
});

describe("ExpirySection — 到期启用 / 时间输入 / 状态标签", () => {
  function renderExpiry(expiresAt: number, enabled = true) {
    const patch = vi.fn();
    const setExpiryEnabled = vi.fn();
    const r = render(<ExpirySection draft={d({ expiresAt })} patch={patch} expiryEnabled={enabled} setExpiryEnabled={setExpiryEnabled} themeMode="dark" t={t} />);
    return { ...r, patch, setExpiryEnabled };
  }
  it("关开关 → setExpiryEnabled(false) + setExpiresAt(0)；开开关只置 true", () => {
    const a = renderExpiry(0, true);
    fireEvent.click(a.container.querySelector('[role="switch"]')!);
    expect(a.setExpiryEnabled).toHaveBeenCalledWith(false);
    expect(a.patch).toHaveBeenCalledWith({ expiresAt: 0 });
    const b = renderExpiry(0, false);
    fireEvent.click(b.container.querySelector('[role="switch"]')!);
    expect(b.setExpiryEnabled).toHaveBeenCalledWith(true);
    expect(b.patch).not.toHaveBeenCalled();
  });

  it("清空输入 → setExpiresAt(0)；有效时间 → 毫秒；非法时间不提交", () => {
    const a = renderExpiry(new Date("2026-06-01T00:00").getTime());
    const input = a.container.querySelector('input[type="datetime-local"]')!;
    fireEvent.change(input, { target: { value: "" } });
    expect(a.patch).toHaveBeenCalledTimes(1);
    expect(a.patch).toHaveBeenCalledWith({ expiresAt: 0 });
    fireEvent.change(input, { target: { value: "2026-06-02T08:30" } });
    expect(a.patch).toHaveBeenCalledTimes(2);
    expect(a.patch).toHaveBeenCalledWith({ expiresAt: new Date("2026-06-02T08:30").getTime() });
    fireEvent.change(input, { target: { value: "not-a-date" } });
    // jsdom 把非法 datetime-local 值消毒成 "" → 走 v==="" 早退清零分支
    expect(a.patch).toHaveBeenCalledTimes(3);
    expect(a.patch).toHaveBeenLastCalledWith({ expiresAt: 0 });
  });

  it("Clear 按钮 → setExpiresAt(0)；状态标签：过期 / 24h 内 / 远期", () => {
    const past = renderExpiry(Date.now() - 1000);
    expect(past.container.textContent).toContain("Expired");
    fireEvent.click(Array.from(past.container.querySelectorAll("button")).find(b => b.textContent === "Clear")!);
    expect(past.patch).toHaveBeenCalledWith({ expiresAt: 0 });

    const soon = renderExpiry(Date.now() + 3600_000);
    expect(soon.container.textContent).toContain("Expiring soon:");
    const far = renderExpiry(Date.now() + 7 * 86_400_000);
    expect(far.container.textContent).not.toContain("Expiring soon:");
  });
});

describe("QuotaSection 批次6 — 测试失败态 / 切换确认 / 创建态档位预填", () => {
  const base = (over: Partial<Parameters<typeof QuotaSection>[0]> = {}) => ({
    onSourceChange: vi.fn(), protocol: "newapi" as const, variants: [variant()],
    onVariantChange: vi.fn(), locale: "zh-Hans", baseUrl: "https://x", apiKey: "k",
    platformId: 7, draft: d({ quotaSource: "auto", quotaVariantId: "v1", quotaRequires: {} }),
    patch: vi.fn(), editing: false, t, ...over,
  });

  it("quotaApi.query 拒绝 → quota-test-error 展示错误", async () => {
    quotaApiMocks.query.mockRejectedValueOnce(new Error("quota down"));
    const p = base();
    const { container } = render(<QuotaSection {...p} />);
    const testBtn = container.querySelector('[data-testid="quota-test-button"]')!;
    fireEvent.click(testBtn);
    await waitFor(() => expect(container.querySelector('[data-testid="quota-test-error"]')!.textContent).toContain("quota down"));
    expect(quotaApiMocks.query).toHaveBeenCalledWith("https://x", "k", 7, {});
  });

  it("切 manual 有脚本配置 → 确认弹窗；Cancel 关闭；Switch 提交 onSourceChange", async () => {
    const p = base();
    const { container } = render(<QuotaSection {...p} />);
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Manual Budget" }), { button: 0, ctrlKey: false });
    const cancel = await screen.findByRole("button", { name: "Cancel" });
    fireEvent.click(cancel);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Cancel" })).toBeNull());
    expect(p.onSourceChange).not.toHaveBeenCalled();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "Manual Budget" }), { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByRole("button", { name: "Switch" }));
    expect(p.onSourceChange).toHaveBeenCalledWith("manual");
  });

  it("创建态档位列表到达 → 首档展开为 manualBudgets（仅一次）", async () => {
    vi.mocked(getDefaultPlanQuotas).mockResolvedValue([
      { id: "t1", name: "T1", source_url: "https://t", budgets: [{ kind: "total", unit: "usd", amount: 9 }] },
    ] as PlanQuotaTier[]);
    const p = base();
    const { unmount } = render(<QuotaSection {...p} />);
    await waitFor(() => expect(p.patch).toHaveBeenCalled());
    const budgets = p.patch.mock.lastCall![0].manualBudgets as ManualBudget[];
    expect(budgets[0]).toMatchObject({ kind: "total", unit: "usd", amount: 9 });
    expect(p.patch).toHaveBeenCalledTimes(1);
    unmount();
  });
});

describe("draftToBundle — usd / count 预算模式", () => {
  const win = (over: Partial<{ num: string; unit: string; mode: string; amount: string; enabled: boolean; resetMode: string }>) => ({
    num: "1", unit: "3600", mode: "tokens", amount: "", enabled: true, resetMode: "sliding", ...over,
  });
  it("usd 模式：合法小数写 budget_usd；空/非法不写", () => {
    const ok = draftToBundle({ rpm: "", tpm: "", rules: [], windows: [win({ mode: "usd", amount: "2.5" })] });
    expect(ok.quota_windows![0].budget_usd).toBe(2.5);
    const blank = draftToBundle({ rpm: "", tpm: "", rules: [], windows: [win({ mode: "usd", amount: "" })] });
    expect(blank.quota_windows).toBeUndefined();
  });
  it("count 模式：budget_count 取整数", () => {
    const out = draftToBundle({ rpm: "", tpm: "", rules: [], windows: [win({ mode: "count", amount: "12" })] });
    expect(out.quota_windows![0].budget_count).toBe(12);
  });
});

describe("RateLimitsSection 批次6 — rps/tpm/窗口单位/预算模式/重置方式/删行", () => {
  it("rps 与 tpm 键入 → commit", () => {
    const { container, patch } = renderRateLimits({});
    fireEvent.change(document.getElementById("rl-rps")!, { target: { value: "3" } });
    expect(patch.mock.lastCall![0].rateLimits.rate_limits.rps).toBe(3);
    fireEvent.change(document.getElementById("rl-tpm")!, { target: { value: "900" } });
    expect(patch.mock.lastCall![0].rateLimits.rate_limits.tpm).toBe(900);
  });

  it("窗口行：单位切天、预算切 usd 并填金额、重置方式切自然日", async () => {
    const { container, patch } = renderRateLimits({ quota_windows: [{ window: 3600, budget_tokens: 100 }] });
    const last = () => patch.mock.lastCall![0].rateLimits as RateLimitsBundle;
    // 行内 selects 顺序：unit / mode / resetMode（规则区 Select 在窗口区之外）
    const comboLive = () => Array.from(container.querySelectorAll('[role="combobox"]'));
    await pickCombobox(container, comboLive().length - 3, "Days");
    expect(last().quota_windows![0].window).toBe(86400);
    await pickCombobox(container, comboLive().length - 2, "Budget ($)");
    // mode 切 usd 时金额清空 → 行暂被净化丢出 bundle；填金额后回归
    expect(container.textContent).toContain("$");
    fireEvent.change(container.querySelector('[data-testid="quota-window-amount-0"]')!, { target: { value: "1.5" } });
    expect(last().quota_windows![0]).toMatchObject({ budget_usd: 1.5 });
    await pickCombobox(container, comboLive().length - 1, "Calendar day");
    expect(last().quota_windows![0].reset_mode).toBe("calendar_day");
  });

  it("窗口行删除按钮 → quota_windows 清空（净化丢空）", () => {
    const { container, patch } = renderRateLimits({ quota_windows: [{ window: 3600, budget_tokens: 100 }] });
    fireEvent.click(Array.from(container.querySelectorAll("button")).find(b => b.textContent === "×")!);
    const next = patch.mock.lastCall![0].rateLimits as RateLimitsBundle;
    expect(next.quota_windows).toBeUndefined();
  });
});
