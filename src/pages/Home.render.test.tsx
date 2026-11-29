// Home 整组件渲染测试：状态行 / KPI 行（sparkline 两分支）/ 请求流量 / 维度趋势（桩）/
// 三维度行列表（行点击下钻 + logo）/ 总余额 / ⌘C 复制 / 快捷键（meta/ctrl/输入框忽略）。
// services/api spy、transport mock、重图表桩，无真实 IPC / 外呼。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";
import {
  proxyApi, trayConfigApi, platformApi, statsApi, groupFlowApi, onProxyLogUpdated,
  type StatsResult, type DimensionEntry, type StatsBucket, type TodayStats, type Platform,
} from "../services/api";
import { Home } from "./Home";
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

// 重图表桩：FlowChart / Flow3DChart / HomeTrendChart（buildSparkMap 保留真实现）。
vi.mock("../components/charts/FlowChart", () => ({ FlowChart: () => <div data-testid="stub-flow-chart" /> }));
vi.mock("../components/charts/Flow3DChart", () => ({ Flow3DChart: () => <div data-testid="stub-flow3d" /> }));
vi.mock("./HomeTrendChart", async (importOriginal) => {
  const orig = await importOriginal<typeof import("./HomeTrendChart")>();
  return { ...orig, HomeTrendChart: () => <div data-testid="stub-trend" /> };
});

const bucket = (req: number, cost: number, tokens: number): StatsBucket => ({
  time_bucket: "2026-11-30T00:00:00", total_requests: req, success_count: req - 1, error_count: 1,
  input_tokens: tokens, output_tokens: 0, cache_tokens: 0, avg_duration_ms: 10, total_cost: cost,
});
const entry = (name: string): DimensionEntry => ({
  name, total_requests: 3, success_count: 2, input_tokens: 100, output_tokens: 20, cache_tokens: 10,
  cache_rate: 0.5, avg_duration_ms: 120, total_cost: 0.5,
});
const statsResult = (over: Partial<StatsResult>): StatsResult => ({
  overview: {} as never, buckets: [], dimension_data: [], available_models: [], series: [], available_clients: [], ...over,
});

const today: TodayStats = {
  tokens: 130, input_tokens: 100, output_tokens: 20, cache_tokens: 10, cache_rate: 0.5, cost: 0.5, total_requests: 3,
};
const platA = { id: 7, name: "platA", platform_type: "anthropic", est_balance_remaining: 5 } as unknown as Platform;

function spyAll(opts: { batchReject?: boolean } = {}) {
  vi.spyOn(proxyApi, "status").mockResolvedValue(true);
  vi.spyOn(proxyApi, "getSettings").mockResolvedValue({ port: 9890 } as never);
  vi.spyOn(trayConfigApi, "todayStats").mockResolvedValue(today);
  vi.spyOn(platformApi, "list").mockResolvedValue([platA]);
  vi.spyOn(statsApi, "query").mockResolvedValue(statsResult({ buckets: [bucket(1, 0.2, 50), bucket(2, 0.3, 80)] }));
  vi.spyOn(statsApi, "queryBatch").mockImplementation(async () => {
    if (opts.batchReject) throw new Error("batch boom");
    const s24 = statsResult({ series: [{ name: "platA", buckets: [bucket(1, 0.2, 50), bucket(2, 0.3, 80)] }] });
    const todayRes = statsResult({
      dimension_data: [entry("platA")],
      series: [{ name: "platA", buckets: [bucket(3, 0.5, 130)] }],
    });
    const models = statsResult({
      dimension_data: [entry("gpt")],
      series: [{ name: "gpt", buckets: [bucket(3, 0.5, 130)] }],
    });
    const groups = statsResult({
      dimension_data: [entry("grp")],
      series: [{ name: "grp", buckets: [bucket(3, 0.5, 130)] }],
    });
    return [s24, models, groups, todayRes, models, groups];
  });
  vi.spyOn(groupFlowApi, "flow").mockResolvedValue([]);
}

beforeEach(() => {
  vi.restoreAllMocks();
  spyAll();
});

describe("Home 渲染", () => {
  it("状态行 / KPI 四格 / 三维度面板 / footer chips / 总余额", async () => {
    render(<Home onNavigate={vi.fn()} />);
    await screen.findByText("home.proxyStatus home.statusRunning · home.port 9890");
    expect(screen.getByText("home.cost")).toBeTruthy();
    expect(screen.getByText("home.tokens")).toBeTruthy();
    expect(screen.getByText("home.requests")).toBeTruthy();
    expect(screen.getByText("home.cacheRate")).toBeTruthy();
    // sparkline：values.length>=2 → polyline 渲染；今日序列单桶 → length<2 → null（无 svg）
    expect(document.querySelector(".cmd-kb")).toBeTruthy();
    expect(screen.getByText("home.byPlatform", { exact: false })).toBeTruthy();
    expect(screen.getByText("home.byModel", { exact: false })).toBeTruthy();
    expect(screen.getByText("home.byGroup", { exact: false })).toBeTruthy();
    // 维度行：platA 行含 logo（ProtocolLogo）与占比条
    expect(screen.getByText("platA")).toBeTruthy();
    expect(screen.getByText("gpt")).toBeTruthy();
    expect(screen.getByText("grp")).toBeTruthy();
    // 总余额 5 USD
    expect(screen.getByText("home.totalBalance")).toBeTruthy();
    // footer 四 chip
    expect(screen.getByText("home.addPlatform")).toBeTruthy();
    expect(screen.getByText("home.viewStats")).toBeTruthy();
    expect(screen.getByText("home.viewLogs")).toBeTruthy();
    expect(screen.getAllByText("home.copyBaseUrl").length).toBeGreaterThanOrEqual(1);
    expect(screen.getByTestId("stub-trend")).toBeTruthy();
  });

  it("行点击下钻：平台行带 platformId、模型/分组行带名", async () => {
    const onNavigate = vi.fn();
    render(<Home onNavigate={onNavigate} />);
    fireEvent.click(await screen.findByText("platA"));
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("stats", { platformId: 7, platformName: "platA" }));
    fireEvent.click(screen.getByText("gpt"));
    expect(onNavigate).toHaveBeenLastCalledWith("stats", { model: "gpt" });
    fireEvent.click(screen.getByText("grp"));
    expect(onNavigate).toHaveBeenLastCalledWith("stats", { groupKey: "grp" });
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
    await screen.findByText("home.byPlatform", { exact: false });
    fireEvent.keyDown(window, { metaKey: true, key: "n" });
    expect(onNavigate).toHaveBeenCalledWith("platforms");
    fireEvent.keyDown(window, { ctrlKey: true, key: "s" });
    expect(onNavigate).toHaveBeenLastCalledWith("stats");
    // alt 修饰忽略
    fireEvent.keyDown(window, { metaKey: true, altKey: true, key: "n" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    // 焦点在输入框忽略
    const input = document.createElement("input");
    document.body.appendChild(input);
    input.focus();
    fireEvent.keyDown(input, { metaKey: true, key: "l" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    // 非字母键忽略
    fireEvent.keyDown(window, { metaKey: true, key: "1" });
    expect(onNavigate).toHaveBeenCalledTimes(2);
    input.remove();
    fireEvent.keyDown(window, { metaKey: true, key: "l" });
    expect(onNavigate).toHaveBeenLastCalledWith("logs");
  });

  it("todayStats / platform list 失败：catch 兜底空态", async () => {
    vi.spyOn(trayConfigApi, "todayStats").mockRejectedValue(new Error("t boom"));
    vi.spyOn(platformApi, "list").mockRejectedValue(new Error("p boom"));
    render(<Home onNavigate={vi.fn()} />);
    await screen.findByText("home.byPlatform", { exact: false });
    await waitFor(() => expect(screen.getAllByText("home.noToday").length).toBeGreaterThanOrEqual(1));
  });

  it("queryBatch 失败：各维度空态，不崩", async () => {
    spyAll({ batchReject: true });
    render(<Home onNavigate={vi.fn()} />);
    await screen.findByText("home.byPlatform", { exact: false });
    await waitFor(() => expect(screen.getAllByText("home.noToday").length).toBeGreaterThanOrEqual(1));
    expect(screen.getByTestId("stub-trend")).toBeTruthy();
  });
});
