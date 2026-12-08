// Home 整组件渲染测试（J2c）：状态行 / 2×2 读数 / 流向图行 / 花费条 / 最近请求 5 行 / 节律热力格 /
// ⌘C 复制 / 快捷键（meta/ctrl/输入框忽略）。选择器锚 data-testid。
// services/api spy、transport mock、重图表桩，无真实 IPC / 外呼。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";
import {
  proxyApi, trayConfigApi, platformApi, statsApi, groupFlowApi, proxyLogApi,
  type StatsResult, type StatsBucket, type TodayStats, type Platform, type ProxyLogSummary,
} from "../services/api";
import { Home, Hero } from "./Home";
import { writeText } from "../services/platform";

vi.mock("../services/transport", () => ({
  invoke: vi.fn(async () => { throw new Error("no ipc in test"); }),
  listen: vi.fn(async () => () => {}),
  subscribeTopic: vi.fn(() => () => {}),
}));

vi.mock("../services/platform", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../services/platform")>();
  return { ...orig, writeText: vi.fn(async () => {}) };
});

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
const platA = { id: 7, name: "platA", platform_type: "anthropic", status: "enabled", est_balance_remaining: 5 } as unknown as Platform;
const log = (i: number, code = 200): ProxyLogSummary => ({
  id: `l${i}`, group_key: "grp", model: "gpt", actual_model: `model-${i}`, platform_id: 7, status_code: code, duration_ms: 900,
  client: "claude_code", created_at: 1_764_000_000 + i,
} as unknown as ProxyLogSummary);

function spyAll() {
  vi.spyOn(proxyApi, "status").mockResolvedValue(true);
  vi.spyOn(proxyApi, "getSettings").mockResolvedValue({ port: 9890 } as never);
  vi.spyOn(trayConfigApi, "todayStats").mockResolvedValue(today);
  vi.spyOn(platformApi, "list").mockResolvedValue([platA]);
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
  it("含千分位 / 百分号 / 小数点的数值单独高亮，不残留占位控制符，标点前后无多余空格", () => {
    const { container } = render(<Hero text={"成功率\u000199.4%\u0002，共\u000112,486\u0002次"} />);
    expect(container.textContent).toBe("成功率99.4%，共12,486次");
    const hi = [...container.querySelectorAll("span")].filter(e => e.style.color === "var(--primary)").map(e => e.textContent);
    expect(hi).toEqual(["99.4%", "12,486"]);
  });
});

describe("Home 渲染", () => {
  it("状态行 / 读数 / 花费条 / 最近请求恰 5 行 / 节律格 168 个", async () => {
    render(<Home onNavigate={vi.fn()} />);
    await screen.findByText("home.proxyStatus home.statusRunning · home.port 9890");
    await waitFor(() => expect(screen.getAllByTestId("home-recent-row")).toHaveLength(5));
    expect(screen.getByTestId("home-read-tokens").textContent).toContain("130");
    expect(screen.getByTestId("home-read-clients").textContent).toContain("2");
    const hero = screen.getByTestId("home-hero-text");
    expect(hero.textContent).not.toMatch(/[\u0001\u0002]/);
    // 数值（含千分位与百分号）被单独高亮，且文字里没有残留占位控制符
    expect(screen.getByTestId("home-strip").textContent).toContain("home.totalBalance");
    expect(screen.getByTestId("home-flow")).toBeTruthy();
    expect(screen.getAllByTestId("home-rhythm-cell")).toHaveLength(168);
  });

  it("⌘C 复制：writeText 收到代理地址，按钮短暂显示 ✓ 后回退", async () => {
    render(<Home onNavigate={vi.fn()} />);
    const btn = await screen.findByTitle("home.copyBaseUrlTitle");
    fireEvent.click(btn);
    await waitFor(() => expect(writeText).toHaveBeenCalledWith("http://127.0.0.1:9890/proxy"));
    await vi.waitFor(() => expect(btn.textContent).toContain("✓"));
    await new Promise((r) => setTimeout(r, 1700));
    expect(btn.textContent).not.toContain("✓");
  });

  it("快捷键：meta+n / ctrl+s 触发导航；输入框焦点与 alt 忽略；无关键不触发", async () => {
    const onNavigate = vi.fn();
    render(<Home onNavigate={onNavigate} />);
    await screen.findByTestId("home-hero");
    fireEvent.keyDown(window, { metaKey: true, key: "n" });
    expect(onNavigate).toHaveBeenCalledWith("platforms");
    fireEvent.keyDown(window, { ctrlKey: true, key: "s" });
    expect(onNavigate).toHaveBeenLastCalledWith("stats");
    fireEvent.keyDown(window, { metaKey: true, altKey: true, key: "n" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    const input = document.createElement("input");
    document.body.appendChild(input);
    input.focus();
    fireEvent.keyDown(input, { metaKey: true, key: "l" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    fireEvent.keyDown(window, { metaKey: true, key: "1" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    input.remove();
    fireEvent.keyDown(window, { metaKey: true, key: "l" });
    expect(onNavigate).toHaveBeenLastCalledWith("logs");
  });

  it("全部数据源失败：各区空态，不崩", async () => {
    vi.spyOn(trayConfigApi, "todayStats").mockRejectedValue(new Error("t boom"));
    vi.spyOn(platformApi, "list").mockRejectedValue(new Error("p boom"));
    vi.spyOn(statsApi, "query").mockRejectedValue(new Error("s boom"));
    vi.spyOn(proxyLogApi, "listFiltered").mockRejectedValue(new Error("l boom"));
    render(<Home onNavigate={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByText("home.noToday").length).toBeGreaterThanOrEqual(1));
    expect(screen.queryAllByTestId("home-recent-row")).toHaveLength(0);
  });
});
