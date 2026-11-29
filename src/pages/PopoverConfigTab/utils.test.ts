import { describe, it, expect } from "vitest";
import { makeItem, effRow, normalizeConfig } from "./utils";
import type { PopoverItem } from "../../services/api";

const platforms = [{ id: 7, name: "P7" }] as never[];
const groups = [{ group_key: "k1", name: "G1" }] as never[];

describe("makeItem", () => {
  it("cost_trend → overall scope + 7d window", () => {
    const it1 = makeItem("cost_trend", 3, 1, platforms, groups);
    expect(it1.scope).toBe("overall");
    expect(it1.scope_ref).toBeNull();
    expect(it1.time_window).toBe("7d");
    expect(it1.visible).toBe(true);
    expect(it1.size).toBe("m");
    expect(it1.id).toMatch(/^popover-cost_trend-/);
  });

  it("platform_share → 7d without scope", () => {
    const it1 = makeItem("platform_share", 0, 0, platforms, groups);
    expect(it1.time_window).toBe("7d");
    expect(it1.scope).toBeUndefined();
  });

  it("hour_heatbar → today", () => {
    expect(makeItem("hour_heatbar", 0, 0, platforms, groups).time_window).toBe("today");
  });

  it("platform_metric → first platform id as scope_ref, null when none", () => {
    const it1 = makeItem("platform_metric", 0, 0, platforms, groups);
    expect(it1.scope).toBe("platform");
    expect(it1.scope_ref).toBe("7");
    expect(it1.time_window).toBe("today");
    expect(makeItem("platform_metric", 0, 0, [], groups).scope_ref).toBeNull();
  });

  it("group_cost / group_balance use first group_key", () => {
    const c = makeItem("group_cost", 0, 0, platforms, groups);
    expect(c.scope).toBe("group");
    expect(c.scope_ref).toBe("k1");
    expect(c.time_window).toBe("7d");
    const b = makeItem("group_balance", 0, 0, platforms, groups);
    expect(b.scope_ref).toBe("k1");
    expect(b.time_window).toBeUndefined();
  });

  it("other group types → today window", () => {
    expect(makeItem("group_tokens", 0, 0, platforms, groups).time_window).toBe("today");
  });

  it("plain base type carries no scope/window", () => {
    const it1 = makeItem("proxy_status", 2, 5, platforms, groups);
    expect(it1.scope).toBeUndefined();
    expect(it1.time_window).toBeUndefined();
    expect(it1.order).toBe(2);
    expect(it1.row).toBe(5);
  });
});

describe("effRow", () => {
  it("falls back to order when row is undefined", () => {
    expect(effRow({ order: 4 } as PopoverItem)).toBe(4);
    expect(effRow({ order: 4, row: 2 } as PopoverItem)).toBe(2);
  });
});

describe("normalizeConfig", () => {
  const mk = (id: string, row: number | undefined, order: number): PopoverItem =>
    ({ id, item_type: "today_cost", visible: true, order, row, size: "m" } as PopoverItem);

  it("compacts rows from 0, sorts items by order, rewrites row/order, idempotent", () => {
    const items = [mk("b", 5, 1), mk("a", 5, 0), mk("c", 2, 9)];
    const cfg = normalizeConfig(items, [{ cols: 3 }, { cols: 2 }, { cols: 9 }]);
    expect(cfg.items.map(i => [i.id, i.row, i.order])).toEqual([
      ["c", 0, 0], ["a", 1, 0], ["b", 1, 1],
    ]);
    expect(cfg.rows.map(r => r.cols)).toEqual([9, 1]); // 旧行号 2 的 cols=9；旧行号 5 无 meta 缺省 1
    expect(normalizeConfig(cfg.items, cfg.rows)).toEqual(cfg);
  });

  it("rows without meta default cols=1", () => {
    const cfg = normalizeConfig([mk("a", 0, 0)], undefined);
    expect(cfg.rows).toEqual([{ cols: 1 }]);
  });
});
