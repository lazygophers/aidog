// Home 整组件渲染测试（J2c 统一返工）：标题着色 / 2×2 读数与环比 / 提醒胶囊 / 流向图行 / 额度同心环 / 预算条 /
// 最近请求 5 行（含状态与耗时列）/ 节律热力格与小时刻度。选择器锚 data-testid。
// services/api spy、transport mock、重图表桩，无真实 IPC / 外呼。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";
import {
  trayConfigApi, platformApi, groupApi, statsApi, groupFlowApi, proxyLogApi, alertsApi, dailyBudgetApi,
  type StatsResult, type StatsBucket, type TodayStats, type Platform, type ProxyLogSummary,
} from "../services/api";
import { Home, Hero } from "./Home";

vi.mock("../services/transport", () => ({
  invoke: vi.fn(async () => { throw new Error("no ipc in test"); }),
  listen: vi.fn(async () => () => {}),
  subscribeTopic: vi.fn(() => () => {}),
}));

// 重图表桩：FlowChart / Flow3DChart。
vi.mock("../components/charts/FlowChart", () => ({ FlowChart: () => <div data-testid="stub-flow-chart" /> }));
vi.mock("../components/charts/Flow3DChart", () => ({ Flow3DChart: () => <div data-testid="stub-flow3d" /> }));

const bucket = (req: number, cost: number, tokens: number, tb = "2026-11-30T10:00:00"): StatsBucket => ({
  time_bucket: tb, total_requests: req, success_count: req - 1, error_count: 1,
  input_tokens: tokens, output_tokens: 0, cache_tokens: 0, avg_duration_ms: 10, total_cost: cost,
});
const statsResult = (over: Partial<StatsResult>): StatsResult => ({
  overview: {} as never, buckets: [], dimension_data: [], available_models: [], series: [], available_clients: [], ...over,
});
const today: TodayStats = {
  tokens: 130, input_tokens: 100, output_tokens: 20, cache_tokens: 10, cache_rate: 0.5, cost: 0.5, total_requests: 3,
};
const platA = {
  id: 7, name: "platA", platform_type: "anthropic", status: "enabled", est_balance_remaining: 5,
  est_coding_plan: JSON.stringify({ tiers: [{ name: "five_hour", est_utilization: 62 }], level: null }),
  manual_budgets: [{ id: "b", kind: "daily", unit: "usd", amount: 30, window_hours: null, window_unit: "hour", consumed: 0, window_start_at: null, enabled: true }],
} as unknown as Platform;
const log = (i: number, code = 200): ProxyLogSummary => ({
  id: `l${i}`, group_key: "grp", model: "gpt", actual_model: `model-${i}`, platform_id: 7, status_code: code, duration_ms: 900,
  client: "claude_code", created_at: 1_764_000_000 + i,
} as unknown as ProxyLogSummary);

function spyAll() {
  vi.spyOn(trayConfigApi, "todayStats").mockResolvedValue(today);
  vi.spyOn(platformApi, "list").mockResolvedValue([platA]);
  vi.spyOn(platformApi, "errorStatus").mockResolvedValue([{ platform_id: 7, code: 429, source: "cooldown", until_ms: Date.now() + 600_000 }]);
  vi.spyOn(alertsApi, "summary").mockResolvedValue({ count: 1, items: [{ kind: "breaker", reason: "", platform_id: 7, platform_name: "platA", value: 2, until_ms: Date.now() + 60_000 }] });
  vi.spyOn(dailyBudgetApi, "get").mockResolvedValue(null);
  vi.spyOn(statsApi, "query").mockResolvedValue(statsResult({ buckets: [bucket(1, 0.2, 50), bucket(2, 0.3, 80, "2026-11-30T11:00:00")] }));
  vi.spyOn(groupFlowApi, "flow").mockResolvedValue([
    { client: "claude_code", group_key: "g", req_model: "m", request_class: "", platform_id: 7, model: "m", requests: 1, tokens: 1, est_cost: 0 },
    { client: "codex", group_key: "g", req_model: "m", request_class: "", platform_id: 7, model: "m", requests: 1, tokens: 1, est_cost: 0 },
  ]);
  vi.spyOn(proxyLogApi, "listFiltered").mockResolvedValue({ items: [log(1), log(2, 429), log(3), log(4), log(5), log(6)], has_more: false });
}

beforeEach(() => {
  vi.restoreAllMocks();
  spyAll();
});

describe("Hero 句子", () => {
  it("含千分位 / 百分号 / 小数点的数值按 tone 着色，不残留占位控制符，标点前后无多余空格", () => {
    const { container } = render(<Hero text={"成功率\u0001p|99.4%\u0002，共\u0001a|12,486\u0002次，\u0001w|X\u0002，\u00015\u0002"} />);
    expect(container.textContent).toBe("成功率99.4%，共12,486次，X，5");
    const hi = [...container.querySelectorAll("span[class]")].map(e => [e.className, e.textContent]);
    expect(hi).toEqual([["p", "99.4%"], ["a", "12,486"], ["w", "X"], ["p", "5"]]);
  });
});

describe("Home · 最近请求可点开", () => {
  it("点一行进日志页并打开该条；429 状态带限频说明", async () => {
    const nav = vi.fn();
    render(<Home onNavigate={nav} />);
    await waitFor(() => expect(screen.getAllByTestId("home-recent-row")).toHaveLength(5));
    const row = screen.getAllByTestId("home-recent-row")[1];
    expect(row.querySelector('[data-testid="home-recent-status"]')!.getAttribute("title")).toContain("logs.blockedRateLimit");
    fireEvent.click(row);
    expect(nav).toHaveBeenCalledWith("logs", { logId: "l2" });
  });
});

describe("Home 渲染", () => {
  it("着色标题 / 读数与环比 / 最近请求恰 5 行含状态与耗时 / 节律格 168 个 + 小时刻度", async () => {
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("home-recent-row")).toHaveLength(5));
    await waitFor(() => expect(screen.getByTestId("home-read-rpm")).toBeTruthy());
    await waitFor(() => expect(screen.getByTestId("home-read-tpm").textContent).toContain("2"));
    await waitFor(() => expect(screen.getByTestId("home-read-clients").textContent).toContain("2"));
    const hero = screen.getByTestId("home-hero-text");
    expect(hero.textContent).not.toMatch(/[\u0001\u0002]/);
    // 限频冷却中的平台出现在提醒胶囊（标题着色由 Hero 句子测试覆盖；测试 i18n 只回 key，不插值）
    await waitFor(() => expect(screen.getAllByTestId("home-alert-limited")).toHaveLength(1));
    expect(screen.getByTestId("home-flow")).toBeTruthy();
    expect(screen.getAllByTestId("home-rhythm-cell")).toHaveLength(168);
    expect(screen.getAllByTestId("home-rhythm-tick").map(e => e.textContent)).toEqual(["00", "06", "12", "18"]);
    // 最近请求：状态胶囊 + 耗时条
    expect(screen.getAllByTestId("home-lat-bar")).toHaveLength(5);
    expect(screen.getByTestId("home-recent-table").textContent).toContain("429");
  });

  it("首字延迟中位取今日 ttft_p50_ms；无样本显示「—」；活跃客户端环比取今日 / 昨日同时段 available_clients", async () => {
    vi.spyOn(statsApi, "query").mockImplementation(async (q: { end: number }) => (q.end < Date.now() - 3600_000 * 20
      ? statsResult({ available_clients: ["a", "b"] })
      : statsResult({ buckets: [bucket(1, 0.2, 50)], ttft_p50_ms: 611.6, available_clients: ["a", "b", "c"] })) as never);
    const { unmount } = render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getByTestId("home-latency-value").textContent).toBe("612"));
    await waitFor(() => expect(screen.getByTestId("home-delta-clients").textContent).toBe("↑ 50.0%"));
    unmount();
    vi.spyOn(statsApi, "query").mockResolvedValue(statsResult({ ttft_p50_ms: null }));
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("home-recent-row")).toHaveLength(5));
    expect(screen.getByTestId("home-latency-value").textContent).toBe("—");
    expect(screen.getByTestId("home-delta-clients").textContent).toBe("—");
    expect(screen.queryByTitle("home.copyBaseUrlTitle")).toBeNull();
    expect(screen.getByTestId("home-hero").textContent).not.toContain("⌘");
  });

  it("全局日预算（daily_budget_get）优先于平台手动预算之和；提醒汇总里的熔断项出现在提醒胶囊", async () => {
    vi.spyOn(dailyBudgetApi, "get").mockResolvedValue(50);
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getByTestId("home-budget-label").textContent).toContain("50"));
    await waitFor(() => expect(screen.getAllByTestId("home-alert-other")).toHaveLength(1));
  });

  it("今日 Token 数改显在花费卡；hero 读数由 RPM / TPM 取代（无环比）", async () => {
    vi.spyOn(statsApi, "query").mockImplementation(async (q: { end: number }) => (q.end < Date.now() - 3600_000 * 20
      ? statsResult({ overview: { total_requests: 1, success_rate: 100, total_input_tokens: 100, total_output_tokens: 0, total_cache_tokens: 0, cache_rate: 0, avg_duration_ms: 1, total_cost: 1 } })
      : statsResult({ buckets: [bucket(1, 0.2, 50)] })) as never);
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getByTestId("home-strip").textContent).toContain("130"));
    expect(screen.queryByTestId("home-read-tokens")).toBeNull();
    expect(screen.queryByTestId("home-read-cost")).toBeNull();
    expect(screen.getByTestId("home-read-rpm")).toBeTruthy();
    expect(screen.getByTestId("home-read-tpm")).toBeTruthy();
  });

  it("额度同心环取各平台最紧张窗口；预算 = 每日美元手动预算之和；提醒胶囊含限频与额度", async () => {
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("home-quota-ring")).toHaveLength(1));
    expect(screen.getByTestId("home-quota-ring").getAttribute("data-pct")).toBe("62");
    expect(screen.getByTestId("home-quota-row").textContent).toContain("62%");
    expect(screen.getByTestId("home-budget-label").textContent).toContain("30");
    expect(screen.getByTestId("home-budget-bar").getAttribute("data-has-budget")).toBe("yes");
    expect(screen.getAllByTestId("home-alert-limited")).toHaveLength(1);
    expect(screen.getByTestId("home-alert-quota")).toBeTruthy();
  });

  it("全部数据源失败：各区空态，不崩；提醒胶囊与额度环显示「—」", async () => {
    vi.spyOn(trayConfigApi, "todayStats").mockRejectedValue(new Error("t boom"));
    vi.spyOn(platformApi, "list").mockRejectedValue(new Error("p boom"));
    vi.spyOn(platformApi, "errorStatus").mockRejectedValue(new Error("e boom"));
    vi.spyOn(alertsApi, "summary").mockRejectedValue(new Error("a boom"));
    vi.spyOn(statsApi, "query").mockRejectedValue(new Error("s boom"));
    vi.spyOn(proxyLogApi, "listFiltered").mockRejectedValue(new Error("l boom"));
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByText("home.noPlatforms").length).toBeGreaterThanOrEqual(1));
    expect(screen.queryAllByTestId("home-recent-row")).toHaveLength(0);
    expect(screen.getByTestId("home-alert-empty")).toBeTruthy();
    expect(screen.queryAllByTestId("home-quota-ring")).toHaveLength(0);
    expect(screen.getByTestId("home-budget-bar").getAttribute("data-has-budget")).toBe("no");
  });
});

describe("Home · 开始使用清单", () => {
  beforeEach(() => localStorage.clear());

  it("最近请求分组列带全名 title（列宽不够截断时仍可读）", async () => {
    spyAll();
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("home-recent-group").length).toBeGreaterThan(0));
    expect(screen.getAllByTestId("home-recent-group")[0].getAttribute("title")).toBe("grp");
  });

  it("新装：无平台 / 无分组 / 无请求 → 显示三步清单，最近请求给出说明文案", async () => {
    vi.spyOn(platformApi, "list").mockResolvedValue([]);
    vi.spyOn(groupApi, "list").mockResolvedValue([]);
    vi.spyOn(proxyLogApi, "listFiltered").mockResolvedValue({ items: [], has_more: false });
    render(<Home onNavigate={() => {}} />);
    await waitFor(() => expect(screen.getByTestId("home-start")).toBeTruthy());
    expect(screen.getAllByTestId(/^home-start-step-/).map(s => s.dataset.state)).toEqual(["todo", "todo", "todo"]);
    expect(screen.getByText("home.recentEmpty")).toBeTruthy();
  });

  it("平台、分组、请求都已有 → 不显示清单", async () => {
    vi.spyOn(groupApi, "list").mockResolvedValue([{ id: 1 }] as never);
    render(<Home onNavigate={() => {}} />);
    await waitFor(() => expect(screen.getAllByTestId("home-recent-row").length).toBeGreaterThan(0));
    expect(screen.queryByTestId("home-start")).toBeNull();
  });
});
