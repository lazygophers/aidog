import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

const h = vi.hoisted(() => ({
  cfgGet: vi.fn(),
  cfgSet: vi.fn(),
  platformToday: vi.fn(),
  todayStats: vi.fn(),
  groupList: vi.fn(),
  groupDetailList: vi.fn(),
  platformList: vi.fn(),
  queryBatch: vi.fn(),
  onProxyLogUpdated: vi.fn(),
}));

vi.mock("react-i18next", () => ({
  useTranslation: () => ({
    t: (k: string, d?: string, o?: Record<string, unknown>) =>
      (d ?? k).replace(/\{\{(\w+)\}\}/g, (_, x: string) => String(o?.[x])),
  }),
}));
vi.mock("../../services/api", () => ({
  popoverConfigApi: {
    get: (...a: unknown[]) => h.cfgGet(...a),
    set: (...a: unknown[]) => h.cfgSet(...a),
    platformToday: (...a: unknown[]) => h.platformToday(...a),
  },
  trayConfigApi: { todayStats: (...a: unknown[]) => h.todayStats(...a) },
  groupApi: { list: (...a: unknown[]) => h.groupList(...a) },
  groupDetailApi: { list: (...a: unknown[]) => h.groupDetailList(...a) },
  platformApi: { list: (...a: unknown[]) => h.platformList(...a) },
  statsApi: { queryBatch: (...a: unknown[]) => h.queryBatch(...a) },
  onProxyLogUpdated: (...a: unknown[]) => h.onProxyLogUpdated(...a),
}));
vi.mock("../../components/PopoverCards", () => ({
  collectStatsQueries: (config: { items: Array<{ id: string }> }) => ({
    itemIds: config.items.map((i) => i.id),
    queries: config.items.map((i) => ({ itemId: i.id })),
  }),
}));
vi.mock("../../utils/displayCurrency", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../utils/displayCurrency")>();
  return { ...actual, useDisplayCurrency: () => ({}) };
});

import { usePopoverConfig } from "./usePopoverConfig";
import { formatMoney, formatPercent, formatNumber } from "../../utils/formatters";
import { ALL_ITEM_TYPES } from "./constants";

const mkItem = (id: string, row: number, order: number, extra: Record<string, unknown> = {}) => ({
  id,
  item_type: "today_cost",
  visible: true,
  order,
  row,
  size: "m",
  ...extra,
});

const PLATFORMS = [{ id: "p1", name: "P1" }];
const GROUPS = [{ group_key: "g1", name: "G1" }];

function setup(opts: {
  items?: ReturnType<typeof mkItem>[];
  rows?: Array<{ cols: number }>;
  platformToday?: unknown[];
  failLoad?: boolean;
  failGroupDetail?: boolean;
  failStats?: boolean;
  pendingStats?: boolean;
} = {}) {
  h.cfgGet.mockImplementation(() =>
    opts.failLoad ? Promise.reject(new Error("load")) : Promise.resolve({ items: opts.items ?? [], rows: opts.rows ?? [] }),
  );
  h.todayStats.mockResolvedValue({ tokens: 1000, cache_rate: 0.5, cost: 2, total_requests: 8 });
  h.platformToday.mockResolvedValue(opts.platformToday ?? []);
  h.groupList.mockResolvedValue(GROUPS);
  h.platformList.mockResolvedValue(PLATFORMS);
  if (opts.failGroupDetail) h.groupDetailList.mockRejectedValue(new Error("gd"));
  else h.groupDetailList.mockResolvedValue([{ group_key: "g1", balance: 9 }]);
  if (opts.pendingStats) h.queryBatch.mockReturnValue(new Promise(() => {}));
  else if (opts.failStats) h.queryBatch.mockRejectedValue(new Error("stats"));
  else h.queryBatch.mockResolvedValue([{ calls: 1 }, { calls: 2 }]);
  return renderHook(() => usePopoverConfig() as unknown as Record<string, unknown>);
}

let errSpy: ReturnType<typeof vi.spyOn>;

beforeEach(() => {
  vi.clearAllMocks();
  errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
});

afterEach(() => {
  errSpy.mockRestore();
});

const loaded = async (r: ReturnType<typeof setup>) => {
  await waitFor(() => expect(r.result.current.loading).toBe(false));
};

describe("usePopoverConfig 初始加载", () => {
  it("成功加载：config 规整、groups/platforms/todayStats 就位，groupDetails 独立兜底", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], rows: [{ cols: 2 }] });
    await loaded(r);
    const d = r.result.current;
    expect(d.config).toEqual({ items: [{ ...mkItem("a", 0, 0), row: 0, order: 0 }], rows: [{ cols: 2 }] });
    expect(d.groups).toEqual(GROUPS);
    expect(d.platforms).toEqual(PLATFORMS);
    expect(d.todayStats).toEqual({ tokens: 1000, cache_rate: 0.5, cost: 2, total_requests: 8 });
    expect(d.groupDetails).toEqual([{ group_key: "g1", balance: 9 }]);
    expect(d.loading).toBe(false);
    expect(d.message).toBe("");
    // availableTypes：已用的 today_cost 被剔除，多实例类型保留
    const avail = d.availableTypes as string[];
    expect(avail).not.toContain("today_cost");
    expect(avail).toContain("cost_trend");
    expect(avail.length).toBe(ALL_ITEM_TYPES.length - 1);
    // rows 元数据 → colsForRow
    expect(d.colsForRow(0)).toBe(2);
    expect(d.colsForRow(5)).toBe(1);
    expect(errSpy).not.toHaveBeenCalled();
  });

  it("加载失败：console.error + loading 结束，config 保持空", async () => {
    const r = setup({ failLoad: true });
    await loaded(r);
    expect(errSpy).toHaveBeenCalled();
    expect(r.result.current.config).toEqual({ items: [], rows: [] });
  });

  it("groupDetails 失败兜底为空数组", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], failGroupDetail: true });
    await loaded(r);
    await waitFor(() => expect(r.result.current.groupDetails).toEqual([]));
  });

  it("订阅 proxy_log 更新（1000ms 防抖），触发即刷新今日统计；卸载退订", async () => {
    h.onProxyLogUpdated.mockImplementation(() => () => {});
    const r = setup({ items: [mkItem("a", 0, 0)] });
    await loaded(r);
    expect(h.onProxyLogUpdated).toHaveBeenCalledTimes(1);
    expect(h.onProxyLogUpdated.mock.calls[0][1]).toBe(1000);
    const cb = h.onProxyLogUpdated.mock.calls[0][0] as () => void;
    const before = h.todayStats.mock.calls.length;
    // 刷新成功路径
    cb();
    await waitFor(() => expect(h.todayStats.mock.calls.length).toBe(before + 1));
    // 刷新失败静默
    h.todayStats.mockRejectedValueOnce(new Error("refresh"));
    cb();
    await waitFor(() => expect(h.todayStats.mock.calls.length).toBe(before + 2));
    await act(async () => {});
    expect(errSpy).not.toHaveBeenCalled();
    r.unmount();
  });
});

describe("usePopoverConfig 统计预览", () => {
  it("有卡片时批量拉取并按 itemId 建 map", async () => {
    const r = setup({ items: [mkItem("a", 0, 0), mkItem("b", 0, 1)] });
    await loaded(r);
    await waitFor(() => expect((r.result.current.statsCtx as { loaded: boolean }).loaded).toBe(true));
    expect(h.queryBatch).toHaveBeenCalledTimes(1);
    expect((h.queryBatch.mock.calls[0][0] as unknown[]).length).toBe(2);
    const ctx = r.result.current.statsCtx as { map: Map<string, unknown>; loaded: boolean };
    expect(ctx.loaded).toBe(true);
    expect(ctx.map.get("a")).toEqual({ calls: 1 });
    expect(ctx.map.get("b")).toEqual({ calls: 2 });
  });

  it("批量拉取失败：loaded 置 true，不炸", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], failStats: true });
    await loaded(r);
    await waitFor(() => expect((r.result.current.statsCtx as { loaded: boolean }).loaded).toBe(true));
    expect((r.result.current.statsCtx as { map: Map<string, unknown> }).map.size).toBe(0);
  });

  it("卸载后迟到的批量结果被丢弃（cancelled 分支）", async () => {
    let resolveBatch!: (v: unknown) => void;
    h.queryBatch.mockReturnValue(new Promise((res) => { resolveBatch = res; }));
    const r = setup({ items: [mkItem("a", 0, 0)] });
    await loaded(r);
    expect(h.queryBatch).toHaveBeenCalledTimes(1);
    r.unmount();
    resolveBatch([{ calls: 1 }]);
    await act(async () => {});
  });
});

describe("usePopoverConfig 操作", () => {
  it("toggleVisible / removeItem / updateItem 持久化并更新本地 config", async () => {
    const r = setup({ items: [mkItem("a", 0, 0), mkItem("b", 0, 1)] });
    await loaded(r);
    act(() => (r.result.current.toggleVisible as (id: string) => void)("a"));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(1));
    const [arg1] = h.cfgSet.mock.calls[0] as [{ items: Array<{ id: string; visible: boolean }> }];
    expect(arg1.items.find((i) => i.id === "a")!.visible).toBe(false);
    expect(arg1.items.find((i) => i.id === "b")!.visible).toBe(true);

    act(() => (r.result.current.updateItem as (id: string, p: unknown) => void)("b", { size: "l" }));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(2));
    const [arg2] = h.cfgSet.mock.calls[1] as [{ items: Array<{ id: string; size: string }> }];
    expect(arg2.items.find((i) => i.id === "b")!.size).toBe("l");

    act(() => (r.result.current.removeItem as (id: string) => void)("a"));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(3));
    const [arg3] = h.cfgSet.mock.calls[2] as [{ items: Array<{ id: string }> }];
    expect(arg3.items.map((i) => i.id)).toEqual(["b"]);
    expect((r.result.current.config as { items: Array<{ id: string }> }).items.map((i) => i.id)).toEqual(["b"]);
  });

  it("persist 失败：console.error + message 记录错误", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)] });
    await loaded(r);
    h.cfgSet.mockRejectedValue(new Error("save-fail"));
    act(() => (r.result.current.removeItem as (id: string) => void)("a"));
    await waitFor(() => expect(r.result.current.message).toContain("save-fail"));
    expect(errSpy).toHaveBeenCalled();
  });

  it("addItem：新项追加到新行并关闭添加菜单", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], rows: [{ cols: 1 }] });
    await loaded(r);
    act(() => (r.result.current.addItem as (t: string) => void)("cost_trend"));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(1));
    const [arg] = h.cfgSet.mock.calls[0] as [{ items: unknown[]; rows: Array<{ cols: number }> }];
    expect(arg.items.length).toBe(2);
    expect(arg.rows.length).toBe(2);
    const added = arg.items[1] as { row: number; item_type: string };
    expect(added.row).toBe(1);
    expect(added.item_type).toBe("cost_trend");
    expect(r.result.current.showAddMenu).toBe(false);
  });

  it("setRowCols 修改指定行列数", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], rows: [{ cols: 1 }] });
    await loaded(r);
    act(() => (r.result.current.setRowCols as (row: number, cols: number) => void)(0, 3));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(1));
    const [arg] = h.cfgSet.mock.calls[0] as [{ rows: Array<{ cols: number }> }];
    expect(arg.rows).toEqual([{ cols: 3 }]);
  });

  it("showLayoutHint 写入提示 message", async () => {
    const r = setup();
    await loaded(r);
    act(() => (r.result.current.showLayoutHint as () => void)());
    expect(r.result.current.message).toContain("Tip:");
  });
});

const dragCfg = { items: [mkItem("a", 0, 0), mkItem("b", 0, 1), mkItem("c", 1, 0)], rows: [{ cols: 1 }, { cols: 1 }] };
const ev = (active: string, over?: string) => ({ active: { id: active }, over: over ? { id: over } : null }) as never;

describe("usePopoverConfig 拖拽", () => {
  it("dragStart 记录 activeId 与 activeItem", async () => {
    const r = setup(dragCfg);
    await loaded(r);
    act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("a")));
    expect(r.result.current.activeId).toBe("a");
    expect((r.result.current.activeItem as { id: string } | null)?.id).toBe("a");
  });

  it("handleDragOver 跨行迁移（beforeId 落点）", async () => {
    const r = setup(dragCfg);
    await loaded(r);
    act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("a")));
    act(() => (r.result.current.handleDragOver as (e: never) => void)(ev("a", "c")));
    const items = (r.result.current.config as { items: Array<{ id: string; row: number }> }).items;
    expect(items.find((i) => i.id === "a")!.row).toBe(1);
  });

  it("handleDragOver 行内 / 无 over / 未知 id / 同行同 id 均不动", async () => {
    const r = setup(dragCfg);
    await loaded(r);
    const rowsOf = () =>
      Object.fromEntries(
        (r.result.current.config as { items: Array<{ id: string; row: number }> }).items.map((i) => [i.id, i.row]),
      );
    act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("a")));
    act(() => (r.result.current.handleDragOver as (e: never) => void)(ev("a")));
    expect(rowsOf()).toEqual({ a: 0, b: 0, c: 1 }); // 同行且 beforeId === activeId → 原样
    act(() => (r.result.current.handleDragOver as (e: never) => void)(ev("a", "b")));
    expect(rowsOf()).toEqual({ a: 0, b: 0, c: 1 }); // 行内 → 不抖动
    act(() => (r.result.current.handleDragOver as (e: never) => void)(ev("a", undefined)));
    expect(rowsOf()).toEqual({ a: 0, b: 0, c: 1 });
    act(() => (r.result.current.handleDragOver as (e: never) => void)(ev("a", "zzz")));
    expect(rowsOf()).toEqual({ a: 0, b: 0, c: 1 });
  });

  it("handleDragEnd：row-N 容器 id 落行、item id 落位、无 over / 同 id / 未知 id / 未知 active 原样持久化", async () => {
    const r = setup(dragCfg);
    await loaded(r);
    act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("a")));
    act(() => (r.result.current.handleDragEnd as (e: never) => void)(ev("a", "row-1")));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(1));
    const [next] = h.cfgSet.mock.calls[0] as [{ items: Array<{ id: string; row: number }> }];
    expect(next.items.find((i) => i.id === "a")!.row).toBe(1);

    for (const over of [undefined, "b", "row-junk", "zzz"]) {
      act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("b")));
      act(() => (r.result.current.handleDragEnd as (e: never) => void)(ev("b", over)));
    }
    // active 未知的 dragEnd：moveItemToRow 的 !active 分支
    act(() => (r.result.current.handleDragEnd as (e: never) => void)(ev("zzz", "b")));
    await act(async () => {});
    const state = (r.result.current.config as { items: Array<{ id: string; row: number }> }).items;
    expect(state.find((i) => i.id === "b")!.row).toBe(0);
  });

  it("handleDragEnd 指定 item 前插入（bi>=0 分支）", async () => {
    const r = setup(dragCfg);
    await loaded(r);
    act(() => (r.result.current.handleDragStart as (e: never) => void)(ev("a")));
    act(() => (r.result.current.handleDragEnd as (e: never) => void)(ev("a", "c")));
    await waitFor(() => expect(h.cfgSet).toHaveBeenCalledTimes(1));
    const [next] = h.cfgSet.mock.calls[0] as [{ items: Array<{ id: string; order: number; row: number }> }];
    const a = next.items.find((i) => i.id === "a")!;
    expect(a.row).toBe(1);
    expect(a.order).toBe(0); // 排在 c 前
    expect(next.items.find((i) => i.id === "c")!.order).toBe(1);
  });
});

describe("usePopoverConfig 预览文本", () => {
  it("previewValue 覆盖全部卡型", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)], platformToday: [{ platform: "x" }, { platform: "y" }] });
    await loaded(r);
    const pv = r.result.current.previewValue as (t: string) => string;
    const s = { tokens: 1000, cache_rate: 0.5, cost: 2, total_requests: 8 };
    expect(pv("proxy_status")).toBe("Running :port");
    expect(pv("platform_balance")).toBe("(columns from tray config)");
    expect(pv("today_cost")).toBe(formatMoney(s.cost));
    expect(pv("today_cache_rate")).toBe(formatPercent(s.cache_rate, 0));
    expect(pv("today_tokens")).toBe(`${formatNumber(s.tokens)} tok`);
    expect(pv("platform_today")).toBe("2 platforms");
    expect(pv("cost_trend")).toBe("Cost curve (Last 7 days)");
    expect(pv("platform_share")).toBe("Platform share");
    expect(pv("hour_heatbar")).toBe("Today's activity");
    expect(pv("platform_metric")).toBe("Platform Metric");
    expect(pv("group_cost")).toBe("Group Cost");
    expect(pv("group_tokens")).toBe("Group Tokens Today");
    expect(pv("group_requests")).toBe("Group Requests Today");
    expect(pv("group_balance")).toBe("Group Balance");
  });

  it("todayStats 缺省时用零值兜底；platform_today 空提示", async () => {
    const r = setup({ failLoad: true });
    await loaded(r);
    const pv = r.result.current.previewValue as (t: string) => string;
    expect(pv("today_cost")).toBe(formatMoney(0));
    expect(pv("today_cache_rate")).toBe(formatPercent(0, 0));
    expect(pv("today_tokens")).toBe(`${formatNumber(0)} tok`);
    expect(pv("platform_today")).toBe("No usage today");
  });
});

describe("usePopoverConfig 配置摘要", () => {
  it("trendSummary：platform / group / overall 三种 scope，命中与兜底", async () => {
    const r = setup({ items: [mkItem("a", 0, 0)] });
    await loaded(r);
    const ts = r.result.current.trendSummary as (i: Record<string, unknown>) => string;
    expect(ts({ item_type: "cost_trend", scope: "platform", scope_ref: "p1", time_window: "today" })).toBe("P1 · Today");
    expect(ts({ item_type: "cost_trend", scope: "platform", scope_ref: "missing" })).toBe("Platform · Last 7 days");
    expect(ts({ item_type: "cost_trend", scope: "group", scope_ref: "g1", time_window: "30d" })).toBe("G1 · Last 30 days");
    expect(ts({ item_type: "cost_trend", scope: "group", scope_ref: "missing" })).toBe("Group · Last 7 days");
    expect(ts({ item_type: "cost_trend" })).toBe("Overall · Last 7 days");
    // group_balance 只显示 scope 标签
    expect(ts({ item_type: "group_balance", scope: "group", scope_ref: "g1", time_window: "today" })).toBe("G1");
  });
});
