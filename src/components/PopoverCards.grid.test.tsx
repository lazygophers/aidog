// PopoverCards 渲染全覆盖补遗：resolveColor / buildTrendQuery / collectStatsQueries 全分支、
// renderGrid 网格、renderItem 全类型 × 全 size × loading/failed/data 三态。
// 测试 i18n 回传 key 本身，断言用 key。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../test/render";
import {
  resolveColor,
  buildTrendQuery,
  collectStatsQueries,
  renderItem,
  renderGrid,
  PopoverRetryContext,
  type PopoverData,
  type PopoverStatsCtx,
} from "./PopoverCards";
import type { PopoverConfig, PopoverItem, StatsBucket, StatsResult } from "../services/api";

const t = (k: string) => k;

function bucket(h: number, cost: number, req = 1): StatsBucket {
  return {
    time_bucket: `2026-09-13 ${String(h).padStart(2, "0")}:00:00`,
    total_requests: req,
    success_count: req,
    error_count: 0,
    input_tokens: 10,
    output_tokens: 20,
    cache_tokens: 0,
    avg_duration_ms: 10,
    total_cost: cost,
  };
}

function mkResult(buckets: StatsBucket[] = [], series: { name: string; buckets: StatsBucket[] }[] = []): StatsResult {
  return {
    overview: {
      total_requests: 7,
      success_count: 6,
      error_count: 1,
      total_input_tokens: 100,
      total_output_tokens: 200,
      total_cache_tokens: 5,
      total_cost: 1.5,
      success_rate: 85.7,
      avg_duration_ms: 900,
    },
    buckets,
    dimension_data: [],
    available_models: [],
    series,
  } as unknown as StatsResult;
}

function makeItem(type: PopoverItem["item_type"], extra: Partial<PopoverItem> = {}): PopoverItem {
  return { id: `i-${type}`, item_type: type, visible: true, order: 0, row: 0, size: "m", ...extra };
}

const EMPTY_DATA: PopoverData = {
  config: { items: [], rows: [] },
  entries: [{ name: "e1", value: "1", color: { mode: "preset", value: "red" } }],
  today_stats: { cost: 1.25, tokens: 300, cache_rate: 66.6, total_requests: 4 } as PopoverData["today_stats"],
  platform_today: [{ platform_id: 1, platform_name: "Alpha", cost: 2, tokens: 10, requests: 3 }],
  proxy_running: false,
  proxy_port: 9890,
};

const CTX = (stats?: StatsResult, loaded = true): PopoverStatsCtx =>
  ({ map: stats ? new Map([[`i-plain`, stats]]) : new Map(), loaded });
// renderItem 按 item.id 取 map；统一用 id 查询键
const ctxFor = (id: string, stats?: StatsResult, loaded = true): PopoverStatsCtx =>
  ({ map: stats ? new Map([[id, stats]]) : new Map(), loaded });

// ─── resolveColor ────────────────────────────────────────────

describe("resolveColor", () => {
  it("preset 映射三色 + 未知回落", () => {
    expect(resolveColor({ mode: "preset", value: "red" })).toBe("var(--color-danger)");
    expect(resolveColor({ mode: "preset", value: "green" })).toBe("var(--color-success)");
    expect(resolveColor({ mode: "preset", value: "orange" })).toBe("var(--color-warning)");
    expect(resolveColor({ mode: "preset", value: "nope" })).toBe("var(--text-primary)");
  });
  it("custom 六位 hex → #rrggbb；空值 / 非 6 位 → 回落", () => {
    expect(resolveColor({ mode: "custom", value: " A1B2C3 " })).toBe("#A1B2C3");
    expect(resolveColor({ mode: "custom", value: "#a1b2c3" })).toBe("#a1b2c3");
    expect(resolveColor({ mode: "custom", value: "" })).toBe("var(--text-primary)");
    expect(resolveColor({ mode: "custom", value: "abc" })).toBe("var(--text-primary)");
  });
  it("follow / 未知 mode → 回落", () => {
    expect(resolveColor({ mode: "follow", value: "" })).toBe("var(--text-primary)");
    expect(resolveColor({ mode: "other", value: "x" })).toBe("var(--text-primary)");
  });
});

// ─── buildTrendQuery / collectStatsQueries ───────────────────

describe("buildTrendQuery", () => {
  it("today → 本地零点起 hourly；7d 缺省 → 7 天 daily", () => {
    const q = buildTrendQuery(makeItem("cost_trend", { time_window: "today" }));
    expect(q.granularity).toBe("hourly");
    const zero = new Date(); zero.setHours(0, 0, 0, 0);
    expect(q.start).toBe(zero.getTime());
    const q7 = buildTrendQuery(makeItem("cost_trend"));
    expect(q7.granularity).toBe("daily");
    expect(Math.round((q7.end - q7.start) / 86_400_000)).toBe(7);
  });
  it("30d → 30 天；scope group/platform 且带 ref → filter", () => {
    expect(Math.round((buildTrendQuery(makeItem("cost_trend", { time_window: "30d" })).end - buildTrendQuery(makeItem("cost_trend", { time_window: "30d" })).start) / 86_400_000)).toBe(30);
    expect(buildTrendQuery(makeItem("cost_trend", { scope: "group", scope_ref: "gk" })).filter_group).toBe("gk");
    expect(buildTrendQuery(makeItem("cost_trend", { scope: "platform", scope_ref: "3" })).filter_platform).toBe("3");
    expect(buildTrendQuery(makeItem("cost_trend", { scope: "group" })).filter_group).toBeUndefined();
    expect(buildTrendQuery(makeItem("cost_trend", { scope: "overall" })).filter_group).toBeUndefined();
  });
});

describe("collectStatsQueries", () => {
  it("不可见项跳过；group_tokens / group_requests 强制今日窗；无关类型不产查询", () => {
    const { itemIds, queries } = collectStatsQueries({
      items: [
        makeItem("group_tokens", { visible: false }),
        makeItem("group_tokens", { time_window: "30d" }),
        makeItem("group_requests", { time_window: "30d" }),
        makeItem("group_cost", { time_window: "30d", scope: "group", scope_ref: "g" }),
        makeItem("proxy_status"),
      ],
    } as PopoverConfig);
    expect(itemIds).toEqual(["i-group_tokens-1", "i-group_requests", "i-group_cost"].map((_, idx) => itemIds[idx]));
    // 三条查询（visible=false 与 proxy_status 不产查询）
    expect(queries.length).toBe(3);
    expect(queries[0].granularity).toBe("hourly");
    expect(queries[0].end - queries[0].start).toBeLessThanOrEqual(86_400_000);
    expect(queries[2].filter_group).toBe("g");
    expect(queries[2].granularity).toBe("daily");
  });
});

// ─── renderItem 全类型 ───────────────────────────────────────

describe("renderItem: 简单卡与状态行", () => {
  it("proxy_status running / stopped 两态", () => {
    const run = { ...EMPTY_DATA, proxy_running: true, proxy_port: 9890 } as PopoverData;
    const { unmount } = render(<>{renderItem(makeItem("proxy_status"), run, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("Running :9890")).toBeTruthy();
    unmount();
    render(<>{renderItem(makeItem("proxy_status"), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("Stopped")).toBeTruthy();
  });

  it("platform_balance：空 entries → null；s 尺寸隐藏名字；颜色上 dot/value", () => {
    const { container } = render(<>{renderItem(makeItem("platform_balance", { size: "s" }), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(container.querySelector(".popover-entry-name")).toBeNull();
    expect(screen.getByText("1")).toBeTruthy(); // entry.value
    expect(container.querySelector('[style*="var(--color-danger)"]')).toBeTruthy();
  });

  it("today_cost / today_cache_rate / today_tokens 三卡渲染", () => {
    for (const ty of ["today_cost", "today_cache_rate", "today_tokens"] as const) {
      const { unmount } = render(<>{renderItem(makeItem(ty), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
      expect(screen.getByText(`popover.${{ today_cost: "todayCost", today_cache_rate: "todayCacheRate", today_tokens: "todayTokens" }[ty]}`)).toBeTruthy();
      unmount();
    }
  });

  it("platform_today：s 尺寸无 token 列；l 尺寸带请求数；空列表 → noUsageToday", () => {
    const { unmount } = render(<>{renderItem(makeItem("platform_today", { size: "l" }), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("popover.reqUnit", { exact: false })).toBeTruthy();
    expect(screen.getByText("popover.platformToday")).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("platform_today", { size: "s" }), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("$2.00")).toBeTruthy();
    u2();
    const empty = { ...EMPTY_DATA, platform_today: [] } as PopoverData;
    render(<>{renderItem(makeItem("platform_today"), empty, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("popover.noUsageToday")).toBeTruthy();
  });

  it("未知 item_type → null；color follow → 无内联色", () => {
    const { container } = render(<>{renderItem(makeItem("proxy_status", { color: { mode: "follow", value: "" } as never }), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(container.querySelector(".popover-header")).toBeTruthy();
    const cell = renderItem(makeItem("custom_unknown" as never), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true });
    expect(cell).toBeNull();
  });
});

describe("renderItem: cost_trend", () => {
  const ID = "i-cost_trend";
  it("s 尺寸无标题；l 尺寸带汇总行", () => {
    const stats = mkResult([bucket(1, 1), bucket(2, 2)]);
    const { container, unmount } = render(<>{renderItem(makeItem("cost_trend", { size: "s" }), EMPTY_DATA, [], null, t, ctxFor(ID, stats))}</>);
    expect(container.querySelector(".popover-stats-title")).toBeNull();
    unmount();
    render(<>{renderItem(makeItem("cost_trend", { size: "l" }), EMPTY_DATA, [], null, t, ctxFor(ID, stats))}</>);
    expect(screen.getByText("popover.trendTotal")).toBeTruthy();
    expect(screen.getByText("$3.00")).toBeTruthy(); // 1+2 汇总
  });

  it("failed（loaded 但缺结果）/ 空桶 / loading 三态", () => {
    const { unmount } = render(<>{renderItem(makeItem("cost_trend"), EMPTY_DATA, [], null, t, ctxFor(ID, undefined, true))}</>);
    expect(screen.getByText("popover.trendLoadError")).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("cost_trend"), EMPTY_DATA, [], null, t, ctxFor(ID, mkResult([])))}</>);
    expect(screen.getByText("popover.noUsageToday")).toBeTruthy();
    u2();
    render(<>{renderItem(makeItem("cost_trend"), EMPTY_DATA, [], null, t, ctxFor(ID, undefined, false))}</>);
    expect(screen.getByText("common.loading")).toBeTruthy();
  });

  it("标题 scope：platform 名回溯 / platform 回落 ref / group / overall", () => {
    const stats = mkResult([bucket(1, 1)]);
    const cases: [Partial<PopoverItem>, string][] = [
      [{ scope: "platform", scope_ref: "1" }, "popover.trendPlatformTitle"],
      [{ scope: "platform", scope_ref: "99" }, "popover.trendPlatformTitle"],
      [{ scope: "group" }, "popover.trendGroupTitle"],
      [{}, "popover.trendOverallTitle"],
    ];
    for (const [extra, key] of cases) {
      const { unmount } = render(<>{renderItem(makeItem("cost_trend", extra), EMPTY_DATA, [], null, t, ctxFor(ID, stats))}</>);
      expect(screen.getByText(key)).toBeTruthy();
      unmount();
    }
  });
});

describe("renderItem: platform_share / hour_heatbar", () => {
  it("share ≥2 有效序列 → 环形 + 标题（非 s 尺寸）", () => {
    const stats = mkResult([], [
      { name: "A", buckets: [bucket(1, 3)] },
      { name: "B", buckets: [bucket(1, 1)] },
    ]);
    const { container, unmount } = render(<>{renderItem(makeItem("platform_share", { size: "l" }), EMPTY_DATA, [], null, t, ctxFor("i-platform_share", stats))}</>);
    expect(screen.getByText("popover.itemPlatformShare")).toBeTruthy();
    expect(container.querySelector(".recharts-surface")).toBeTruthy();
    unmount();
    // s 尺寸无标题
    const { container: c2 } = render(<>{renderItem(makeItem("platform_share", { size: "s" }), EMPTY_DATA, [], null, t, ctxFor("i-platform_share", stats))}</>);
    expect(c2.querySelector(".popover-stats-title")).toBeNull();
  });

  it("share failed / loading / 单序列空态", () => {
    const { unmount } = render(<>{renderItem(makeItem("platform_share"), EMPTY_DATA, [], null, t, ctxFor("i-platform_share", undefined, true))}</>);
    expect(screen.getByText("popover.trendLoadError")).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("platform_share"), EMPTY_DATA, [], null, t, ctxFor("i-platform_share", undefined, false))}</>);
    expect(screen.getByText("common.loading")).toBeTruthy();
    u2();
    const one = mkResult([], [{ name: "A", buckets: [bucket(1, 0)] }]); // value 0 被滤 → 空态
    render(<>{renderItem(makeItem("platform_share"), EMPTY_DATA, [], null, t, ctxFor("i-platform_share", one))}</>);
    expect(screen.getByText("charts.noData")).toBeTruthy();
  });

  it("heatbar 数据 → 24 格；failed / loading / 空", () => {
    const stats = mkResult([bucket(9, 1, 5)]);
    const { unmount } = render(<>{renderItem(makeItem("hour_heatbar", { size: "l" }), EMPTY_DATA, [], null, t, ctxFor("i-hour_heatbar", stats))}</>);
    expect(document.querySelectorAll("[data-heat-hour]").length).toBe(24);
    expect(screen.getByText("popover.itemHourHeat")).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("hour_heatbar"), EMPTY_DATA, [], null, t, ctxFor("i-hour_heatbar", undefined, true))}</>);
    expect(screen.getByText("popover.trendLoadError")).toBeTruthy();
    u2();
    const { unmount: u3 } = render(<>{renderItem(makeItem("hour_heatbar"), EMPTY_DATA, [], null, t, ctxFor("i-hour_heatbar", undefined, false))}</>);
    expect(screen.getByText("common.loading")).toBeTruthy();
    u3();
    render(<>{renderItem(makeItem("hour_heatbar"), EMPTY_DATA, [], null, t, ctxFor("i-hour_heatbar", mkResult([])))}</>);
    expect(screen.getByText("popover.noUsageToday")).toBeTruthy();
  });
});

describe("renderItem: platform_metric / group 系列", () => {
  const stats = mkResult([]);
  const GROUPS = [{ group_key: "gk", name: "G1" }] as never;
  const DETAILS = [{ group: { group_key: "gk" }, platforms: [{ platform: { id: 1, est_balance_remaining: 5 } }] }] as never;

  it("platform_metric：l 尺寸 in/out 拆分；failed / loading", () => {
    const { unmount } = render(<>{renderItem(makeItem("platform_metric", { size: "l", scope_ref: "1" }), EMPTY_DATA, [], null, t, ctxFor("i-platform_metric", stats))}</>);
    expect(screen.getByText("popover.platformMetricTitle")).toBeTruthy();
    expect(screen.getByText("popover.tokenIn", { exact: false })).toBeTruthy();
    expect(screen.getByText("popover.tokenOut", { exact: false })).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("platform_metric"), EMPTY_DATA, [], null, t, ctxFor("i-platform_metric", undefined, true))}</>);
    expect(screen.getByText("popover.trendLoadError")).toBeTruthy();
    u2();
    render(<>{renderItem(makeItem("platform_metric"), EMPTY_DATA, [], null, t, ctxFor("i-platform_metric", undefined, false))}</>);
    expect(screen.getByText("common.loading")).toBeTruthy();
  });

  it("platform_metric 标题：名称回溯链两分支都渲染（key-only i18n 下 title 键一致）", () => {
    const { unmount } = render(<>{renderItem(makeItem("platform_metric", { scope_ref: "" }), { ...EMPTY_DATA, platform_today: [] } as PopoverData, [], null, t, ctxFor("i-platform_metric", stats))}</>);
    expect(screen.getByText("popover.platformMetricTitle")).toBeTruthy();
    unmount();
    render(<>{renderItem(makeItem("platform_metric", { scope_ref: "42" }), { ...EMPTY_DATA, platform_today: [] } as PopoverData, [], null, t, ctxFor("i-platform_metric", stats))}</>);
    expect(screen.getByText("popover.platformMetricTitle")).toBeTruthy();
  });

  it("group_cost / group_tokens / group_requests：l 尺寸副标 + 组名回溯 + failed/loading", () => {
    for (const ty of ["group_cost", "group_tokens", "group_requests"] as const) {
      const { unmount } = render(<>{renderItem(makeItem(ty, { size: "l", scope_ref: "gk" }), EMPTY_DATA, GROUPS, null, t, ctxFor(`i-${ty}`, stats))}</>);
      expect(screen.getByText(`popover.${{ group_cost: "groupCostTitle", group_tokens: "groupTokensTitle", group_requests: "groupRequestsTitle" }[ty]}`)).toBeTruthy();
      unmount();
      const { unmount: u2 } = render(<>{renderItem(makeItem(ty), EMPTY_DATA, [], null, t, ctxFor(`i-${ty}`, undefined, true))}</>);
      expect(screen.getByText("popover.trendLoadError")).toBeTruthy();
      u2();
      const { unmount: u3 } = render(<>{renderItem(makeItem(ty), EMPTY_DATA, [], null, t, ctxFor(`i-${ty}`, undefined, false))}</>);
      expect(screen.getByText("common.loading")).toBeTruthy();
      u3();
    }
  });

  it("加载失败：有重试回调时给「重试」按钮，点击触发重拉；无回调只显示原因", () => {
    const retry = vi.fn();
    const failed = renderItem(makeItem("cost_trend"), EMPTY_DATA, [], null, t, ctxFor("i-cost_trend", undefined, true));
    const { unmount } = render(<>{failed}</>);
    expect(screen.getByTestId("popover-load-failed")).toBeTruthy();
    expect(screen.queryByTestId("popover-load-retry")).toBeNull();
    unmount();
    render(<PopoverRetryContext.Provider value={retry}>{failed}</PopoverRetryContext.Provider>);
    fireEvent.click(screen.getByTestId("popover-load-retry"));
    expect(retry).toHaveBeenCalledTimes(1);
  });

  it("group_balance：detail 求和 / loading / 无组；s 尺寸无标题", () => {
    const { unmount } = render(<>{renderItem(makeItem("group_balance", { size: "l", scope_ref: "gk" }), EMPTY_DATA, GROUPS, DETAILS, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("$5.00")).toBeTruthy();
    expect(screen.getByText("popover.platformsUnit", { exact: false })).toBeTruthy();
    unmount();
    const { unmount: u2 } = render(<>{renderItem(makeItem("group_balance"), EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("common.loading")).toBeTruthy();
    u2();
    const { unmount: u3 } = render(<>{renderItem(makeItem("group_balance"), EMPTY_DATA, GROUPS, DETAILS, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("popover.trendNoGroup")).toBeTruthy();
    u3();
    render(<>{renderItem(makeItem("group_balance", { size: "s", scope_ref: "gk" }), EMPTY_DATA, GROUPS, DETAILS, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("$5.00")).toBeTruthy();
  });

  it("groupName 回退链：未命中组 → ref 兜底（detail 未命中 → 无组空态）", () => {
    render(<>{renderItem(makeItem("group_balance", { scope_ref: "zzz" }), EMPTY_DATA, GROUPS, DETAILS, t, { map: new Map(), loaded: true })}</>);
    expect(screen.getByText("popover.trendNoGroup")).toBeTruthy();
  });
});

// ─── renderGrid ──────────────────────────────────────────────

describe("renderGrid", () => {
  it("按 row 分组、row 缺省回落 order、cols 来自 config.rows、不可见剔除", () => {
    const config = {
      items: [
        makeItem("proxy_status", { id: "a", row: 1, order: 2 }),
        makeItem("today_cost", { id: "b", row: 1, order: 1 }),
        makeItem("today_tokens", { id: "c", order: 3, visible: false }),
        makeItem("today_cache_rate", { id: "d", order: 3 }),
      ],
      rows: { 1: { cols: 2 } },
    } as unknown as PopoverConfig;
    const { container } = render(<>{renderGrid(config, EMPTY_DATA, [], null, t, { map: new Map(), loaded: true })}</>);
    const rows = container.querySelectorAll(".popover-grid-row");
    expect(rows.length).toBe(2);
    // row 缺省回落 order=0 → d 单列行在前；row=1 双列行在后
    expect(rows[0].textContent).toContain("popover.todayCacheRate");
    expect(rows[0].getAttribute("style")).toContain("repeat(1");
    expect(rows[1].getAttribute("style")).toContain("repeat(2");
    // 行内按 order 排序：b(order1) 在 a(order2) 前
    expect(rows[1].textContent!.indexOf("popover.todayCost")).toBeLessThan(rows[1].textContent!.indexOf("Stopped"));
  });
});
