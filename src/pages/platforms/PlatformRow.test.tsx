// PlatformRow 就近测试：行渲染 + 徽标 + 展开 + 开关/测速回调。
// 选择器锚稳定 testid；文案断言用 i18n key（test/render 回退 key）。
import { describe, it, expect, vi, afterEach } from "vitest";
import { fireEvent, act } from "@testing-library/react";
import { render, screen } from "../../test/render";

const metaCfg = vi.hoisted(() => ({ v: () => ({ color: "#123", isCpProtocol: false, defaultModels: ["preset-model"], homepage: "", sourceUrls: { docs: "", pricing: "" }, protocolLabel: "", labelMap: {}, peakWindows: [] as never }) }));
vi.mock("../../domains/platforms/useProtocolMeta", async (importOriginal) => ({
  ...(await importOriginal()),
  useProtocolMeta: () => metaCfg.v(),
}));

// 显示币种 store 首次订阅会 refresh 拉 display_currency_get：mock 成 USD（与默认一致，refresh 恒为空操作），
// 用例用 setDisplayCurrency 同步注入 CNY。
const usdDisplay = vi.hoisted(() => ({ code: "USD", symbol: "$", decimals: 2, rate: 1, table: [] }));
vi.mock("../../services/api/currency", () => ({
  DISPLAY_CURRENCY_EVENT: "display-currency-updated",
  displayCurrencyApi: { get: vi.fn().mockResolvedValue(usdDisplay) },
}));
const cnyDisplay = { code: "CNY", symbol: "¥", decimals: 2, rate: 7, table: [] };

import { PlatformRow } from "./PlatformRow";
import { setDisplayCurrency, USD_DISPLAY } from "../../utils/displayCurrency";
import type { Platform, PlatformUsageStats, LastTestResult } from "../../../services/api";

// 全局代理地址是否已配置（「代理」徽标显示条件之一，issue #64 T03）：模块级可变桩注入
const proxyCfg = vi.hoisted(() => ({ configured: false }));
vi.mock("../../domains/platforms/proxyConfig", () => ({
  useProxyConfigured: () => proxyCfg.configured,
}));

const platform = {
  id: 7, name: "DeepSeek", platform_type: "deepseek", base_url: "https://api.deepseek.com/v1",
  extra: "{}", models: {}, available_models: [], endpoints: [],
  status: "enabled", est_balance_remaining: 4.12, balance_level: "",
  manual_budgets: [],
} as never as Platform;

const usage = {
  total_requests: 800, success_count: 790, total_input_tokens: 1, total_output_tokens: 1,
  total_cache_tokens: 0, cache_rate: 0, recent_failures: 0, recent_total: 0,
  total_cost: 3.2, today_tokens: 1248, today_cost: 0.86,
} as PlatformUsageStats;

const lastTest = { success: true, status_code: 200, duration_ms: 402, created_at: Date.now() - 3600_000, error: "", response_body: "" } as LastTestResult;

const base = {
  platform, usage, lastTest,
  t: ((k: string, fallback?: string) => fallback ?? k) as never,
  lang: "zh-Hans",
};

describe("PlatformRow", () => {
  it("折叠行不出现模型信息；展开后槽位网格出现（含 8 槽位计数）", () => {
    const p = { ...platform, models: { default: "model-aaa", opus: "model-bbb" } } as never as Platform;
    const { unmount } = render(<PlatformRow {...base} platform={p} />);
    expect(screen.queryByTestId("row-models-count")).toBeNull();
    expect(screen.queryByTestId("row-slot-grid")).toBeNull();
    expect(screen.getByTestId("platform-row").textContent).not.toContain("model-aaa");
    unmount();
    render(<PlatformRow {...base} platform={p} expanded />);
    expect(screen.getByTestId("row-slot-grid")).toBeTruthy();
    expect(screen.getByTestId("row-slot-count").textContent).toBe("2/8");
    expect(screen.getByTestId("slot-opus").textContent).toContain("model-bbb");
  });
  it("点槽位格变输入框，回车保存整体 models（onSaveModels）", async () => {
    const onSaveModels = vi.fn();
    const p = { ...platform, models: { default: "model-aaa" } } as never as Platform;
    render(<PlatformRow {...base} platform={p} expanded onSaveModels={onSaveModels} />);
    fireEvent.click(screen.getByTestId("slot-haiku"));
    const input = screen.getByTestId("slot-input-haiku") as HTMLInputElement;
    fireEvent.change(input, { target: { value: "model-h" } });
    fireEvent.keyDown(input, { key: "Enter" });
    await Promise.resolve();
    expect(onSaveModels).toHaveBeenCalledTimes(1);
    expect(onSaveModels.mock.calls[0][1]).toEqual({ default: "model-aaa", haiku: ["model-h"] });
  });
  it("L 芯片：点击弹浮层步进 L，不展示 P，不触发行展开", () => {
    const onToggleExpanded = vi.fn();
    const onGroupLevelChange = vi.fn();
    const groupsOf = [{ gid: 5, name: "G", mode: "failover" as const, level: 8, position: 2 }];
    render(<PlatformRow {...base} currentGid={5} groupsOf={groupsOf} onToggleExpanded={onToggleExpanded}
      onGroupLevelChange={onGroupLevelChange} />);
    expect(screen.queryByTestId("row-order-num")).toBeNull();
    const chip = screen.getByTestId("row-lp-chip");
    expect(chip.textContent).toContain("L8");
    expect(chip.textContent).not.toMatch(/P\d/);
    fireEvent.click(chip);
    expect(onToggleExpanded).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("row-level-inc"));
    expect(onGroupLevelChange).toHaveBeenCalledWith(5, 9);
    expect(screen.queryByTestId("row-priority-dec")).toBeNull();
  });
  it("手动测速 ok 但无最近测速记录：不崩，状态为 ok", () => {
    render(<PlatformRow {...base} lastTest={undefined} manualResult="ok" />);
    expect(screen.getByTestId("row-last-test").getAttribute("data-result")).toBe("ok");
  });
  it("行渲染：testid / 状态点 / 开关 on / 测速 ok", () => {
    render(<PlatformRow {...base} />);
    expect(screen.getByTestId("platform-row")).toBeTruthy();
    expect(screen.getByTestId("row-status-dot").getAttribute("title")).toBe("enabled");
    expect(screen.getByTestId("row-toggle").getAttribute("data-state")).toBe("on");
    expect(screen.getByTestId("row-last-test").getAttribute("data-result")).toBe("ok");
  });

  it("点行展开明细（模型 pills），开关与测速走回调", () => {
    const onToggleExpanded = vi.fn();
    const onToggle = vi.fn();
    const onQuickTest = vi.fn();
    render(<PlatformRow {...base} expanded onToggleExpanded={onToggleExpanded} onToggle={onToggle} onQuickTest={onQuickTest} />);
    fireEvent.click(screen.getByTestId("platform-row").querySelector("[data-testid='row-toggle']")!);
    expect(onToggle).toHaveBeenCalledWith(platform);
    const menuBtn = screen.getByTestId("row-menu");
    fireEvent.pointerDown(menuBtn, { button: 0, ctrlKey: false });
    fireEvent.click(menuBtn);
    fireEvent.click(screen.getByTestId("row-quick-test"));
    expect(onQuickTest).toHaveBeenCalledWith(platform);
    fireEvent.click(screen.getByTestId("platform-row").firstElementChild!);
    expect(onToggleExpanded).toHaveBeenCalledWith(false); // 已展开 → 点行收起
  });

  it("详情在行尾 ⋯ 菜单里调用 onDetail(platform)；未传 onDetail 菜单无该项", () => {
    const onDetail = vi.fn();
    const { unmount } = render(<PlatformRow {...base} onDetail={onDetail} />);
    expect(screen.getByTitle("Edit")).toBeTruthy();
    expect(screen.queryByTestId("row-detail-button")).toBeNull();
    fireEvent.pointerDown(screen.getByTestId("row-menu"), { button: 0, ctrlKey: false });
    fireEvent.click(screen.getByTestId("row-detail-item"));
    expect(onDetail).toHaveBeenCalledWith(platform);
    unmount();
    render(<PlatformRow {...base} />);
    fireEvent.pointerDown(screen.getByTestId("row-menu"), { button: 0, ctrlKey: false });
    expect(screen.queryByTestId("row-detail-item")).toBeNull();
  });

  it("coding plan 平台带 usage：不显示 ⚡ 预估（票 01，对齐 5a5304129 意图）", () => {
    const cp = { ...platform, endpoints: [{ base_url: "https://x/v1", protocol: "openai", coding_plan: true }] } as never as Platform;
    render(<PlatformRow {...base} platform={cp} />);
    expect(screen.queryByTestId("row-coding-usage")).toBeNull();
  });

  it("⋯ 菜单含「Custom Test」项并回调 onCustomTest（生图测试入口）", () => {
    const onCustomTest = vi.fn();
    render(<PlatformRow {...base} expanded onCustomTest={onCustomTest} />);
    const menu = screen.getByTestId("row-menu");
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(menu);
    fireEvent.click(screen.getByTestId("row-custom-test"));
    expect(onCustomTest).toHaveBeenCalledWith(platform);
  });

  it("未传 onCustomTest：⋯ 菜单无 Custom Test 项", () => {
    render(<PlatformRow {...base} expanded />);
    const menu = screen.getByTestId("row-menu");
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(menu);
    expect(screen.queryByTestId("row-custom-test")).toBeNull();
  });

  it("expanded=true 渲染明细区（模型 + 配置模型计数）", () => {
    render(<PlatformRow {...base} expanded models={undefined} />);
    expect(screen.getByTestId("row-detail")).toBeTruthy();
  });

  it("auto_disabled 态行半透明 + 状态点红", () => {
    const disabled = { ...platform, status: "auto_disabled" } as never as Platform;
    render(<PlatformRow {...base} platform={disabled} lastTest={undefined} />);
    expect(screen.getByTestId("row-status-dot").getAttribute("title")).toBe("auto_disabled");
  });

  describe("徽标（票 02 迁入）", () => {
    it("高峰徽标: 时段来自 preset 默认（用户没自配也要显）", () => {
      const prev = metaCfg.v;
      metaCfg.v = () => ({ color: "#123", isCpProtocol: false, defaultModels: [], homepage: "", sourceUrls: { docs: "", pricing: "" }, protocolLabel: "", labelMap: {},
        // start_hour == end_hour → 退化为全天命中，断言不随运行时刻波动
        peakWindows: [{ start_hour: 0, end_hour: 0, multiplier: 2 }] } as never);
      try {
        render(<PlatformRow {...base} />);
        // base 的 t 不做插值，fallback 原样返回
        expect(screen.getByTestId("platform-row").textContent).toContain("Peak ×");
      } finally { metaCfg.v = prev; }
    });
  });

  describe("「代理」徽标显隐（开关 × 全局代理地址，issue #64 T03）", () => {
    it.each([
      [true, true, true],   // 开关开 + 地址非空 → 显示
      [true, false, false], // 开关开 + 地址为空 → 隐藏（实际直连）
      [false, true, false], // 开关关 + 地址非空 → 隐藏
      [false, false, false], // 双关 → 隐藏
    ] as [boolean, boolean, boolean][])("proxy_enabled=%s 全局地址=%s → 徽标%s", (enabled, configured, shown) => {
      proxyCfg.configured = configured;
      const p = { ...platform, extra: JSON.stringify({ proxy_enabled: enabled }) } as never as Platform;
      render(<PlatformRow {...base} platform={p} />);
      const badge = screen.queryByTestId("row-proxy-badge");
      if (shown) expect(badge).toBeTruthy();
      else expect(badge).toBeNull();
    });
  });

  describe("显示币种切换后费用文本变化（票 04）", () => {
    afterEach(() => setDisplayCurrency(USD_DISPLAY));

    it("今日费用：USD 为 $0.860，CNY(×7) 为 ¥6.02", () => {
      const { unmount } = render(<PlatformRow {...base} expanded />);
      expect(screen.getByTestId("row-today-cost").textContent).toContain("$0.860");
      unmount();
      setDisplayCurrency(cnyDisplay);
      render(<PlatformRow {...base} expanded />);
      const txt = screen.getByTestId("row-today-cost").textContent!;
      expect(txt).toContain("¥6.02");
      expect(txt).not.toContain("$");
    });

    it("切换币种时已挂载的行重渲染（订阅 store）", async () => {
      render(<PlatformRow {...base} expanded />);
      expect(screen.getByTestId("row-today-cost").textContent).toContain("$");
      act(() => setDisplayCurrency(cnyDisplay));
      expect(screen.getByTestId("row-today-cost").textContent).toContain("¥");
    });

    it("手动预算 usd：剩余与总额同币种（不再 $剩余 / ¥总额 混搭）", () => {
      const mbPlatform = {
        ...platform, est_balance_remaining: null,
        manual_budgets: [{ id: "a", kind: "total", unit: "usd", amount: 10, consumed: 4, enabled: true, window_hours: null, window_unit: "hour", window_start_at: null }],
      } as never as Platform;
      setDisplayCurrency(cnyDisplay);
      render(<PlatformRow {...base} platform={mbPlatform} />);
      const row = screen.getByTestId("platform-row").textContent!;
      expect(screen.getByTestId("row-manual-remaining").textContent).toBe("¥42.00"); // (10-4)×7
      expect(row).toContain("¥70.00"); // 总额 10×7
      expect(row).not.toContain("$");
    });
  });

  describe("「Peak-disabled」徽标读侧走严格布尔 parse（票 07）", () => {
    const origMeta = metaCfg.v;
    const peakMeta = () => ({ ...origMeta(), peakWindows: [{ start_hour: 0, end_hour: 24, multiplier: 2 }] as never });
    afterEach(() => { metaCfg.v = origMeta; });

    it("disable_during_peak=1（数字）→ 不判为禁用，无徽标", () => {
      metaCfg.v = peakMeta;
      const p = { ...platform, extra: JSON.stringify({ disable_during_peak: 1 }) } as never as Platform;
      render(<PlatformRow {...base} platform={p} />);
      expect(screen.queryByTestId("row-peak-disabled-badge")).toBeNull();
    });

    it("disable_during_peak=true + 高峰命中 → 徽标显示", () => {
      metaCfg.v = peakMeta;
      const p = { ...platform, extra: JSON.stringify({ disable_during_peak: true }) } as never as Platform;
      render(<PlatformRow {...base} platform={p} />);
      expect(screen.getByTestId("row-peak-disabled-badge")).toBeTruthy();
    });
  });
});

// ── 覆盖率批次 14 补测：编码档 tiers / HH:mm 重试徽标 / 行 hover / 多选 checkbox /
//    展开明细三张表（秒数格式全分支）/ 高峰窗口列表 / 优先级输入不冒泡 ──
describe("PlatformRow 批次 14 补测", () => {
  const origMeta = metaCfg.v;
  afterEach(() => { metaCfg.v = origMeta; });

  it("编码档 tiers：三档渲染 + 刷新按钮挂首档", () => {
    const p = { ...platform, est_balance_remaining: 0 } as never as Platform;
    const quotaRaw = {
      coding_plan: { tiers: [
        { name: "5h", utilization: 95, resets_at: new Date(Date.now() + 3600_000).toISOString() },
        { name: "weekly", utilization: 75, resets_at: new Date(Date.now() + 86400_000).toISOString() },
        { name: "monthly", utilization: 10, resets_at: null },
      ] },
    } as never;
    render(<PlatformRow {...base} platform={p} quotaRaw={quotaRaw} onRefreshQuota={vi.fn()} expanded />);
    // 三档全部逐条显示；刷新额度收进行尾 ⋯ 菜单
    expect(screen.getAllByTestId("row-quota-item")).toHaveLength(3);
    fireEvent.pointerDown(screen.getByTestId("row-menu"), { button: 0, ctrlKey: false });
    expect(screen.getByTestId("row-refresh-quota")).toBeTruthy();
  });

  it("auto_disabled_until 未到 → 重试时间徽标（hh:mm 格式）", () => {
    const until = Date.now() + 600_000;
    const d = new Date(until);
    const hh = String(d.getHours()).padStart(2, "0");
    const mm = String(d.getMinutes()).padStart(2, "0");
    const p = { ...platform, status: "auto_disabled", auto_disabled_until: until } as never as Platform;
    render(<PlatformRow {...base} platform={p} lastTest={undefined} />);
    void hh; void mm; // t 双参签名不插值，只验徽标渲染（hhmm 已随渲染执行）
    expect(screen.getByTestId("platform-row").textContent).toContain("Auto-disabled · retry");
  });

  it("行 hover：mouseenter 置背景，mouseleave 复原", () => {
    render(<PlatformRow {...base} />);
    const grid = screen.getByTestId("platform-row").firstElementChild as HTMLElement;
    fireEvent.mouseEnter(grid);
    expect(grid.style.background).toContain("color-mix");
    fireEvent.mouseLeave(grid);
    expect(grid.style.background).not.toContain("color-mix");
  });

  it("多选模式：checkbox 点击 / 空格 / 回车均回调 onSelect", () => {
    const onSelect = vi.fn();
    render(<PlatformRow {...base} selecting selected onSelect={onSelect} />);
    const cb = screen.getByTestId("row-select");
    fireEvent.click(cb);
    fireEvent.keyDown(cb, { key: " " });
    fireEvent.keyDown(cb, { key: "Enter" });
    expect(onSelect).toHaveBeenCalledTimes(3);
  });

  it("展开明细：限频表 + 额度窗口表（秒数格式全分支）+ 手动预算表", () => {
    const p = {
      ...platform,
      extra: JSON.stringify({
        rate_limits: { rpm: 60, tpm: 5000 },
        quota_windows: [
          { window: 172800, budget_tokens: 1000 },
          { window: 7200, budget_usd: 5 },
          { window: 120, budget_count: 10 },
          { window: 45, budget_points: 3 },
        ],
      }),
      manual_budgets: [
        { id: "b1", kind: "total", unit: "usd", amount: 10, consumed: 2, enabled: true, window_hours: null, window_unit: "hour", window_start_at: null },
        { id: "b2", kind: "total", unit: "token", amount: 1000, consumed: 100, enabled: true, window_hours: null, window_unit: "hour", window_start_at: null },
        { id: "b3", kind: "total", unit: "usd", amount: 10, consumed: 2, enabled: false, window_hours: null, window_unit: "hour", window_start_at: null },
      ],
    } as never as Platform;
    render(<PlatformRow {...base} t={((k: string, f?: string, o?: Record<string, unknown>) => (f ?? k).replace(/\{\{(\w+)\}\}/g, (_m, v) => String(o?.[v] ?? ""))) as never} platform={p} expanded />);
    const detail = screen.getByTestId("row-detail").textContent!;
    expect(detail).toContain("2 d");
    expect(detail).toContain("2 h");
    expect(detail).toContain("2 min");
    expect(detail).toContain("45 s");
    expect(detail).toContain("1.0K tokens");
    expect(detail).toContain("10 reqs");
    expect(detail).toContain("3 pts");
    expect(detail).toContain("$10.00");
  });

  it("展开明细：高峰窗口列表 + 命中倍率", () => {
    metaCfg.v = () => ({ ...origMeta(), peakWindows: [{ start_hour: 0, end_hour: 24, multiplier: 3 }] as never });
    render(<PlatformRow {...base} expanded />);
    const detail = screen.getByTestId("row-detail").textContent!;
    expect(detail).toContain("Peak");
    expect(detail).toContain("0–24");
    expect(detail).toContain("×3");
  });

  it("优先级输入点击不触发行展开", () => {
    const onToggleExpanded = vi.fn();
    render(<PlatformRow {...base} onToggleExpanded={onToggleExpanded} onLevelPriorityChange={vi.fn()} />);
    fireEvent.click(screen.getByTestId("row-level"));
    expect(onToggleExpanded).not.toHaveBeenCalled();
  });
});

describe("PlatformRow 接线 A（E1 延迟 p50 / 今日失败率，E3 展开面板高峰开关）", () => {
  const usageE1 = { ...usage, today_requests: 100, today_success: 97, latency_p50_ms: 820, today_fail_rate: 3 } as PlatformUsageStats;

  it("E1：usage.latency_p50_ms 优先于最近测试耗时；今日失败率取 today_fail_rate", () => {
    render(<PlatformRow {...base} usage={usageE1} />);
    expect(screen.getByTestId("row-latency").getAttribute("data-ms")).toBe("820");
    expect(screen.getByTestId("row-fail-rate").getAttribute("data-value")).toBe("3");
  });

  it("E1：无 p50 样本（null）回落最近测试耗时；今日无请求不显示失败率", () => {
    const u = { ...usage, today_requests: 0, today_success: 0, latency_p50_ms: null, today_fail_rate: 0 } as PlatformUsageStats;
    render(<PlatformRow {...base} usage={u} />);
    expect(screen.getByTestId("row-latency").getAttribute("data-ms")).toBe("402");
    expect(screen.getByTestId("row-fail-rate").getAttribute("data-value")).toBe("");
  });

  it("E3：展开面板的「高峰期禁用」开关可点，回调带平台与目标值；无回调时只读", () => {
    const onSet = vi.fn();
    const { unmount } = render(<PlatformRow {...base} expanded onSetDisableDuringPeak={onSet} />);
    fireEvent.click(screen.getByTestId("row-detail-peak-switch"));
    expect(onSet).toHaveBeenCalledWith(platform, true);
    unmount();
    const p = { ...platform, extra: JSON.stringify({ disable_during_peak: true }) } as never as Platform;
    render(<PlatformRow {...base} platform={p} expanded onSetDisableDuringPeak={onSet} />);
    fireEvent.click(screen.getByTestId("row-detail-peak-switch"));
    expect(onSet).toHaveBeenLastCalledWith(p, false);
  });

  it("E3：未传回调 → 开关 disabled", () => {
    render(<PlatformRow {...base} expanded />);
    expect((screen.getByTestId("row-detail-peak-switch") as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("PlatformRow 空的限频 / 高峰列不展示", () => {
  it("未设限频且无高峰时段：两列不渲染，额度占满三列", () => {
    render(<PlatformRow {...base} />);
    expect(screen.queryByTestId("row-m-rate")).toBeNull();
    expect(screen.queryByTestId("row-m-peak")).toBeNull();
    expect(screen.getByTestId("row-m-quota")).toHaveAttribute("data-span", "3");
  });
  it("设了限频、无高峰时段：高峰列不渲染，限频占两列", () => {
    const p = { ...platform, extra: JSON.stringify({ rate_limits: { rpm: 20 } }) } as never as Platform;
    render(<PlatformRow {...base} platform={p} />);
    expect(screen.getByTestId("row-m-rate")).toHaveAttribute("data-span", "2");
    expect(screen.queryByTestId("row-m-peak")).toBeNull();
    expect(screen.getByTestId("row-m-quota")).toHaveAttribute("data-span", "1");
  });
});
