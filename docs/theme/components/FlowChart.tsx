import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Flow3D } from './Flow3D';
import {
  COL_IDS,
  type FlowLayout,
  type FlowLink,
  layout,
  METRICS,
  type Metric,
  NODE_W,
  OTHER,
  type PlatId,
  ROWS,
} from './flowModel';
import type { HomeLang } from './homeData';
import { HOME_TEXT, PLAT_NAMES } from './homeText';

const INNER_H = 230;
const DOT_IDS = ['a', 'b', 'c'];
const LAB_W = 190;

interface Lit {
  l: Set<number>;
  n: Set<string>;
}
interface Tip {
  x: number;
  y: number;
  title: string;
  value: string;
  pct: string;
}

const cw = (ch: string) => ((ch.codePointAt(0) ?? 0) > 0x2e7f ? 12 : 6.4);
const tw = (s: string) => [...s].reduce((w, ch) => w + cw(ch), 0);
function fit(s: string, budget: number): string {
  if (tw(s) <= budget) return s;
  const chars = [...s];
  let n = chars.length;
  while (n > 0 && tw(chars.slice(0, n).join('')) + 6.4 > budget) n--;
  return n > 0 ? chars.slice(0, n).join('') + '…' : '…';
}

const fmtInt = (n: number) => Math.round(n).toLocaleString('en-US');
function fmtV(m: Metric, v: number): string {
  if (m === 'cost') return '$' + (v / 100).toFixed(2);
  if (m === 'tokens')
    return v >= 1e6
      ? (v / 1e6).toFixed(2) + 'M'
      : v >= 1e3
        ? Math.round(v / 1e3) + 'K'
        : String(v);
  return fmtInt(v);
}
const pctS = (p: number) => (p > 0 && p < 0.1 ? '<0.1%' : p.toFixed(1) + '%');

function reach(links: FlowLink[], start: string, dir: 'up' | 'down', out: Lit) {
  for (const l of links) {
    const hit = dir === 'up' ? l.b.key === start : l.a.key === start;
    if (hit && !out.l.has(l.k)) {
      out.l.add(l.k);
      const next = dir === 'up' ? l.a.key : l.b.key;
      out.n.add(next);
      reach(links, next, dir, out);
    }
  }
}

function litFor(L: FlowLayout, link: number | null, node: string | null): Lit {
  const out: Lit = { l: new Set(), n: new Set() };
  if (link != null) {
    const l = L.links[link];
    out.l.add(l.k);
    out.n.add(l.a.key);
    out.n.add(l.b.key);
    reach(L.links, l.a.key, 'up', out);
    reach(L.links, l.b.key, 'down', out);
  } else if (node) {
    out.n.add(node);
    reach(L.links, node, 'up', out);
    reach(L.links, node, 'down', out);
  }
  return out;
}

/** 请求流向图（界面示意）：6 列桑基图，演示数据，悬停高亮上下游。 */
export function FlowChart({ lang }: { lang: HomeLang }) {
  const t = HOME_TEXT[lang].flow;
  const [metric, setMetric] = useState<Metric>('tokens');
  const [width, setWidth] = useState(1100);
  const [view, setView] = useState<'sankey' | '3d'>('sankey');
  const [lit, setLit] = useState<Lit | null>(null);
  const [tip, setTip] = useState<Tip | null>(null);
  const box = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const sync = () => setWidth(el.clientWidth || 1100);
    sync();
    const ro = new ResizeObserver(sync);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const L = useMemo(() => layout(metric, INNER_H), [metric]);
  const NC = COL_IDS.length;
  const pitch = Math.max(150, (width - NODE_W - LAB_W) / (NC - 1));
  const svgW = (NC - 1) * pitch + NODE_W + LAB_W;
  const nx = (ci: number) => 4 + ci * pitch;

  const label = useCallback(
    (ci: number, id: string): string => {
      if (id === OTHER) return t.other;
      if (ci === 1) return t.classes[id as keyof typeof t.classes];
      if (ci === 2) return t.groups[id as keyof typeof t.groups];
      if (ci === 4) return t.plats[id as PlatId] ?? PLAT_NAMES[id as PlatId];
      return id;
    },
    [t],
  );
  const full = (v: number) =>
    metric === 'cost'
      ? '$' + (v / 100).toFixed(2)
      : metric === 'tokens'
        ? fmtInt(v) + ' ' + t.unitTokens
        : fmtInt(v) + ' ' + t.unitRequests;

  const onMove = (e: React.MouseEvent<SVGSVGElement>) => {
    const target = (e.target as Element).closest<SVGElement>(
      '[data-k],[data-n]',
    );
    if (!target) {
      setLit(null);
      setTip(null);
      return;
    }
    const x = e.clientX + 14;
    const y = e.clientY + 14;
    if (target.dataset.k != null) {
      const l = L.links[Number(target.dataset.k)];
      setLit(litFor(L, l.k, null));
      setTip({
        x,
        y,
        title: label(l.a.ci, l.a.id) + ' → ' + label(l.b.ci, l.b.id),
        value: full(l.v),
        pct: pctS((l.v / L.total) * 100),
      });
    } else if (target.dataset.n) {
      const n = L.nm.get(target.dataset.n);
      if (!n) return;
      setLit(litFor(L, null, n.key));
      setTip({
        x,
        y,
        title: label(n.ci, n.id),
        value: full(n.v),
        pct: pctS((n.v / L.colSum[n.ci]) * 100),
      });
    }
  };
  const clear = () => {
    setLit(null);
    setTip(null);
  };

  return (
    <div className="af" ref={box}>
      <div className="af-h">
        <h2 className="af-title">{t.title}</h2>
        <small>{view === '3d' ? t.hint3d : t.hint}</small>
        <span className="af-r">
          <button
            type="button"
            className="af-b"
            data-testid="flow-view-toggle"
            onClick={() => {
              clear();
              setView(view === '3d' ? 'sankey' : '3d');
            }}
          >
            {view === '3d' ? t.viewSankey : t.view3d}
          </button>
          <span className="af-sep" />
          {METRICS.map((m) => (
            <button
              type="button"
              key={m}
              className={metric === m ? 'af-b on' : 'af-b'}
              aria-pressed={metric === m}
              onClick={() => setMetric(m)}
            >
              {t.metrics[m]}
            </button>
          ))}
        </span>
      </div>
      {view === '3d' ? (
        <Flow3D
          L={L}
          rows={ROWS}
          metric={metric}
          width={width}
          height={INNER_H + 34}
          text={{
            cols: t.cols,
            legend: t.legend,
            rest: t.rest,
            chain: t.chain,
            aria: t.aria3d,
          }}
          label={label}
          fmtV={(v) => fmtV(metric, v)}
          full={full}
          pct={pctS}
          fit={fit}
          onTip={setTip}
        />
      ) : (
      <div
        className="af-sc"
        role="region"
        aria-label={t.title}
        tabIndex={svgW > width ? 0 : undefined}
      >
        <svg
          className={lit ? 'af-svg dim' : 'af-svg'}
          width={svgW}
          height={L.height}
          viewBox={`0 0 ${svgW} ${L.height}`}
          role="img"
          aria-label={t.ariaLabel + ': ' + t.cols.join(', ')}
          onMouseMove={onMove}
          onMouseLeave={clear}
        >
          {t.cols.map((c, ci) => (
            <text className="af-ct" key={c} x={nx(ci)} y={11}>
              {c}
            </text>
          ))}
          <defs>
            {L.links.map((l) => {
              if (l.v / L.total <= 0.035) return null;
              const x0 = nx(l.ci) + NODE_W;
              const x1 = nx(l.ci + 1);
              const m = (x0 + x1) / 2;
              const cy1 = l.y1 + l.w / 2;
              const cy2 = l.y2 + l.w / 2;
              return (
                <path
                  key={l.k}
                  id={`afp${l.k}`}
                  d={`M${x0},${cy1} C${m},${cy1} ${m},${cy2} ${x1},${cy2}`}
                />
              );
            })}
          </defs>
          {L.links.map((l) => {
            const x0 = nx(l.ci) + NODE_W;
            const x1 = nx(l.ci + 1);
            const m = (x0 + x1) / 2;
            const d = `M${x0},${l.y1} C${m},${l.y1} ${m},${l.y2} ${x1},${l.y2} L${x1},${l.y2 + l.w} C${m},${l.y2 + l.w} ${m},${l.y1 + l.w} ${x0},${l.y1 + l.w}Z`;
            return (
              <path
                key={l.k}
                className={lit?.l.has(l.k) ? 'af-rib hl' : 'af-rib'}
                d={d}
                fill={l.b.col}
              />
            );
          })}
          {L.links.map((l) => {
            const share = l.v / L.total;
            if (share <= 0.035) return null;
            const count = share > 0.2 ? 3 : share > 0.1 ? 2 : 1;
            const dur = 5 + (l.k % 4) * 0.8;
            return DOT_IDS.slice(0, count).map((id, q) => (
              <circle
                key={`${l.k}-${id}`}
                className={lit?.l.has(l.k) ? 'af-dt hl' : 'af-dt'}
                r={2.2}
                fill="var(--panel)"
                stroke={l.b.col}
                strokeWidth={1.4}
              >
                <animateMotion
                  dur={`${dur.toFixed(1)}s`}
                  begin={`-${((q * dur) / count + l.k * 0.37).toFixed(2)}s`}
                  repeatCount="indefinite"
                >
                  <mpath href={`#afp${l.k}`} />
                </animateMotion>
              </circle>
            ));
          })}
          {L.links.map((l) => {
            const x0 = nx(l.ci) + NODE_W;
            const x1 = nx(l.ci + 1);
            const m = (x0 + x1) / 2;
            const cy1 = l.y1 + l.w / 2;
            const cy2 = l.y2 + l.w / 2;
            return (
              <path
                key={l.k}
                className="af-hit"
                data-k={l.k}
                d={`M${x0},${cy1} C${m},${cy1} ${m},${cy2} ${x1},${cy2}`}
                fill="none"
                stroke="transparent"
                strokeWidth={Math.max(l.w, 8)}
              />
            );
          })}
          {L.nodes.map((n) => {
            const two = n.h >= 26;
            const x = nx(n.ci) + NODE_W + 6;
            const cy = n.y + n.h / 2;
            const avail = (n.ci === NC - 1 ? LAB_W : pitch) - NODE_W - 14;
            const name = label(n.ci, n.id);
            const val = fmtV(metric, n.v);
            const vp = val + ' · ' + pctS((n.v / L.colSum[n.ci]) * 100);
            return (
              <g
                key={n.key}
                className={lit?.n.has(n.key) ? 'af-nd hl' : 'af-nd'}
                data-n={n.key}
              >
                <rect
                  x={nx(n.ci)}
                  y={n.y}
                  width={NODE_W}
                  height={n.h}
                  rx={3}
                  fill={n.col}
                  fillOpacity={n.ci === 0 ? 0.6 : 1}
                />
                {two ? (
                  <>
                    <text className="af-nl" x={x} y={cy - 2}>
                      {fit(name, avail)}
                    </text>
                    <text className="af-nv" x={x} y={cy + 11}>
                      {fit(vp, avail)}
                    </text>
                  </>
                ) : (
                  <text className="af-nl" x={x} y={cy + 4}>
                    {fit(name, Math.max(24, avail - tw(val) - 10))}
                    <tspan className="af-nv" dx={6}>
                      {val}
                    </tspan>
                  </text>
                )}
              </g>
            );
          })}
        </svg>
      </div>
      )}
      {tip && (
        <div
          className="af-tip"
          style={{ left: tip.x, top: tip.y }}
          role="presentation"
        >
          <b>{tip.title}</b>
          <br />
          <span className="n">{tip.value}</span> ·{' '}
          <span className="n">{tip.pct}</span>
        </div>
      )}
    </div>
  );
}
