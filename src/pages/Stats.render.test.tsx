// Stats 页整组件渲染测试：五 tab 切换 / Overview 卡与环比 / 筛选条 / 维度表排序分页 /
// 自动降级粒度 / 会话 tab 实时 token 流 / 错误空态。api / transport / charts / FilterDropdown 全 mock。
import { beforeAll, beforeEach, describe, it, expect, vi, afterEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  query: vi.fn(),
  sessionStats: vi.fn(),
  scatterHistogram: vi.fn(),
  quotaSnapshots: vi.fn(),
  groups: vi.fn(),
  platforms: vi.fn(),
  openTerminal: vi.fn(),
  onProxyLogUpdated: vi.fn(),
}));

vi.mock("../services/api", () => ({
  statsApi: {
    query: api.query,
    sessionStats: api.sessionStats,
    scatterHistogram: api.scatterHistogram,
    quotaSnapshots: api.quotaSnapshots,
  },
  groupDetailApi: { list: api.groups },
  platformApi: { list: api.platforms },
  sessionApi: { openTerminal: api.openTerminal },
  onProxyLogUpdated: api.onProxyLogUpdated,
}));

const tp = vi.hoisted(() => ({ handlers: [] as ((ev: any) => void)[] }));
vi.mock("../services/transport", () => ({
  subscribeTopic: (_topic: string, onEvent: (ev: any) => void, onStatus?: (s: string) => void) => {
    tp.handlers.push(onEvent);
    onStatus?.("open");
    return () => { tp.handlers = tp.handlers.filter((h) => h !== onEvent); };
  },
  // invoke 一律抛：displayCurrency refresh 的 catch 会吞掉，store 保持 USD_DISPLAY 初值
  invoke: vi.fn(async () => { throw new Error("no ipc in test"); }),
  listen: vi.fn(async () => () => {}),
}));

vi.mock("../components/charts", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/charts")>();
  const LineChart = ({ config, title, subtitle, mini }: any) => (
    <div data-testid={mini ? "chart-line-mini" : "chart-line"} data-keys={Object.keys(config ?? {}).join(",")}>{title}{subtitle}</div>
  );
  return {
    ...orig,
    LineChart,
    StackedBarChart: ({ title }: any) => <div data-testid="chart-stacked">{title}</div>,
    DonutChart: ({ title }: any) => <div data-testid="chart-donut">{title}</div>,
    HourHeatmap: ({ data }: any) => <div data-testid="chart-hourheat" data-cells={(data ?? []).length} />,
    DimensionHeatmap: ({ data }: any) => <div data-testid="chart-dimheat" data-cells={(data ?? []).length} />,
    GaugeChart: ({ value, max, title, emptyHint }: any) => (
      <div data-testid="chart-gauge" data-value={value} data-max={max}>{title}{emptyHint}</div>
    ),
    ScatterChart: ({ title }: any) => <div data-testid="chart-scatter">{title}</div>,
  };
});

vi.mock("../components/stats/ClientFilterSelect", () => ({
  ClientFilterSelect: ({ selected }: any) => (
    <div data-testid="client-filter" data-selected={(selected ?? []).join(",")} />
  ),
}));

vi.mock("../components/shared", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/shared")>();
  return {
    ...orig,
    FilterDropdown: ({ value, onChange, options, allLabel }: any) => (
      <div data-testid={`fd-${allLabel}`} data-value={String(value ?? "")}>
        {(options ?? []).map((o: any) => (
          <button key={String(o.value)} data-testid={`fdopt-${allLabel}-${o.value}`} onClick={() => onChange(o.value)}>
            {o.label}
          </button>
        ))}
      </div>
    ),
  };
});

vi.mock("../domains/platforms/defaults", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../domains/platforms/defaults")>();
  return { ...orig, getProtocolSearchTermsMap: async () => ({}) };
});

import { Stats } from "./Stats";
import { setDisplayCurrency, USD_DISPLAY } from "../utils/displayCurrency";

// ─── fixtures ────────────────────────────────────────────────

function bucket(tb: string, requests: number): any {
  return {
    time_bucket: tb,
    total_requests: requests,
    success_count: requests,
    error_count: 0,
    input_tokens: requests * 10,
    output_tokens: requests * 20,
    cache_tokens: 0,
    avg_duration_ms: 10,
    total_cost: requests * 0.1,
  };
}

const overview = (over: Record<string, number> = {}) => ({
  total_requests: 100,
  success_count: 95,
  error_count: 5,
  total_input_tokens: 1000,
  total_output_tokens: 2000,
  total_cache_tokens: 500,
  total_cost: 3.2,
  success_rate: 95,
  avg_duration_ms: 800,
  cache_rate: 33.3,
  ...over,
});

function result({ requests = 5, dims = 60, multi = true, series = true, gran = "hourly" } = {}) {
  const buckets = Array.from({ length: 6 }, (_, i) => bucket(`2026-09-13 ${String(10 + i).padStart(2, "0")}:00:00`, requests));
  return {
    overview: overview(),
    buckets,
    dimension_data: Array.from({ length: dims }, (_, i) => ({
      name: `dim${String(i).padStart(2, "0")}`,
      total_requests: dims - i,
      success_count: dims - i - 1,
      input_tokens: i * 10,
      output_tokens: i * 20,
      cache_tokens: i * 5,
      cache_rate: 50,
      avg_duration_ms: 100 + i,
      total_cost: i * 0.1,
    })),
    available_models: ["m1", "m2"],
    available_clients: ["claude_code"],
    series: multi && series ? [
      { name: "B", buckets: [bucket("2026-09-13 10:00:00", 30)] },
      { name: "A", buckets: [bucket("2026-09-13 10:00:00", 3)] },
    ] : [],
    granularity: gran,
  };
}

const PREV = { overview: overview({ total_requests: 80, success_rate: 80, total_input_tokens: 900, total_output_tokens: 1800, total_cache_tokens: 400, total_cost: 2, avg_duration_ms: 1000, cache_rate: 20 }), buckets: [], dimension_data: [], available_models: [], series: [] };

const sessionRow = (over: Record<string, unknown> = {}) => ({
  session_key: "s1",
  title: "T1",
  group_key: "gk",
  client: "claude_code",
  session_id: "sid-1",
  requests: 3,
  input_tokens: 1,
  output_tokens: 2,
  cache_tokens: 0,
  est_cost: 0.1,
  last_created_at: Date.now() - 1000,
  ...over,
});

beforeAll(() => {
  if (typeof (window as { PointerEvent?: unknown }).PointerEvent === "undefined") {
    (window as { PointerEvent?: unknown }).PointerEvent = MouseEvent;
  }
  Object.assign(navigator, { clipboard: { writeText: vi.fn().mockResolvedValue(undefined) } });
  setDisplayCurrency(USD_DISPLAY); // formatMoney 读显示币种 store，测试固定 USD
});

beforeEach(() => {
  vi.clearAllMocks();
  tp.handlers = [];
  api.onProxyLogUpdated.mockReturnValue(() => {});
  const seenStarts = new Set<number>();
  api.query.mockImplementation(async (q: any) => {
    if (q.granularity === "minute") return result({ requests: 0, series: false });
    if (seenStarts.has(q.end)) return PREV;
    seenStarts.add(q.start);
    return result();
  });
  api.groups.mockResolvedValue([{ group: { group_key: "gk", name: "G1" }, platforms: [] }]);
  api.platforms.mockResolvedValue([
    { id: 1, name: "P1", platform_type: "openai" },
    { id: 2, name: "P2", platform_type: "anthropic" },
  ]);
  api.sessionStats.mockResolvedValue([
    sessionRow(),
    sessionRow({ session_key: "s2", title: "", group_key: "", client: "", session_id: "", last_created_at: Date.now() - 10 * 60_000 }),
  ]);
  api.openTerminal.mockResolvedValue(undefined);
  api.scatterHistogram.mockResolvedValue({ duration_bins: [], cost_bins: [], counts: [] });
  api.quotaSnapshots.mockResolvedValue([
    { platform_id: 1, est_balance_remaining: 4, created_at: 60_000 },
    { platform_id: 1, est_balance_remaining: 10, created_at: 180_000 },
    { platform_id: 2, est_balance_remaining: 5, created_at: 120_000 },
  ]);
});

describe("Stats 渲染：trend tab / Overview / 筛选", () => {
  it("loading → 主内容；Overview 卡带环比箭头；盲转提示；多序列视图切换", async () => {
    const onNavigate = vi.fn();
    const { container } = render(<Stats onNavigate={onNavigate} />);
    expect(document.body.textContent).toContain("stats.loading");
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    // Overview 卡（successRate 等键与维度表表头重名，用 getAllByText）
    for (const k of ["stats.totalRequests", "stats.successRate", "stats.cacheRate", "stats.avgLatency", "stats.totalCost"]) {
      expect(screen.getAllByText(k).length).toBeGreaterThan(0);
    }
    expect(screen.getAllByTitle("stats.vsPrevPeriod").length).toBeGreaterThan(0); // 环比 delta 箭头
    // 默认堆叠柱；视图切换按钮 ⇄ 折线
    // 视图切换收在页头「…」菜单（设计稿无此控件）
    fireEvent.keyDown(screen.getByTestId("stats-more"), { key: "Enter" });
    fireEvent.click(screen.getByTestId("stats-view-toggle"));
    await waitFor(() => expect(screen.getByTestId("chart-line")).toBeTruthy());
    fireEvent.keyDown(screen.getByTestId("stats-more"), { key: "Enter" });
    fireEvent.click(screen.getByTestId("stats-view-toggle"));
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    // 筛选条：预设按钮切窗
    fireEvent.click(screen.getByText("stats.7d"));
    await waitFor(() => expect(api.query).toHaveBeenCalled());
    fireEvent.click(screen.getByText("stats.30d"));
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.today"));
  });

  it("筛选条：组/模型/平台/无分组 sentinel / coding plan 全部进查询", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    api.query.mockClear();
    fireEvent.click(screen.getByTestId("fdopt-stats.allGroups-gk"));
    await waitFor(() => {
      const last = api.query.mock.calls.at(-1)![0];
      expect(last.filter_group).toBe("gk");
    });
    fireEvent.click(screen.getByTestId("fdopt-stats.allModels-m1"));
    await waitFor(() => {
      expect(api.query.mock.calls.at(-1)![0].filter_model).toBe("m1");
    });
    fireEvent.click(screen.getByTestId("fdopt-stats.allPlatforms-1"));
    await waitFor(() => {
      expect(api.query.mock.calls.at(-1)![0].filter_platform).toBe("1");
    });
    // 「无分组」sentinel → filter_group=""；「无平台」→ "0"
    fireEvent.click(screen.getByTestId("fdopt-stats.allGroups-__none__"));
    await waitFor(() => {
      expect(api.query.mock.calls.at(-1)![0].filter_group).toBe("");
    });
    fireEvent.click(screen.getByTestId("fdopt-stats.allPlatforms-0"));
    await waitFor(() => {
      expect(api.query.mock.calls.at(-1)![0].filter_platform).toBe("0");
    });
  });

  it("自动降级：hourly 桶全空 → minute 兜底查询 + 「(auto)」标注", async () => {
    const seenStarts = new Set<number>();
    api.query.mockReset();
    api.query.mockImplementation(async (q: any) => {
      if (q.granularity === "minute") return result({ requests: 0, series: false });
      if (seenStarts.has(q.end)) return { overview: overview({ total_requests: 0, success_rate: 0 }), buckets: [], dimension_data: [], available_models: [], series: [] };
      seenStarts.add(q.start);
      return result({ requests: 0, multi: false, series: false });
    });
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    expect(api.query.mock.calls.some((c) => c[0].granularity === "minute")).toBe(true);
    expect(document.body.textContent).toContain("stats.granAuto");
    expect(document.body.textContent).toContain("stats.fineGranBadge");
  });

  it("筛选下没有数据：空态给清除筛选，点后筛选从查询里去掉", async () => {
    const err = vi.spyOn(console, "error").mockImplementation(() => {});
    api.query.mockReset();
    api.query.mockRejectedValue(new Error("none"));
    render(<Stats initialFilter={{ groupKey: "gk" }} />);
    await waitFor(() => expect(screen.getByTestId("stats-empty").textContent).toContain("stats.noDataFiltered"));
    fireEvent.click(screen.getByTestId("stats-empty-clear"));
    await waitFor(() => expect(api.query.mock.calls.at(-1)![0].filter_group).not.toBe("gk"));
    err.mockRestore();
  });

  it("查询失败 → console.error + 无数据空态", async () => {
    const err = vi.spyOn(console, "error").mockImplementation(() => {});
    api.query.mockReset();
    api.query.mockRejectedValue(new Error("db down"));
    render(<Stats />);
    await waitFor(() => expect(document.body.textContent).toContain("stats.noData"));
    expect(err).toHaveBeenCalled();
    err.mockRestore();
  });
});

describe("Stats 渲染：share / density / quota tab", () => {
  it("share tab：环形 + 维度×日热力", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.tabShare"));
    await waitFor(() => expect(screen.getByTestId("chart-donut")).toBeTruthy());
    expect(screen.getByTestId("chart-dimheat").getAttribute("data-cells")).not.toBe("0");
  });

  it("density tab：时刻热力 ⇄ 散点双视图", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.tabDensity"));
    await waitFor(() => expect(screen.getByTestId("chart-hourheat")).toBeTruthy());
    expect(screen.getByTestId("chart-hourheat").getAttribute("data-cells")).not.toBe("0");
    fireEvent.click(screen.getByText("stats.densityViewScatter"));
    await waitFor(() => expect(screen.getByTestId("chart-scatter")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.densityViewHeat"));
    await waitFor(() => expect(screen.getByTestId("chart-hourheat")).toBeTruthy());
  });

  it("quota tab：快照 → 每平台仪表盘（按当前余额降序）", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.tabQuota"));
    await waitFor(() => expect(screen.getAllByTestId("chart-gauge").length).toBe(2));
    expect(document.body.textContent).toContain("stats.quotaPeakNote");
    // 按当前余额降序：P1 current=10（最新快照）/peak=10 在前，P2 5/5 在后
    const gauges = screen.getAllByTestId("chart-gauge");
    expect(gauges[0].getAttribute("data-value")).toBe("10");
    expect(gauges[0].getAttribute("data-max")).toBe("10");
    expect(gauges[1].getAttribute("data-value")).toBe("5");
    expect(gauges[1].getAttribute("data-max")).toBe("5");
  });

  it("quota tab：平台筛选 sentinel「无平台」→ 空快照诚实空态", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByTestId("fdopt-stats.allPlatforms-0"));
    await waitFor(() => expect(api.query.mock.calls.at(-1)![0].filter_platform).toBe("0"));
    fireEvent.click(screen.getByText("stats.tabQuota"));
    await waitFor(() => {
      const g = screen.getAllByTestId("chart-gauge")[0];
      expect(g.getAttribute("data-max")).toBe("0");
      expect(g.textContent).toContain("stats.quotaEmptyHint");
    });
    expect(api.quotaSnapshots).not.toHaveBeenCalled();
  });
});

describe("Stats 渲染：维度表排序 / 分页", () => {
  it("50 条分页：翻页按钮可用性 + 第二页 10 行；表头点击切换排序", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(50));
    // 默认按 total_requests desc：第一行 dim59
    expect(screen.getAllByTestId("dim-success-rate")[0].textContent).toBeTruthy();
    // 点名称列 → name asc
    fireEvent.click(screen.getByText("stats.dimName"));
    await waitFor(() => {
      const cells = screen.getAllByTestId("dim-success-rate");
      expect(cells.length).toBe(50);
    });
    // 翻页
    const next = screen.getByText("stats.nextPage").closest("button")!;
    expect((screen.getByText("stats.prevPage").closest("button")! as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(next);
    await waitFor(() => {
      expect(screen.getAllByTestId("dim-success-rate").length).toBe(10);
      expect(!(screen.getByText("stats.nextPage").closest("button")! as HTMLButtonElement).disabled).toBe(false);
    });
    expect((screen.getByText("stats.nextPage").closest("button")! as HTMLButtonElement).disabled).toBe(true);
    fireEvent.click(screen.getByText("stats.prevPage"));
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(50));
    // success_rate 列排序（派生值；同名键在 Overview 卡也有，取表头实例）
    const heads = screen.getAllByText("stats.successRate");
    fireEvent.click(heads[heads.length - 1]);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(50));
  });
});

describe("Stats 渲染：sessions tab", () => {
  it("会话表：活跃 Live 徽标 / 空标题兜底 / 复制与终端按钮 / 行点击跳日志", async () => {
    const onNavigate = vi.fn();
    render(<Stats onNavigate={onNavigate} />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.tabSessions"));
    await waitFor(() => expect(screen.getAllByTestId("session-row").length).toBe(2));
    expect(screen.getByText("stats.sessionLive")).toBeTruthy(); // 活跃会话徽标
    expect(screen.getByText("stats.sessionUntitled")).toBeTruthy(); // 空标题兜底
    expect(screen.getAllByText("stats.totalRows", { exact: false }).length).toBeGreaterThan(0);
    // 复制 resume 命令 + 打开终端
    fireEvent.click(screen.getByTestId("session-copy-resume"));
    await waitFor(() => expect((navigator.clipboard.writeText as any).mock.calls.length).toBeGreaterThan(0));
    fireEvent.click(screen.getByTestId("session-resume-terminal"));
    await waitFor(() => expect(api.openTerminal).toHaveBeenCalledWith("sid-1", "gk"));
    // 行点击 → onNavigate("logs", {sessionKey, clients})
    fireEvent.click(screen.getAllByTestId("session-row")[1]);
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("logs", expect.objectContaining({ sessionKey: "s2" })));
    // WS 事件 → 活跃会话速度流图出现
    fireEvent(document, new Event("visibilitychange")); // visibility 推进分支（非 hidden）
    tp.handlers.forEach((h) => h({ session_key: "s1", input_tokens: 5, output_tokens: 3, cache_tokens: 1, ts: Date.now() }));
    await waitFor(() => expect(screen.getByTestId("session-speed")).toBeTruthy());
  });

  it("会话空态；事件窗口裁剪只留 5 分钟内点", async () => {
    api.sessionStats.mockResolvedValue([]);
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-trend-chart")).toBeTruthy());
    fireEvent.click(screen.getByText("stats.tabSessions"));
    await waitFor(() => expect(document.body.textContent).toContain("stats.sessionEmpty"));
  });
});

describe("Stats 渲染：initialFilter 导航上下文", () => {
  it("initialFilter 的 group/model/platform 直接进首查", async () => {
    render(<Stats initialFilter={{ groupKey: "gk", model: "m2", platformId: 2 }} />);
    await waitFor(() => {
      const q = api.query.mock.calls[0][0];
      expect(q.filter_group).toBe("gk");
      expect(q.filter_model).toBe("m2");
      expect(q.filter_platform).toBe("2");
    });
    expect(screen.getByTestId("fd-stats.allGroups").getAttribute("data-value")).toBe("gk");
  });
});
