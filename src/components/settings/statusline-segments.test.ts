// statusline-segments 数据表全覆盖：每条 SEGMENT_DEFS 的 toPreview + defaultOptions（含 getter）、
// omitLocalizedDefaultPrefix 全分支、派生常量。纯数据无 DOM。
import { describe, it, expect } from "vitest";
import {
  omitLocalizedDefaultPrefix,
  SEGMENT_DEFS,
  SEGMENT_DEF_MAP,
  SEGMENT_CATEGORIES,
  DEFAULT_SEGMENTS,
  DEFAULT_SUBAGENT_SEGMENTS,
  STATUSLINE_DATA_FIELDS,
  VALUE_COLORABLE,
  GROUP_SEG_TYPES,
  type SegmentType,
} from "./statusline-segments";

describe("SEGMENT_DEFS 表完整性", () => {
  it("每条 def 的 toPreview(defaultOptions) 都能出非空预览（getter defaultOptions 也求值）", () => {
    for (const def of SEGMENT_DEFS) {
      const preview = def.toPreview(def.defaultOptions);
      expect(typeof preview, `type=${def.type}`).toBe("string");
      expect(preview.length, `type=${def.type}`).toBeGreaterThan(0);
      expect(SEGMENT_DEF_MAP.get(def.type)).toBe(def);
    }
  });

  it("SEGMENT_DEFS 覆盖全部 SegmentType 词表（type 无孤儿）", () => {
    const defTypes = new Set(SEGMENT_DEFS.map((d) => d.type));
    // 词表是闭集：所有分类里引用的 type 都有 def
    for (const cat of SEGMENT_CATEGORIES) {
      for (const ty of cat.types) expect(defTypes.has(ty as SegmentType), ty).toBe(true);
    }
    // 默认布局引用的 type 都有 def
    for (const seg of [...DEFAULT_SEGMENTS, ...DEFAULT_SUBAGENT_SEGMENTS]) {
      expect(defTypes.has(seg.type), seg.type).toBe(true);
    }
  });

  it("VALUE_COLORABLE / GROUP_SEG_TYPES 成员都在 def 表中", () => {
    const defTypes = new Set(SEGMENT_DEFS.map((d) => d.type));
    for (const ty of VALUE_COLORABLE) expect(defTypes.has(ty), ty).toBe(true);
    for (const ty of GROUP_SEG_TYPES) expect(defTypes.has(ty), ty).toBe(true);
  });

  it("分类清单 id/label 齐全，STATUSLINE_DATA_FIELDS 每组字段非空", () => {
    expect(SEGMENT_CATEGORIES.length).toBeGreaterThan(0);
    for (const cat of SEGMENT_CATEGORIES) {
      expect(cat.id.length).toBeGreaterThan(0);
      expect(cat.types.length).toBeGreaterThan(0);
    }
    for (const g of STATUSLINE_DATA_FIELDS) {
      expect(g.fields.length).toBeGreaterThan(0);
      for (const f of g.fields) {
        expect(f.key.length).toBeGreaterThan(0);
        expect(f.desc.length).toBeGreaterThan(0);
      }
    }
  });
});

describe("toPreview 分支覆盖（每条 def 逐分支喂选项）", () => {
  const byType = (ty: SegmentType) => SEGMENT_DEF_MAP.get(ty)!;

  it("model: short / full", () => {
    expect(byType("model").toPreview({ format: "full" })).toBe("claude-sonnet-4-6");
    expect(byType("model").toPreview({})).toBe("Opus");
  });

  it("context-bar: 缺省 width / filled / empty 各分支", () => {
    expect(byType("context-bar").toPreview({})).toContain("65%");
    expect(byType("context-bar").toPreview({ width: 4, filled: "#", empty: "-" })).toBe("###- 65%");
  });

  it("git: showRepo 两种", () => {
    expect(byType("git").toPreview({ showRepo: true })).toContain("/");
    expect(byType("git").toPreview({})).not.toContain("/");
  });

  it("cost: showDuration 两种", () => {
    expect(byType("cost").toPreview({ showDuration: true })).toContain("155s");
    expect(byType("cost").toPreview({ showDuration: false })).toBe("$0.12");
  });

  it("rate-limits: both / 5h / 7d", () => {
    expect(byType("rate-limits").toPreview({ windows: "both" })).toContain("5h");
    expect(byType("rate-limits").toPreview({ windows: "5h" })).toBe("5h:23%");
    expect(byType("rate-limits").toPreview({ windows: "7d" })).toBe("7d:41%");
  });

  it("separator: char 串与非串", () => {
    expect(byType("separator").toPreview({ char: "|" })).toBe("|");
    expect(byType("separator").toPreview({ char: 3 })).toBe("·");
  });

  it("group-balance / group-window-cost / group-cache: prefix 缺省走 PREFIX", () => {
    for (const ty of ["group-balance", "group-window-cost", "group-cache"] as const) {
      const d = byType(ty);
      expect(d.toPreview({})).not.toBe("");
      expect(d.toPreview({ prefix: "P" })).toContain("P");
    }
  });

  it("group-tokens: prefix 缺省空串", () => {
    expect(byType("group-tokens").toPreview({})).toBe("1.2M");
  });

  it("context-tokens: mode sum/split × abbrev", () => {
    const d = byType("context-tokens");
    expect(d.toPreview({ mode: "sum", abbrev: true })).toBe("101.9K");
    expect(d.toPreview({ mode: "sum", abbrev: false })).toBe("101900");
    expect(d.toPreview({ mode: "split", abbrev: true })).toBe("89.5K/12.4K");
    expect(d.toPreview({ mode: "split", abbrev: false })).toBe("89500/12400");
  });

  it("context-max abbrev 两种", () => {
    expect(byType("context-max").toPreview({ abbrev: true })).toBe("200K");
    expect(byType("context-max").toPreview({ abbrev: false })).toBe("200000");
  });

  it("context-cache: hitrate / tokens × abbrev", () => {
    const d = byType("context-cache");
    expect(d.toPreview({ mode: "hitrate" })).toContain("13.3578%");
    expect(d.toPreview({ mode: "tokens", abbrev: true })).toBe("w20K r12.1K");
    expect(d.toPreview({ mode: "tokens", abbrev: false })).toBe("w20000 r12100");
  });

  it("rate-limit-5h / 7d / spend-limit: showReset / showAmount 分支", () => {
    expect(byType("rate-limit-5h").toPreview({ showReset: true })).toContain("(128m)");
    expect(byType("rate-limit-5h").toPreview({})).not.toContain("(");
    expect(byType("rate-limit-7d").toPreview({ showReset: true })).toContain("(40h)");
    const sl = byType("spend-limit");
    expect(sl.toPreview({ showReset: true, showAmount: true })).toContain("$314.12");
    expect(sl.toPreview({})).not.toContain("$");
  });

  it("session-duration / api-duration: human / ms", () => {
    expect(byType("session-duration").toPreview({ format: "ms" })).toBe("285000ms");
    expect(byType("session-duration").toPreview({ format: "human" })).toBe("4m45s");
    expect(byType("api-duration").toPreview({ format: "ms" })).toBe("15300ms");
    expect(byType("api-duration").toPreview({ format: "human" })).toBe("15s");
  });

  it("cwd / project-dir / transcript-path: basename / full", () => {
    for (const ty of ["cwd", "project-dir", "transcript-path"] as const) {
      expect(byType(ty).toPreview({ format: "full" })).toMatch(/^\//);
      expect(byType(ty).toPreview({ format: "basename" })).not.toMatch(/^\//);
    }
  });

  it("session-id truncate 两种", () => {
    expect(byType("session-id").toPreview({ truncate: true })).toBe("abc123xy");
    expect(byType("session-id").toPreview({ truncate: false })).toBe("abc123xyz789");
  });

  it("thinking / token-warn / fast-mode: label 缺省与覆盖", () => {
    expect(byType("thinking").toPreview({ label: "deep" })).toBe("deep");
    expect(byType("thinking").toPreview({})).toBe("thinking");
    expect(byType("token-warn").toPreview({})).toBe("⚠200k");
    expect(byType("fast-mode").toPreview({})).toBe("fast");
  });

  it("prompt-cache: 六种 mode + 未知回落", () => {
    const d = byType("prompt-cache");
    for (const mode of ["hitrate", "warm", "ttl", "misses", "recache", "cause"] as const) {
      expect(d.toPreview({ mode })).not.toBe("");
    }
    expect(d.toPreview({ mode: "nope" })).not.toBe("");
    expect(d.toPreview({ mode: undefined, prefix: "" })).not.toBe("");
  });

  it("custom: expr 缺省与覆盖", () => {
    expect(byType("custom").toPreview({ expr: ".x" })).toBe("<.x>");
    expect(byType("custom").toPreview({})).toContain(".model.display_name");
  });

  it("pr-number / cost-usd / version: prefix 覆盖与缺省", () => {
    expect(byType("pr-number").toPreview({ prefix: "#" })).toBe("#123");
    expect(byType("pr-number").toPreview({})).toBe("#123");
    expect(byType("cost-usd").toPreview({})).toBe("$0.12");
    expect(byType("version").toPreview({ prefix: "" })).toBe("2.1.90");
  });

  it("context-pct / effort / vim 等固定预览", () => {
    expect(byType("context-pct").toPreview({})).toBe("65%");
    expect(byType("effort").toPreview({})).toBe("high");
    expect(byType("vim").toPreview({})).toBe("NORMAL");
    expect(byType("agent-badge").toPreview({})).toBe("[Agent·●·Opus]");
  });
});

describe("omitLocalizedDefaultPrefix", () => {
  const balancePrefix = SEGMENT_DEF_MAP.get("group-balance")!.defaultOptions.prefix;

  it("prefix 缺省 → 原样返回", () => {
    const opts = { mode: "hitrate" };
    expect(omitLocalizedDefaultPrefix(opts, { prefix: balancePrefix })).toBe(opts);
  });

  it("prefix 与 defaults.prefix 不同（用户改过）→ 原样保留", () => {
    const opts = { prefix: "-custom-" };
    expect(omitLocalizedDefaultPrefix(opts, { prefix: "other" })).toBe(opts);
  });

  it("prefix 等于语言化默认 → 剥掉", () => {
    const rest = omitLocalizedDefaultPrefix({ prefix: balancePrefix, mode: "x" }, { prefix: balancePrefix });
    expect(rest).toEqual({ mode: "x" });
    expect("prefix" in rest).toBe(false);
  });

  it("prefix 等于 defaults 但不是任何语言化前缀 → 原样保留", () => {
    const opts = { prefix: "Balance ", mode: "x" };
    // defaults.prefix 恰好同串但 PREFIX 表里无此值（当前语言非英文时）才命中此分支；
    // 直接构造：defaults.prefix 与 opts.prefix 相同且不在 PREFIX 输出集合里
    const out = omitLocalizedDefaultPrefix(opts, { prefix: opts.prefix });
    expect(out).toBe(opts);
  });

  it("用户清空成空串且 defaults 同为空串 → 保留空串（非 PREFIX 值）", () => {
    const opts = { prefix: "" };
    expect(omitLocalizedDefaultPrefix(opts, { prefix: "" })).toBe(opts);
  });
});
