// 请求流向图的演示数据与布局（移植自设计稿 M-流向图6列/docs）。数据均为模拟，不来自任何真实请求。
// 列、度量与应用首页一致：6 列（客户端、请求类型、分组、请求模型、平台、实际模型），度量 Token / 请求量 / 费用，每列前 6 + 其他。
export type Metric = 'tokens' | 'requests' | 'cost';
export const METRICS: Metric[] = ['tokens', 'requests', 'cost'];
export const COL_IDS = [
  'client',
  'requestClass',
  'group',
  'requestModel',
  'platform',
  'actualModel',
] as const;

export const OTHER = '__o';
const TOP_N = 6;
export const NODE_W = 8;

export type ClassId =
  | 'main'
  | 'subagent'
  | 'workflow'
  | 'compaction'
  | 'auxiliary'
  | 'side_reply'
  | 'unknown';
export type PlatId =
  | 'anthropic'
  | 'glm'
  | 'deepseek'
  | 'openai'
  | 'kimi'
  | 'gemini'
  | 'bailian'
  | 'minimax'
  | 'openrouter'
  | 'siliconflow';
export type GroupId = 'default' | 'coding' | 'batch';

export const CLASS_COL: Record<ClassId, string> = {
  main: 'var(--c6)',
  subagent: 'var(--c7)',
  workflow: 'var(--c2)',
  compaction: 'var(--c4)',
  auxiliary: 'var(--c5)',
  side_reply: 'var(--c3)',
  unknown: 'var(--tx3)',
};
const GROUP_COL: Record<GroupId, string> = {
  default: 'var(--c1)',
  coding: 'var(--c4)',
  batch: 'var(--tx3)',
};
export const PLAT_COL: Record<PlatId, string> = {
  anthropic: 'var(--c3)',
  glm: 'var(--c7)',
  deepseek: 'var(--c6)',
  openai: 'var(--c2)',
  kimi: 'var(--c5)',
  gemini: 'var(--c1)',
  bailian: 'var(--c4)',
  minimax: 'var(--c5)',
  openrouter: 'var(--c7)',
  siliconflow: 'var(--c4)',
};

/** 实际模型：[平台, 每请求 token 倍率, 单 token 价格权重] */
const ACT: Record<string, [PlatId, number, number]> = {
  'claude-sonnet-4-5': ['anthropic', 1, 1],
  'claude-opus-4-1': ['anthropic', 1.3, 5],
  'claude-haiku-4-5': ['anthropic', 0.8, 0.33],
  'glm-4.6': ['glm', 1, 0.22],
  'glm-4.5-air': ['glm', 0.7, 0.06],
  'gpt-5.1': ['openai', 1, 0.83],
  'gpt-5.1-mini': ['openai', 0.7, 0.17],
  'gemini-2.5-pro': ['gemini', 1.1, 0.83],
  'gemini-2.5-flash': ['gemini', 0.7, 0.17],
  'deepseek-v4-chat': ['deepseek', 1, 0.09],
  'deepseek-v4-reasoner': ['deepseek', 1.5, 0.18],
  'kimi-k2-turbo': ['kimi', 1, 0.22],
  'qwen3-coder-plus': ['bailian', 1.1, 0.15],
  'MiniMax-M2': ['minimax', 1, 0.08],
  'anthropic/claude-sonnet-4.5': ['openrouter', 1, 1.1],
  'Qwen3-235B': ['siliconflow', 1, 0.05],
};

const CC = 'Claude Code';
const CX = 'Codex';
const CU = 'Cursor';
const CH = 'Cherry Studio';
const SD = 'OpenAI SDK (Python)';
const CC_PROF: [ClassId, number][] = [
  ['main', 52],
  ['subagent', 28],
  ['workflow', 6],
  ['compaction', 4],
  ['auxiliary', 7],
  ['side_reply', 3],
];
const TOK_CLASS: Record<ClassId, number> = {
  main: 300,
  subagent: 380,
  workflow: 700,
  compaction: 1500,
  auxiliary: 80,
  side_reply: 120,
  unknown: 260,
};

/** [分组, 请求模型, 实际模型, [[客户端, 请求数]]] */
const ENT: [GroupId, string, string, [string, number][]][] = [
  ['default', 'claude-sonnet-4-5', 'claude-sonnet-4-5', [[CC, 900]]],
  [
    'default',
    'claude-haiku-4-5',
    'claude-haiku-4-5',
    [
      [CC, 300],
      [CX, 100],
    ],
  ],
  [
    'default',
    'gpt-5.1',
    'gpt-5.1',
    [
      [CX, 500],
      [CU, 100],
    ],
  ],
  ['default', 'gemini-2.5-pro', 'gemini-2.5-pro', [[CU, 330]]],
  ['default', 'kimi-k2-turbo', 'kimi-k2-turbo', [[CH, 700]]],
  [
    'default',
    'deepseek-v4-chat',
    'deepseek-v4-chat',
    [
      [CH, 300],
      [SD, 300],
    ],
  ],
  ['coding', 'claude-sonnet-4-5', 'glm-4.6', [[CC, 2200]]],
  ['coding', 'claude-opus-4-1', 'claude-opus-4-1', [[CC, 500]]],
  ['coding', 'claude-sonnet-4-5', 'claude-sonnet-4-5', [[CC, 900]]],
  [
    'coding',
    'claude-haiku-4-5',
    'glm-4.5-air',
    [
      [CC, 400],
      [CX, 400],
    ],
  ],
  ['coding', 'gpt-5.1', 'deepseek-v4-reasoner', [[CX, 850]]],
  ['coding', 'gpt-5.1', 'gpt-5.1', [[CX, 110]]],
  ['coding', 'gpt-5.1-mini', 'kimi-k2-turbo', [[CX, 640]]],
  ['coding', 'gemini-2.5-pro', 'gemini-2.5-flash', [[CU, 190]]],
  ['coding', 'claude-sonnet-4-5', 'qwen3-coder-plus', [[CU, 190]]],
  ['coding', 'claude-sonnet-4-5', 'MiniMax-M2', [[CU, 130]]],
  ['coding', 'claude-sonnet-4-5', 'anthropic/claude-sonnet-4.5', [[CU, 86]]],
  ['coding', 'claude-sonnet-4-5', 'glm-4.6', [[CU, 440]]],
  [
    'coding',
    'deepseek-v4-chat',
    'deepseek-v4-chat',
    [
      [CU, 264],
      [SD, 36],
    ],
  ],
  ['batch', 'claude-haiku-4-5', 'deepseek-v4-chat', [[CC, 220]]],
  [
    'batch',
    'gpt-5.1-mini',
    'gpt-5.1-mini',
    [
      [CX, 260],
      [CU, 30],
    ],
  ],
  ['batch', 'gpt-5.1-mini', 'deepseek-v4-chat', [[CU, 70]]],
  [
    'batch',
    'deepseek-v4-chat',
    'deepseek-v4-chat',
    [
      [CH, 240],
      [SD, 240],
    ],
  ],
  ['batch', 'deepseek-v4-chat', 'Qwen3-235B', [[SD, 210]]],
  ['batch', 'kimi-k2-turbo', 'kimi-k2-turbo', [[SD, 120]]],
  ['batch', 'deepseek-v4-chat', 'deepseek-v4-reasoner', [[SD, 230]]],
];

export interface Row {
  /** 6 列取值（客户端、请求类型、分组、请求模型、平台、实际模型） */
  k: string[];
  requests: number;
  tokens: number;
  cost: number;
}

/** 按权重把 n 个请求分到各档，余数按小数部分大者优先补 1 */
function split(n: number, prof: [ClassId, number][]): [ClassId, number][] {
  const t = prof.reduce((a, p) => a + p[1], 0);
  const o = prof.map((p) => {
    const x = (n * p[1]) / t;
    return { id: p[0], n: Math.floor(x), frac: x - Math.floor(x) };
  });
  const rest = n - o.reduce((a, p) => a + p.n, 0);
  [...o]
    .sort((a, b) => b.frac - a.frac)
    .slice(0, rest)
    .forEach((p) => {
      p.n += 1;
    });
  return o.map((p) => [p.id, p.n]);
}

/** 把一列原始值等比缩放到总数 total，舍入差额补到最大的一行 */
function scaleTo(vals: number[], total: number): number[] {
  const s = vals.reduce((a, v) => a + v, 0);
  const f = total / s;
  const out = vals.map((v) => Math.round(v * f));
  const diff = total - out.reduce((a, v) => a + v, 0);
  let big = 0;
  vals.forEach((v, i) => {
    if (v > vals[big]) big = i;
  });
  out[big] += diff;
  return out;
}

function buildRows(): Row[] {
  const raw: { k: string[]; requests: number; tokens: number }[] = [];
  for (const [grp, reqModel, actual, clients] of ENT) {
    const [plat, mult] = ACT[actual];
    for (const [client, n] of clients) {
      const parts: [ClassId | 'unknown', number][] =
        client === CC ? split(n, CC_PROF) : [['unknown', n]];
      for (const [cls, cnt] of parts) {
        if (cnt <= 0) continue;
        raw.push({
          k: [client, cls, grp, reqModel, plat, actual],
          requests: cnt,
          tokens: cnt * TOK_CLASS[cls] * mult,
        });
      }
    }
  }
  const tokens = scaleTo(
    raw.map((r) => r.tokens),
    3420000,
  );
  // 费用单位：美分
  const cost = scaleTo(
    raw.map((r, i) => tokens[i] * ACT[r.k[5]][2]),
    1840,
  );
  return raw.map((r, i) => ({
    k: r.k,
    requests: r.requests,
    tokens: tokens[i],
    cost: cost[i],
  }));
}

export const ROWS = buildRows();

export interface FlowNode {
  ci: number;
  id: string;
  v: number;
  y: number;
  h: number;
  key: string;
  col: string;
}
export interface FlowLink {
  ci: number;
  a: FlowNode;
  b: FlowNode;
  v: number;
  w: number;
  y1: number;
  y2: number;
  k: number;
}
export interface FlowLayout {
  nodes: FlowNode[];
  links: FlowLink[];
  nm: Map<string, FlowNode>;
  colSum: number[];
  total: number;
  height: number;
}

function nodeColor(c: number, id: string): string {
  if (id === OTHER) return 'var(--tx3)';
  if (c === 0) return 'var(--tx2)';
  if (c === 1) return CLASS_COL[id as ClassId];
  if (c === 2) return GROUP_COL[id as GroupId] ?? 'var(--tx3)';
  if (c === 3) {
    if (/claude/.test(id)) return 'var(--c3)';
    if (/gpt/.test(id)) return 'var(--c2)';
    if (/gemini/.test(id)) return 'var(--c1)';
    if (/deepseek/.test(id)) return 'var(--c6)';
    if (/kimi/.test(id)) return 'var(--c5)';
    return 'var(--tx3)';
  }
  if (c === 4) return PLAT_COL[id as PlatId] ?? 'var(--tx3)';
  return PLAT_COL[ACT[id][0]] ?? 'var(--tx3)';
}

/** 每列前 6 + 其他，重心法排序，带宽 = 当前度量 */
export function layout(metric: Metric, innerH: number): FlowLayout {
  const NC = COL_IDS.length;
  interface Col {
    top: Set<string>;
    nodes: Map<string, number>;
    ids: string[];
    sum: number;
  }
  const cols: Col[] = [];
  for (let c = 0; c < NC; c++) {
    const m = new Map<string, number>();
    for (const r of ROWS) {
      const v = r[metric];
      if (v > 0) m.set(r.k[c], (m.get(r.k[c]) ?? 0) + v);
    }
    const ids = [...m.keys()].sort(
      (a, b) => (m.get(b) ?? 0) - (m.get(a) ?? 0) || (a < b ? -1 : 1),
    );
    const top = new Set(ids.slice(0, TOP_N));
    const nodes = new Map<string, number>();
    for (const i of ids) {
      const k = top.has(i) ? i : OTHER;
      nodes.set(k, (nodes.get(k) ?? 0) + (m.get(i) ?? 0));
    }
    const order = [...nodes.keys()].sort((a, b) =>
      a === OTHER
        ? 1
        : b === OTHER
          ? -1
          : (nodes.get(b) ?? 0) - (nodes.get(a) ?? 0),
    );
    cols.push({
      top,
      nodes,
      ids: order,
      sum: order.reduce((a, i) => a + (nodes.get(i) ?? 0), 0),
    });
  }
  const edges: Map<string, number>[] = [];
  for (let c = 0; c < NC - 1; c++) {
    const e = new Map<string, number>();
    for (const r of ROWS) {
      const v = r[metric];
      if (v <= 0) continue;
      const a = cols[c].top.has(r.k[c]) ? r.k[c] : OTHER;
      const b = cols[c + 1].top.has(r.k[c + 1]) ? r.k[c + 1] : OTHER;
      const key = a + '\u0000' + b;
      e.set(key, (e.get(key) ?? 0) + v);
    }
    edges.push(e);
  }
  const sweep = (ci: number, from: number) => {
    const pos = new Map<string, number>();
    cols[from].ids.forEach((id, i) => {
      pos.set(id, i);
    });
    const acc = new Map<string, [number, number]>();
    const ed = edges[Math.min(ci, from)];
    for (const [k, v] of ed) {
      const p = k.split('\u0000');
      const me = from < ci ? p[1] : p[0];
      const ot = from < ci ? p[0] : p[1];
      const a = acc.get(me) ?? [0, 0];
      a[0] += v * (pos.get(ot) ?? 0);
      a[1] += v;
      acc.set(me, a);
    }
    const old = new Map<string, number>();
    cols[ci].ids.forEach((id, i) => {
      old.set(id, i);
    });
    const bary = (x: string) => {
      const a = acc.get(x);
      return a ? a[0] / a[1] : (old.get(x) ?? 0);
    };
    const body = cols[ci].ids
      .filter((i) => i !== OTHER)
      .sort(
        (x, y) => bary(x) - bary(y) || (old.get(x) ?? 0) - (old.get(y) ?? 0),
      );
    cols[ci].ids = cols[ci].ids.includes(OTHER) ? [...body, OTHER] : body;
  };
  for (let r = 0; r < 6; r++) {
    for (let i = 1; i < NC; i++) sweep(i, i - 1);
    for (let j = NC - 2; j >= 0; j--) sweep(j, j + 1);
  }
  const total = Math.max(...cols.map((c) => c.sum));
  const maxN = Math.max(...cols.map((c) => c.ids.length));
  const GAP = 12;
  const TOPY = 22;
  const k = (innerH - (maxN - 1) * GAP) / total;
  const colH = cols.map(
    (c) =>
      c.ids.reduce((s, id) => s + Math.max(3, (c.nodes.get(id) ?? 0) * k), 0) +
      (c.ids.length - 1) * GAP,
  );
  const maxH = Math.max(...colH);
  const nodes: FlowNode[] = [];
  const nm = new Map<string, FlowNode>();
  cols.forEach((c, ci) => {
    let y = TOPY + (maxH - colH[ci]) / 2;
    for (const id of c.ids) {
      const v = c.nodes.get(id) ?? 0;
      const h = Math.max(3, v * k);
      const n: FlowNode = {
        ci,
        id,
        v,
        y,
        h,
        key: ci + '|' + id,
        col: nodeColor(ci, id),
      };
      nodes.push(n);
      nm.set(n.key, n);
      y += h + GAP;
    }
  });
  const links: FlowLink[] = [];
  edges.forEach((ed, ci) => {
    for (const [kk, v] of ed) {
      const p = kk.split('\u0000');
      const a = nm.get(ci + '|' + p[0]);
      const b = nm.get(ci + 1 + '|' + p[1]);
      if (a && b)
        links.push({ ci, a, b, v, w: Math.max(1, v * k), y1: 0, y2: 0, k: 0 });
    }
  });
  // 节点内出入口按对端次序堆叠
  for (const n of nodes) {
    let o = 0;
    links
      .filter((l) => l.a === n)
      .sort(
        (x, y) =>
          cols[n.ci + 1].ids.indexOf(x.b.id) -
          cols[n.ci + 1].ids.indexOf(y.b.id),
      )
      .forEach((l) => {
        l.y1 = n.y + o;
        o += l.w;
      });
    let q = 0;
    links
      .filter((l) => l.b === n)
      .sort(
        (x, y) =>
          cols[n.ci - 1].ids.indexOf(x.a.id) -
          cols[n.ci - 1].ids.indexOf(y.a.id),
      )
      .forEach((l) => {
        l.y2 = n.y + q;
        q += l.w;
      });
  }
  links.forEach((l, i) => {
    l.k = i;
  });
  return {
    nodes,
    links,
    nm,
    colSum: cols.map((c) => c.sum),
    total,
    height: TOPY + maxH + 8,
  };
}
