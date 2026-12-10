import { useMemo, useState } from 'react';
import { COL_IDS, type FlowLayout, type Metric, OTHER, type Row } from './flowModel';

const PAL = [
  'var(--c1)',
  'var(--c6)',
  'var(--c5)',
  'var(--c2)',
  'var(--c3)',
  'var(--c7)',
];
const Z = [-30, 60, -70, 40, -50, 80, 0];
const LX = 340;
const PH = 118;
const PD = 96;
const YAW = -0.3;
const PIT = 0.34;
const DIST = 2600;
const NC = COL_IDS.length;

type P4 = [number, number, number, number];
interface Path {
  ids: string[];
  v: number;
}
interface Tube {
  i: number;
  p: Path;
  seg: P4[];
  depth: number;
  w: number;
  col: string;
}

export interface Flow3DText {
  cols: string[];
  legend: string;
  rest: string;
  chain: string;
  aria: string;
}

interface Props {
  L: FlowLayout;
  rows: Row[];
  metric: Metric;
  width: number;
  height: number;
  text: Flow3DText;
  label: (ci: number, id: string) => string;
  fmtV: (v: number) => string;
  full: (v: number) => string;
  pct: (v: number) => string;
  fit: (s: string, budget: number) => string;
  onTip: (tip: { x: number; y: number; title: string; value: string; pct: string } | null) => void;
}

const f1 = (n: number) => n.toFixed(1);

/** 3D 示意（静态投影）：列平面 + 完整链路管道，悬停高亮整条链路。 */
export function Flow3D({ L, rows, metric, width, height, text, label, fmtV, full, pct, fit, onTip }: Props) {
  const [cur, setCur] = useState<number | null>(null);
  const withLegend = width > 640;
  const W = Math.max(300, width - (withLegend ? 188 : 0));
  const H = height;

  const sc3 = useMemo(() => {
    const colIds: string[][] = [];
    const colSet: Set<string>[] = [];
    for (let c = 0; c < NC; c++) {
      const ns = L.nodes.filter((n) => n.ci === c).sort((a, b) => a.y - b.y);
      colIds.push(ns.map((n) => n.id));
      colSet.push(new Set(ns.map((n) => n.id)));
    }
    const agg = new Map<string, Path>();
    for (const r of rows) {
      const v = r[metric];
      if (v <= 0) continue;
      const ids = r.k.map((id, c) => (colSet[c].has(id) ? id : OTHER));
      const k = ids.join('\u0000');
      const o = agg.get(k);
      if (o) o.v += v;
      else agg.set(k, { ids, v });
    }
    const paths = [...agg.values()].sort((a, b) => b.v - a.v);
    const shown = paths.slice(0, 14);
    const rest = paths.length - shown.length;
    const vmax = shown[0]?.v ?? 1;

    const cy = Math.cos(YAW);
    const sy = Math.sin(YAW);
    const cp = Math.cos(PIT);
    const sp = Math.sin(PIT);
    const proj = (x: number, y: number, z: number): P4 => {
      const x1 = x * cy + z * sy;
      const z1 = -x * sy + z * cy;
      const y2 = y * cp - z1 * sp;
      const z2 = y * sp + z1 * cp;
      const s = DIST / (DIST + z2);
      return [x1 * s, -y2 * s, s, z2];
    };
    const pos: Record<string, [number, number, number]>[] = colIds.map(
      (ids, ci) => {
        const o: Record<string, [number, number, number]> = {};
        const n = ids.length;
        ids.forEach((id, k) => {
          o[id] = [
            (ci - (NC - 1) / 2) * LX,
            n === 1 ? 0 : PH * 0.85 - k * ((PH * 1.7) / (n - 1)),
            Z[k % 7] * 0.8,
          ];
        });
        return o;
      },
    );
    const rank: Record<string, number> = {};
    colIds[NC - 1]
      .filter((i) => i !== OTHER)
      .forEach((i, k) => {
        rank[i] = k;
      });

    const pts: P4[] = [];
    for (let ci = 0; ci < NC; ci++) {
      const x = (ci - (NC - 1) / 2) * LX;
      for (const q of [[1, 1], [1, -1], [-1, 1], [-1, -1]]) {
        pts.push(proj(x, q[0] * PH, q[1] * PD));
      }
      pts.push(proj(x, PH + 34, 0));
    }
    const xs = pts.map((p) => p[0]);
    const ys = pts.map((p) => p[1]);
    const x0 = Math.min(...xs);
    const x1 = Math.max(...xs);
    const y0 = Math.min(...ys);
    const y1 = Math.max(...ys);
    const padL = 20;
    const padR = 110;
    const padT = 4;
    const padB = 8;
    const sc = Math.min((W - padL - padR) / (x1 - x0), (H - padT - padB) / (y1 - y0));
    const ox = padL - x0 * sc + (W - padL - padR - (x1 - x0) * sc) / 2;
    const oy = padT - y0 * sc + (H - padT - padB - (y1 - y0) * sc) / 2;
    const P = (x: number, y: number, z: number): P4 => {
      const p = proj(x, y, z);
      return [p[0] * sc + ox, p[1] * sc + oy, p[2] * sc, p[3]];
    };

    const planes = Array.from({ length: NC }, (_, c) => {
      const X = (c - (NC - 1) / 2) * LX;
      const poly = [P(X, PH, -PD), P(X, PH, PD), P(X, -PH, PD), P(X, -PH, -PD)];
      const t = P(X, PH + 46, 0);
      return { c, poly, t };
    });

    const stack: Record<string, number> = {};
    const tubes: Tube[] = shown.map((p, i) => {
      const w = 3 + 11 * Math.sqrt(p.v / vmax);
      const pl = p.ids.map((id, c) => {
        const base = pos[c][id];
        const k = c + '|' + id;
        const o = stack[k] ?? 0;
        stack[k] = o + w * 0.9;
        return [base[0], base[1] + o - 6, base[2] + (((i * 37) % 5) - 2) * 7];
      });
      const seg: P4[] = [];
      for (let c2 = 0; c2 < NC - 1; c2++) {
        const A = pl[c2];
        const B = pl[c2 + 1];
        const mx = (A[0] + B[0]) / 2;
        for (let t = 0; t <= 12; t++) {
          const u = t / 12;
          const v = 1 - u;
          seg.push(
            P(
              v * v * v * A[0] + 3 * v * v * u * mx + 3 * v * u * u * mx + u * u * u * B[0],
              v * v * v * A[1] + 3 * v * v * u * A[1] + 3 * v * u * u * B[1] + u * u * u * B[1],
              v * v * v * A[2] + 3 * v * v * u * A[2] + 3 * v * u * u * B[2] + u * u * u * B[2],
            ),
          );
        }
      }
      const depth = seg.reduce((a, q) => a + q[3], 0) / seg.length;
      const last = rank[p.ids[NC - 1]];
      return { i, p, seg, depth, w, col: last != null ? PAL[last % 6] : 'var(--tx3)' };
    });

    const seen = new Set<string>();
    const labY: number[][] = Array.from({ length: NC }, () => []);
    const dots: { x: number; y: number; lab?: { x: number; y: number; s: string } }[] = [];
    for (const t of tubes) {
      t.p.ids.forEach((id, c) => {
        const k = c + '|' + id;
        if (seen.has(k)) return;
        seen.add(k);
        const q = P(...pos[c][id]);
        const d: (typeof dots)[number] = { x: q[0], y: q[1] };
        if ((c === NC - 1 || c === 0) && !labY[c].some((y) => Math.abs(y - q[1]) < 12)) {
          labY[c].push(q[1]);
          d.lab = { x: q[0] + 7, y: q[1] + 3.5, s: fit(label(c, id), 110) };
        }
        dots.push(d);
      });
    }
    const legend = colIds[NC - 1]
      .filter((i) => i !== OTHER)
      .slice(0, 6)
      .map((id, k) => ({ id, v: L.nm.get((NC - 1) + '|' + id)?.v ?? 0, col: PAL[k % 6] }));
    return {
      planes,
      tubes,
      order: tubes.slice().sort((a, b) => b.depth - a.depth),
      dots,
      legend,
      rest,
      total: L.total,
    };
  }, [L, rows, metric, W, H, label, fit]);

  const hover = (e: React.MouseEvent<SVGSVGElement>) => {
    const t = (e.target as Element).closest<SVGElement>('[data-t]');
    if (!t) {
      setCur(null);
      onTip(null);
      return;
    }
    const i = Number(t.dataset.t);
    setCur(i);
    const p = sc3.tubes[i].p;
    onTip({
      x: e.clientX + 14,
      y: e.clientY + 14,
      title: text.chain.replace('{n}', String(i + 1)),
      value: full(p.v),
      pct: pct((p.v / sc3.total) * 100),
    });
  };
  const leave = () => {
    setCur(null);
    onTip(null);
  };
  const lit = cur != null ? sc3.tubes[cur] : null;

  return (
    <div className="af-3w" style={withLegend ? undefined : { display: 'block' }}>
      <div
        className="af-sc af-sc3"
        role="region"
        aria-label={text.aria}
        tabIndex={W > width ? 0 : undefined}
      >
        <svg
          className={lit ? 'af-svg af-3d dim' : 'af-svg af-3d'}
          width={W}
          height={H}
          viewBox={`0 0 ${W} ${H}`}
          role="img"
          aria-label={text.aria}
          onMouseMove={hover}
          onMouseLeave={leave}
        >
          {sc3.planes.map((pl) => (
            <g key={pl.c}>
              <polygon
                points={pl.poly.map((p) => f1(p[0]) + ',' + f1(p[1])).join(' ')}
                fill="var(--track)"
                fillOpacity={0.9}
                stroke="var(--line2)"
                strokeWidth={1.2}
              />
              <text className="af-ct" x={f1(pl.t[0])} y={f1(pl.t[1])} textAnchor="middle">
                {text.cols[pl.c]}
              </text>
            </g>
          ))}
          {sc3.order.map((t) => (
            <path
              key={t.i}
              className={lit?.i === t.i ? 'af-tube hl' : 'af-tube'}
              data-t={t.i}
              d={'M' + t.seg.map((q) => f1(q[0]) + ',' + f1(q[1])).join(' L')}
              fill="none"
              stroke={t.col}
              strokeWidth={(t.w * t.seg[0][2] * 0.85).toFixed(1)}
              strokeLinecap="round"
              strokeLinejoin="round"
              strokeOpacity={0.72}
            />
          ))}
          {sc3.dots.map((d) => (
            <g key={f1(d.x) + ',' + f1(d.y)}>
              <circle cx={f1(d.x)} cy={f1(d.y)} r={3.2} fill="var(--panel)" stroke="var(--tx2)" strokeWidth={1.2} />
              {d.lab && (
                <text className="af-nl3" x={f1(d.lab.x)} y={f1(d.lab.y)}>
                  {d.lab.s}
                </text>
              )}
            </g>
          ))}
        </svg>
        <div className={lit ? 'af-info on' : 'af-info'}>
          {lit && (
            <>
              <b>{text.chain.replace('{n}', String(lit.i + 1))}</b>
              <br />
              {lit.p.ids.map((id, c) => label(c, id)).join(' → ')}
            </>
          )}
        </div>
      </div>
      {withLegend && (
        <div className="af-lg">
          <h4>{text.legend}</h4>
          {sc3.legend.map((g) => (
            <div key={g.id}>
              <i style={{ background: g.col }} />
              {label(NC - 1, g.id)}
              <span>{fmtV(g.v)}</span>
            </div>
          ))}
          <div>
            <i style={{ background: 'var(--tx3)' }} />
            {text.rest.replace('{n}', String(sc3.rest))}
          </div>
        </div>
      )}
    </div>
  );
}
