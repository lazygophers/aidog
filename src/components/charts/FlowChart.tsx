// FlowChart — 任意列数的桑基流向图（请求流向票 04；首页票 05 复用）。
// 每列 Top 6 + 「其他」；节点高度 ∝ 度量值，连线宽度 ∝ 流量并在节点处对齐堆叠；值为 0 的节点/连线不画。
// 行是扁平记录：columns[i].key 取节点 id，row[metric] 取数值。
// 动效：入场左→右依次展开、度量切换平滑过渡（JS 补间，WebKit 不支持 CSS `d` 过渡）、hover 高亮整条链路 + 数值 tooltip、空心小点沿连线中线流动（避开标签底块；reduced-motion 不渲染）。
// 标签完整显示（名称 + 数值 · 占比），不截断：列间距按本列标签宽度自适应；容器略窄时整图缩放放进容器，窄太多才图内横向滚动。
import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { formatMoney, formatNumber } from "../../utils/formatters";

export type FlowMetric = "tokens" | "requests" | "cost";
export type FlowChartRow = Record<string, string | number>;
export interface FlowChartColumn {
  key: string;
  title: string;
  /** 节点 id → 显示名；缺省原样显示 id（空 id 显示「未指定」）。 */
  labelOf?: (id: string) => string;
}
export interface FlowChartProps {
  columns: FlowChartColumn[];
  rows: FlowChartRow[];
  metric: FlowMetric;
  /** 标签底色块与光点填充色，应与所在卡片底色一致；缺省 var(--card)。 */
  surface?: string;
  /** 最高一列的绘图高度（px），缺省 INNER_H；首页整行流向图用较矮值。 */
  innerH?: number;
  /** 给出时整图高度（含小节点标签）压在 innerH 内，色带按比例收窄；收到此值仍放不下，就撑高父容器，不溢出。 */
  minInnerH?: number;
}

const TOP_N = 6;
const OTHER = "__other__";
const GAP_MIN = 110; // 相邻列节点左缘最小间距（标签更窄时的下限）
const NODE_W = 10;
const LABEL_PAD = 6; // 节点条右缘到标签起点
const LABEL_GAP = 6; // 标签右端到下一列节点左缘的空隙
const TOP = 22; // 列标题高度
const BOTTOM = 8; // 底边留白
const INNER_H = 260; // 最高一列的绘图高度
const NODE_GAP = 6; // 相邻节点「标签占位」之间的最小空隙；标签占位高 = max(节点高, 标签块高)，相邻标签不纵向互碰
const LINE_H = 16; // 标签行高（字号 14）
const WRAP_W = 160; // 名称折行宽度：超过则在分隔符处折成多行（完整显示，不截断）
const ONE_LINE_W = 185; // 小节点单行式（名称 + 值 · 占比）允许的最大宽度，超过改叠成多行
const MIN_H = 3;
const FIT_MIN = 0.85; // 容器宽 ≥ 图自然宽 85% 时整图缩放放进容器（字号最小约 12px），更窄才横向滚动
const DUR = 450;
const STAGGER = 140;
const TOKEN_COLORS = ["var(--chart-1)", "var(--chart-3)", "var(--chart-4)", "var(--chart-2)"];
const OTHER_COLOR = "var(--text-tertiary)";

/** 占比文案：1 位小数，(0, 0.1) 兜底 `<0.1%`。 */
export function formatPct(p: number): string {
  return p > 0 && p < 0.1 ? "<0.1%" : `${p.toFixed(1)}%`;
}

// 标签宽度估算（mono 14px ≈ 0.6em/字符，CJK ≈ 1em）：用来给每列算出放得下完整标签的间距。
// 名称走无衬线粗体（拉丁 ≈7.5px/字符，估算留 4% 余量取 7.8，CJK 14px），数值走等宽（8.4px/字符）。
const SANS_NAME = '"Geist Variable","PingFang SC","Hiragino Sans GB","Microsoft YaHei",system-ui,sans-serif';
const nameW = (s: string) => [...s].reduce((w, ch) => w + (ch.charCodeAt(0) > 0x2e7f ? 14 : 7.8), 0);
const monoW = (s: string) => [...s].reduce((w, ch) => w + (ch.charCodeAt(0) > 0x2e7f ? 14 : 8.4), 0);

/** 名称折行：在分隔符（- _ / . 空格 ·）后断开贪心装行，单段仍超宽时按字符切；返回至少 1 行。 */
export function wrapName(s: string, maxW: number): string[] {
  if (nameW(s) <= maxW) return [s];
  const toks = s.match(/[^-_/.\s·（(]+[-_/.\s·）)]*|[-_/.\s·（(）)]+/g) ?? [s];
  const lines: string[] = [];
  let cur = "";
  const push = (t: string) => {
    for (const ch of [...t]) {
      if (cur && nameW(cur + ch) > maxW) { lines.push(cur); cur = ""; }
      cur += ch;
    }
  };
  for (const tk of toks) {
    if (cur && nameW(cur + tk) > maxW) {
      if (nameW(tk) <= maxW) { lines.push(cur); cur = tk; } else push(tk);
    } else cur += tk;
  }
  if (cur) lines.push(cur);
  return lines;
}

/** 带状路径：上下两条三次贝塞尔边（控制点取水平间距 50%）+ 首尾闭合；入口/出口与节点条边缘对齐。 */
const ribbon = (x1: number, x2: number, ya: number, yb: number, w: number) => {
  const m = (x1 + x2) / 2, h = w / 2;
  return `M ${x1} ${ya - h} C ${m} ${ya - h}, ${m} ${yb - h}, ${x2} ${yb - h} L ${x2} ${yb + h} C ${m} ${yb + h}, ${m} ${ya + h}, ${x1} ${ya + h} Z`;
};
// 空心流动小点（J2c 设计稿）：只有流量占比 > DOT_MIN_SHARE 的连线才有，按占比 1~3 个，沿连线中线匀速流动。
const DOT_MIN_SHARE = 0.035;
const dotCount = (share: number) => (share > DOT_MIN_SHARE ? (share > 0.2 ? 3 : share > 0.1 ? 2 : 1) : 0);
export interface Box { x: number; y: number; w: number; h: number }
/** 光点路径：取连线中线（三次贝塞尔）上避开全部标签包围盒（外扩 pad）的最长连续段；不足 3 个采样点返回 null。 */
export function dotRoute(x1: number, y1: number, x2: number, y2: number, boxes: Box[], pad = 4): { d: string; pts: [number, number][] } | null {
  const m = (x1 + x2) / 2, N = 48;
  const at = (t: number): [number, number] => {
    const u = 1 - t, b0 = u * u * u, b1 = 3 * u * u * t, b2 = 3 * u * t * t, b3 = t * t * t;
    return [b0 * x1 + (b1 + b2) * m + b3 * x2, (b0 + b1) * y1 + (b2 + b3) * y2];
  };
  const clear = (p: [number, number]) => !boxes.some(b => p[0] >= b.x - pad && p[0] <= b.x + b.w + pad && p[1] >= b.y - pad && p[1] <= b.y + b.h + pad);
  let best: [number, number][] = [], run: [number, number][] = [];
  for (let i = 0; i <= N; i++) {
    const p = at(i / N);
    if (clear(p)) { run.push(p); if (run.length > best.length) best = run.slice(); } else run = [];
  }
  if (best.length < 3) return null;
  return { pts: best, d: best.map((p, i) => `${i ? "L" : "M"} ${p[0].toFixed(1)} ${p[1].toFixed(1)}`).join(" ") };
}
/** prefers-reduced-motion: reduce 时为 true（订阅变化）；无 matchMedia（jsdom）视为 false。 */
function useReducedMotion() {
  const mq = () => (typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)") : null);
  const [r, setR] = useState(() => mq()?.matches ?? false);
  useEffect(() => {
    const m = mq();
    if (!m?.addEventListener) return;
    const on = () => setR(m.matches);
    m.addEventListener("change", on);
    return () => m.removeEventListener("change", on);
  }, []);
  return r;
}
const RIB_ALPHA = 0.3; // 色带透明度（浅 / 深一致）
const RIB_ALPHA_ON = 0.5;
const DIM_OPACITY = 0.15; // 悬停时上下游之外降到 15%

const fmtValue = (metric: FlowMetric, v: number) => (metric === "cost" ? formatMoney(v) : formatNumber(Math.round(v)));

interface LNode { key: string; ci: number; id: string; v: number; y: number; h: number; color: string }
interface LLink { key: string; ci: number; a: string; b: string; v: number; y1: number; y2: number; w: number; color: string; color2: string }

/** 相邻两列间的交叉数：边 (a1→b1)、(a2→b2) 满足 a1<a2 且 b1>b2 即交叉（节点内出入口已按对端次序堆叠，节点级即边粒度）。 */
export function countCrossings(order: string[][], edges: Map<string, number>[]): number {
  let n = 0;
  edges.forEach((m, ci) => {
    const es = [...m.keys()].map(k => { const [a, b] = k.split("\u0000"); return [order[ci].indexOf(a), order[ci + 1].indexOf(b)]; });
    for (let i = 0; i < es.length; i++) for (let j = i + 1; j < es.length; j++) {
      if ((es[i][0] - es[j][0]) * (es[i][1] - es[j][1]) < 0) n++;
    }
  });
  return n;
}

/** 重心法减少交叉：左右交替扫描 + 相邻互换，各列按相邻列连接节点位置的流量加权均值重排；「其他」恒在列底；返回交叉数最少的次序（含初始，不会变差）。 */
export function orderColumns(init: string[][], edges: Map<string, number>[], rounds = 8): string[][] {
  let best = init.map(c => [...c]);
  let bestX = countCrossings(best, edges);
  let cur = best.map(c => [...c]);
  const sweep = (ci: number, from: number) => {
    const pos = new Map(cur[from].map((id, i) => [id, i]));
    const m = edges[Math.min(ci, from)];
    const acc = new Map<string, [number, number]>();
    for (const [k, v] of m) {
      const [a, b] = k.split("\u0000");
      const [me, other] = from < ci ? [b, a] : [a, b];
      const e = acc.get(me) ?? [0, 0];
      acc.set(me, [e[0] + v * (pos.get(other) ?? 0), e[1] + v]);
    }
    const old = new Map(cur[ci].map((id, i) => [id, i]));
    const bary = (id: string) => { const e = acc.get(id); return e && e[1] > 0 ? e[0] / e[1] : old.get(id)!; };
    const body = cur[ci].filter(id => id !== OTHER).sort((x, y) => bary(x) - bary(y) || old.get(x)! - old.get(y)!);
    cur[ci] = cur[ci].includes(OTHER) ? [...body, OTHER] : body;
  };
  for (let r = 0; r < rounds; r++) {
    const before = JSON.stringify(cur);
    for (let ci = 1; ci < cur.length; ci++) sweep(ci, ci - 1);
    for (let ci = cur.length - 2; ci >= 0; ci--) sweep(ci, ci + 1);
    // transpose：相邻节点互换若降低交叉则采纳，直到无改进（重心法的局部极小补刀）
    for (let again = true; again;) {
      again = false;
      let x0 = countCrossings(cur, edges);
      for (const col of cur) for (let i = 0; i + 1 < col.length && col[i + 1] !== OTHER; i++) {
        [col[i], col[i + 1]] = [col[i + 1], col[i]];
        const x1 = countCrossings(cur, edges);
        if (x1 < x0) { x0 = x1; again = true; } else [col[i], col[i + 1]] = [col[i + 1], col[i]];
      }
    }
    const x = countCrossings(cur, edges);
    if (x < bestX) { bestX = x; best = cur.map(c => [...c]); }
    if (JSON.stringify(cur) === before) break;
  }
  return best;
}

/** 纯布局：行 → 节点（Top N + 其他，0 值不入）与连线（宽度 ∝ 值，节点处堆叠对齐）。 */
export function computeLayout(
  columns: FlowChartColumn[], rows: FlowChartRow[], metric: FlowMetric, innerH = INNER_H,
  /** 节点标签块高（px）：返回值 > 节点高时，该节点占位被标签撑高（长名称折行不压邻节点）。缺省 = 单行。 */
  labelHOf: (ci: number, id: string, v: number, h: number) => number = () => LINE_H,
  minInnerH?: number,
) {
  const val = (r: FlowChartRow) => Number(r[metric]) || 0;
  const pos = rows.filter(r => val(r) > 0);
  const cols = columns.map(c => {
    const totals = new Map<string, number>();
    for (const r of pos) totals.set(String(r[c.key]), (totals.get(String(r[c.key])) ?? 0) + val(r));
    const sorted = [...totals.entries()].sort((a, b) => b[1] - a[1]);
    const top = new Set(sorted.slice(0, TOP_N).map(e => e[0]));
    const nodes = new Map<string, number>();
    for (const [id, v] of sorted) {
      const k = top.has(id) ? id : OTHER;
      nodes.set(k, (nodes.get(k) ?? 0) + v);
    }
    // 其他恒排末位
    const ids = [...nodes.keys()].sort((a, b) => (a === OTHER ? 1 : b === OTHER ? -1 : (nodes.get(b) ?? 0) - (nodes.get(a) ?? 0)));
    return { top, nodes, ids, sum: [...nodes.values()].reduce((s, v) => s + v, 0) };
  });
  const total = Math.max(0, ...cols.map(c => c.sum));
  const nodeOf = (ci: number, r: FlowChartRow) => {
    const id = String(r[columns[ci].key]);
    return cols[ci].top.has(id) ? id : OTHER;
  };
  const rank = cols.map(c => new Map(c.ids.map((id, i) => [id, i]))); // 配色按流量名次，重排不换色
  const edges = columns.slice(0, -1).map((_c, ci) => {
    const m = new Map<string, number>();
    for (const r of pos) { const key = `${nodeOf(ci, r)}\u0000${nodeOf(ci + 1, r)}`; m.set(key, (m.get(key) ?? 0) + val(r)); }
    return m;
  });
  orderColumns(cols.map(c => c.ids), edges).forEach((ids, ci) => { cols[ci].ids = ids; });
  const maxN = Math.max(1, ...cols.map(c => c.ids.length));
  const scaleFor = (h: number) => (total > 0 ? Math.max(0, h - (maxN - 1) * NODE_GAP) / total : 0);
  const slotAt = (s: number, ci: number, id: string) => { const v = cols[ci].nodes.get(id) ?? 0, h = Math.max(MIN_H, v * s); return Math.max(h, labelHOf(ci, id, v, h)); };
  const colHAt = (s: number) => cols.map((c, ci) => c.ids.reduce((a, id) => a + slotAt(s, ci, id), 0) + Math.max(0, c.ids.length - 1) * NODE_GAP);
  const maxHAt = (s: number) => Math.max(0, ...colHAt(s));
  let k = scaleFor(innerH);
  let minH = 0;
  if (minInnerH !== undefined) {
    let lo = Math.min(k, scaleFor(minInnerH));
    minH = maxHAt(lo);
    if (maxHAt(k) > innerH) {
      // 列高随比例单调不减：二分取放得下的最大比例
      for (let i = 0; i < 20; i++) { const mid = (lo + k) / 2; if (maxHAt(mid) > innerH) k = mid; else lo = mid; }
      k = lo;
    }
  }
  const slotOf = (ci: number, id: string) => slotAt(k, ci, id);
  const colH = colHAt(k);
  const maxH = Math.max(0, ...colH);
  const nodes: LNode[] = [];
  const nmap = new Map<string, LNode>();
  cols.forEach((c, ci) => {
    let y = TOP + (maxH - colH[ci]) / 2;
    c.ids.forEach(id => {
      const v = c.nodes.get(id) ?? 0;
      const h = Math.max(MIN_H, v * k);
      const slot = slotOf(ci, id);
      const n: LNode = { key: `${ci}|${id}`, ci, id, v, y: y + (slot - h) / 2, h, color: id === OTHER ? OTHER_COLOR : TOKEN_COLORS[rank[ci].get(id)! % TOKEN_COLORS.length] };
      nodes.push(n);
      nmap.set(n.key, n);
      y += slot + NODE_GAP;
    });
  });
  const links: LLink[] = [];
  for (let ci = 0; ci < columns.length - 1; ci++) {
    const agg = new Map<string, number>();
    for (const r of pos) {
      const key = `${nodeOf(ci, r)}\u0000${nodeOf(ci + 1, r)}`;
      agg.set(key, (agg.get(key) ?? 0) + val(r));
    }
    const ls: LLink[] = [...agg.entries()].map(([key, v]) => {
      const [a, b] = key.split("\u0000");
      return { key: `${ci}|${key}`, ci, a, b, v, y1: 0, y2: 0, w: Math.max(1, v * k), color: nmap.get(`${ci}|${a}`)!.color, color2: nmap.get(`${ci + 1}|${b}`)!.color };
    });
    const ia = (id: string, c: number) => cols[c].ids.indexOf(id);
    const out = new Map<string, number>();
    for (const l of [...ls].sort((p, q) => ia(p.a, ci) - ia(q.a, ci) || ia(p.b, ci + 1) - ia(q.b, ci + 1))) {
      const n = nmap.get(`${ci}|${l.a}`)!;
      const off = out.get(n.key) ?? 0;
      l.y1 = n.y + off + l.w / 2;
      out.set(n.key, off + l.w);
    }
    const inn = new Map<string, number>();
    for (const l of [...ls].sort((p, q) => ia(p.b, ci + 1) - ia(q.b, ci + 1) || ia(p.a, ci) - ia(q.a, ci))) {
      const n = nmap.get(`${ci + 1}|${l.b}`)!;
      const off = inn.get(n.key) ?? 0;
      l.y2 = n.y + off + l.w / 2;
      inn.set(n.key, off + l.w);
    }
    links.push(...ls);
  }
  return { cols, nodes, links, total, minH };
}

// easeOutBack，轻微回弹（c1 小，过冲约 2%）
const ease = (p: number) => { const c1 = 0.5, c3 = c1 + 1; return 1 + c3 * Math.pow(p - 1, 3) + c1 * Math.pow(p - 1, 2); };
// jsdom 无合成帧：UA 含 jsdom 时节点直接落位（测试同步可查），真浏览器走补间。
const canAnimate = () => typeof requestAnimationFrame === "function" && typeof navigator !== "undefined" && !/jsdom/i.test(navigator.userAgent);

/** 补间：n: 键 [y,h]，l: 键 [y1,y2,w]；新键从零高/零宽长出（带列延迟），旧键直接消失。 */
function useTween(target: Map<string, number[]>, delayOf: (key: string) => number) {
  const [cur, setCur] = useState<Map<string, number[]>>(() => (canAnimate() ? new Map() : target));
  const curRef = useRef(cur);
  const delayRef = useRef(delayOf);
  delayRef.current = delayOf;
  useEffect(() => {
    if (!canAnimate()) { curRef.current = target; setCur(target); return; }
    const from = curRef.current;
    const zero = (key: string, a: number[]) => (key.startsWith("n:") ? [a[0], 0] : [a[0], a[1], 0]);
    const delays = new Map<string, number>();
    let maxDelay = 0;
    for (const key of target.keys()) {
      const d = from.has(key) ? 0 : delayRef.current(key);
      delays.set(key, d);
      maxDelay = Math.max(maxDelay, d);
    }
    const t0 = performance.now();
    let raf = 0;
    const step = (now: number) => {
      const el = now - t0;
      const next = new Map<string, number[]>();
      for (const [key, to] of target) {
        const f = from.get(key) ?? zero(key, to);
        const p = ease(Math.min(1, Math.max(0, (el - (delays.get(key) ?? 0)) / DUR)));
        next.set(key, to.map((x, i) => f[i] + (x - f[i]) * p));
      }
      curRef.current = next;
      setCur(next);
      if (el < DUR + maxDelay) raf = requestAnimationFrame(step);
    };
    raf = requestAnimationFrame(step);
    return () => cancelAnimationFrame(raf);
  }, [target]);
  return cur;
}

type Hover = { kind: "node"; key: string } | { kind: "link"; key: string };

export function FlowChart({ columns, rows, metric, surface = "var(--card)", innerH, minInnerH }: FlowChartProps) {
  const { t } = useTranslation();
  const label = (ci: number, id: string) =>
    id === OTHER ? t("group.flow.other", "Other") : (columns[ci].labelOf?.(id) ?? (id === "" ? t("flow.model.none", "Unspecified") : id));
  // 标签版式：节点条 ≥26（设计稿口径）或名称折行或单行放不下 → 叠式（名称 1~N 行 + 「值 · 占比」一行）；其余单行（名称 + 值 · 占比）
  const labelPlan = (ci: number, id: string, v: number, h: number, p: number) => {
    const name = label(ci, id), tail = `${fmtValue(metric, v)} · ${formatPct(p)}`;
    const lines = wrapName(name, WRAP_W);
    const stacked = h >= 26 || lines.length > 1 || nameW(name) + 6 + monoW(tail) > ONE_LINE_W;
    return { lines, tail, stacked, w: stacked ? Math.max(...lines.map(nameW), monoW(tail)) : nameW(name) + 6 + monoW(tail), hPx: (stacked ? lines.length + 1 : 1) * LINE_H };
  };
  // 布局占位按「占比 100.0%」最宽的尾巴估算，真实占比只会更短
  const layout = useMemo(() => computeLayout(columns, rows, metric, innerH, (ci, id, v, h) => labelPlan(ci, id, v, h, 100).hPx, minInnerH), // eslint-disable-line react-hooks/exhaustive-deps
    [columns, rows, metric, innerH, minInnerH, t]);
  const { cols, nodes, links, total, minH } = layout;
  const target = useMemo(() => {
    const m = new Map<string, number[]>();
    for (const n of nodes) m.set(`n:${n.key}`, [n.y, n.h]);
    for (const l of links) m.set(`l:${l.key}`, [l.y1, l.y2, l.w]);
    return m;
  }, [nodes, links]);
  const cur = useTween(target, key => (Number(key.slice(2).split("|")[0]) + (key.startsWith("n:") ? 0 : 1)) * STAGGER);
  const uid = useId().replace(/:/g, "");
  const reduced = useReducedMotion();
  const [hov, setHov] = useState<Hover | null>(null);
  const [pt, setPt] = useState({ x: 0, y: 0 });

  const [cw, setCw] = useState(0);
  // 图比容器宽时右缘淡出提示可横向滚动；滚到最右端后撤掉淡出，最后一列标签完整可见
  const [atEnd, setAtEnd] = useState(false);
  // callback ref：空数据时早退渲染的占位 div 没有 ref，不能用 useEffect([]) 挂观察器
  const roRef = useRef<ResizeObserver | null>(null);
  const boxRef = useRef<HTMLDivElement | null>(null);
  const attachBox = useCallback((el: HTMLDivElement | null) => {
    boxRef.current = el;
    roRef.current?.disconnect();
    if (el && typeof ResizeObserver !== "undefined") {
      const ro = new ResizeObserver(es => setCw(es[0].contentRect.width));
      ro.observe(el);
      roRef.current = ro;
    }
  }, []);
  const nw = columns.length;
  const pct = (ci: number, v: number) => (cols[ci].sum > 0 ? (v / cols[ci].sum) * 100 : 0);
  // 每列完整标签宽度（取本列最宽标签与列标题）→ 列间距；容器更宽时按比例拉开，更窄时图内横向滚动
  const colLabelW = columns.map((c, ci) => Math.max(
    nameW(c.title),
    ...nodes.filter(n => n.ci === ci).map(n => labelPlan(ci, n.id, n.v, n.h, pct(ci, n.v)).w),
  ));
  const baseGaps = colLabelW.slice(0, -1).map(w => Math.max(GAP_MIN, NODE_W + LABEL_PAD + w + LABEL_GAP));
  const lastW = NODE_W + LABEL_PAD + colLabelW[nw - 1] + 4;
  const natW = 4 + baseGaps.reduce((s, g) => s + g, 0) + lastW;
  const stretch = cw > natW && baseGaps.length > 0 ? (cw - lastW - 4) / baseGaps.reduce((s, g) => s + g, 0) : 1;
  const gaps = baseGaps.map(g => g * stretch);
  const W = Math.max(natW, cw);
  const fit = cw > 0 && natW > cw && cw / natW >= FIT_MIN;
  const scroll = W > cw + 1 && cw > 0 && !fit;
  const H = Math.max(TOP, ...nodes.map(n => n.y + n.h / 2 + Math.max(n.h, labelPlan(n.ci, n.id, n.v, n.h, pct(n.ci, n.v)).hPx) / 2)) + BOTTOM;
  const nx = (ci: number) => 4 + gaps.slice(0, ci).reduce((s, g) => s + g, 0);
  // 标签底块（也是光点避让区）：与文字同一几何，按布局终态位置
  const labelBoxes = nodes.map(n => {
    const plan = labelPlan(n.ci, n.id, n.v, n.h, pct(n.ci, n.v));
    const nL = plan.stacked ? plan.lines.length + 1 : 1, cy = n.y + n.h / 2;
    return { key: n.key, x: nx(n.ci) + NODE_W + LABEL_PAD - 3, y: cy - (nL * LINE_H) / 2 - 1, w: plan.w + 6, h: nL * LINE_H + 2 };
  });
  // 容器或图宽变化后按当前滚动位置重算「已到最右」，避免窗口缩放后淡出状态停在旧值
  useEffect(() => {
    const el = boxRef.current;
    if (el) setAtEnd(el.scrollLeft + el.clientWidth >= el.scrollWidth - 2);
  }, [W, cw]);

  // 高亮链路：节点 → 其上游全部连线 ∪ 下游全部连线；连线 → 自身 ∪ 源上游 ∪ 宿下游
  const lit = useMemo(() => {
    if (!hov) return null;
    const set = new Set<string>();
    const up = (nk: string) => { for (const l of links) if (`${l.ci + 1}|${l.b}` === nk && !set.has(l.key)) { set.add(l.key); up(`${l.ci}|${l.a}`); } };
    const down = (nk: string) => { for (const l of links) if (`${l.ci}|${l.a}` === nk && !set.has(l.key)) { set.add(l.key); down(`${l.ci + 1}|${l.b}`); } };
    if (hov.kind === "node") { up(hov.key); down(hov.key); }
    else {
      const l = links.find(x => x.key === hov.key);
      if (l) { set.add(l.key); up(`${l.ci}|${l.a}`); down(`${l.ci + 1}|${l.b}`); }
    }
    const ns = new Set<string>();
    for (const l of links) if (set.has(l.key)) { ns.add(`${l.ci}|${l.a}`); ns.add(`${l.ci + 1}|${l.b}`); }
    if (hov.kind === "node") ns.add(hov.key);
    return { links: set, nodes: ns };
  }, [hov, links]);

  const move = (e: React.MouseEvent) => setPt({ x: e.clientX, y: e.clientY });

  const tip = (() => {
    if (!hov) return null;
    if (hov.kind === "node") {
      const n = nodes.find(x => x.key === hov.key);
      return n ? { title: label(n.ci, n.id), v: n.v, p: pct(n.ci, n.v) } : null;
    }
    const l = links.find(x => x.key === hov.key);
    return l ? { title: `${label(l.ci, l.a)} → ${label(l.ci + 1, l.b)}`, v: l.v, p: total > 0 ? (l.v / total) * 100 : 0 } : null;
  })();

  if (nodes.length === 0) return <div data-testid="flow-chart" />;

  return (
    <div ref={attachBox} dir="ltr" data-testid="flow-chart" data-overflow={scroll ? "yes" : "no"} data-fit={fit ? "yes" : "no"}
      onScroll={e => { const el = e.currentTarget; setAtEnd(el.scrollLeft + el.clientWidth >= el.scrollWidth - 2); }}
      style={{ overflowX: "auto", ...(minInnerH !== undefined ? { position: "relative", height: "100%", minHeight: TOP + minH + BOTTOM } : {}), ...(scroll && !atEnd ? { maskImage: "linear-gradient(to right, #000 calc(100% - 48px), transparent)", WebkitMaskImage: "linear-gradient(to right, #000 calc(100% - 48px), transparent)" } : {}) }}>
      <svg width="100%" viewBox={`0 0 ${W} ${H}`} style={{ ...(minInnerH !== undefined ? { position: "absolute", insetInlineStart: 0, top: 0 } : {}), direction: "ltr", minWidth: fit ? undefined : W, fontFamily: "var(--font-mono, monospace)" }} role="img"
        onMouseLeave={() => setHov(null)}>
        {columns.map((c, ci) => (
          <text key={c.key} x={nx(ci)} y={12} fontSize={14} fill="var(--text-secondary)" style={{ fontFamily: SANS_NAME }}>{c.title}</text>
        ))}
        <defs>
          {links.map((l, i) => {
            const a = cur.get(`l:${l.key}`);
            if (!a) return null;
            const x1 = nx(l.ci) + NODE_W, x2 = nx(l.ci + 1);
            return (
              <g key={l.key}>
                <linearGradient id={`${uid}g${i}`} gradientUnits="userSpaceOnUse" x1={x1} y1={0} x2={x2} y2={0}>
                  <stop offset="0" stopColor={l.color} />
                  <stop offset="1" stopColor={l.color2} />
                </linearGradient>
              </g>
            );
          })}
        </defs>
        <g data-testid="flow-links" shapeRendering="geometricPrecision">
          {links.map((l, i) => {
            const a = cur.get(`l:${l.key}`);
            if (!a) return null;
            const x1 = nx(l.ci) + NODE_W, x2 = nx(l.ci + 1);
            const on = lit ? lit.links.has(l.key) : null;
            const alpha = on ? RIB_ALPHA_ON : RIB_ALPHA;
            const route = reduced ? null : dotRoute(x1, a[0], x2, a[1], labelBoxes);
            const nDots = route && total > 0 ? dotCount(l.v / total) : 0;
            const centre = route?.d ?? "";
            const dur = 5 + (i % 4) * 0.8;
            return (
              <g key={l.key} data-testid={`flow-link-${columns[l.ci].key}-${l.a}-${l.b}`} data-value={l.v} data-width={l.w}
                data-state={on === null ? "idle" : on ? "on" : "off"}
                style={{ cursor: "pointer", opacity: on === false ? DIM_OPACITY : 1, transition: "opacity .18s" }}
                onMouseEnter={() => setHov({ kind: "link", key: l.key })} onMouseMove={move}>
                <path d={ribbon(x1, x2, a[0], a[1], a[2])} fill={`url(#${uid}g${i})`} style={{ fillOpacity: alpha, transition: "fill-opacity .18s" }} />
                {Array.from({ length: nDots }, (_, q) => (
                  <circle key={q} data-testid="flow-dot" r={2.2} fill={surface} stroke={l.color2} strokeWidth={1.4}>
                    <animateMotion dur={`${dur.toFixed(1)}s`} begin={`-${((q * dur) / nDots + i * 0.37).toFixed(2)}s`} repeatCount="indefinite" path={centre} />
                  </circle>
                ))}
              </g>
            );
          })}
        </g>
        {columns.map((_c, ci) => <g key={columns[ci].key} data-testid={`flow-col-${columns[ci].key}`}>{nodes.filter(n => n.ci === ci).map(n => {
          const a = cur.get(`n:${n.key}`) ?? [n.y, n.h];
          const p = pct(ci, n.v);
          const on = lit ? lit.nodes.has(n.key) : null;
          const cy = a[0] + a[1] / 2;
          const plan = labelPlan(ci, n.id, n.v, n.h, p);
          const lx = nx(ci) + NODE_W + LABEL_PAD;
          const nL = plan.stacked ? plan.lines.length + 1 : 1;
          const y0 = cy - (nL * LINE_H) / 2 + 12;
          const grow = Math.min(1, Math.max(0, a[1] / n.h)); // 标签随节点条生长淡入
          const bx = labelBoxes.find(b => b.key === n.key)!;
          return (
            <g key={n.key} data-testid={`flow-node-${columns[ci].key}-${n.id}`} data-value={n.v} data-height={n.h}
              data-state={on === null ? "idle" : on ? "on" : "off"}
              style={{ opacity: on === false ? DIM_OPACITY : 1, transition: "opacity .18s", cursor: "pointer" }}
              onMouseEnter={() => setHov({ kind: "node", key: n.key })} onMouseMove={move}>
              <rect x={nx(ci)} y={a[0]} width={NODE_W} height={a[1]} rx={2} fill={n.color} />
              <rect data-testid="flow-label-bg" x={bx.x} y={bx.y} width={bx.w} height={bx.h} rx={4} fill={surface} fillOpacity={0.78 * grow} />
              <text data-testid="flow-label-name" x={lx} y={y0} fontSize={14} fontWeight={600} fill="var(--foreground)" opacity={grow}
                style={{ fontFamily: SANS_NAME }}>
                {plan.stacked
                  ? plan.lines.map((ln, li) => <tspan key={li} x={lx} y={y0 + li * LINE_H} style={{ unicodeBidi: "isolate" }}>{ln}</tspan>)
                  : <tspan style={{ unicodeBidi: "isolate" }}>{plan.lines[0]}</tspan>}
                <title>{label(ci, n.id)}</title>
                {!plan.stacked && <tspan data-testid="flow-label-value" fill="var(--text-secondary)" dx={6} fontSize={14} fontWeight={400} style={{ fontFamily: "var(--font-mono, monospace)" }}>{plan.tail}</tspan>}
                {!plan.stacked && <tspan data-testid="flow-pct" data-value={p} display="none">{formatPct(p)}</tspan>}
              </text>
              {plan.stacked && (
                <text data-testid="flow-label-value" x={lx} y={y0 + plan.lines.length * LINE_H} fontSize={14} fill="var(--text-secondary)" opacity={grow}>
                  {plan.tail}
                  <tspan data-testid="flow-pct" data-value={p} display="none">{formatPct(p)}</tspan>
                </text>
              )}
            </g>
          );
        })}</g>)}
      </svg>
      {tip && createPortal(
        <div data-testid="flow-tooltip" style={{
          position: "fixed", left: pt.x + 12, top: pt.y + 12, zIndex: 60, pointerEvents: "none", maxWidth: 280,
          background: "var(--popover)", color: "var(--popover-foreground)", border: "1px solid var(--border)",
          borderRadius: 6, padding: "6px 9px", fontSize: 14, boxShadow: "0 8px 24px -8px rgba(0,0,0,.45)",
        }}>
          <div style={{ wordBreak: "break-all" }}>{tip.title}</div>
          <div style={{ fontFamily: "var(--font-mono, monospace)", color: "var(--text-secondary)" }}>
            {fmtValue(metric, tip.v)} · {formatPct(tip.p)}
          </div>
        </div>,
        document.body,
      )}
    </div>
  );
}
