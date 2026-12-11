import { useEffect, useId, useRef, useState } from "react";
import { seriesColor } from "@/components/charts";

/** 请求趋势：按序列堆叠的柱 + 上一周期虚线 + 「现在」竖线（设计稿 J3 stats）。自绘 SVG，宽度随容器伸缩。 */
export interface TrendSeries { key: string; label: string }
export interface TrendRow { x: number; [k: string]: number }

export function TrendChart({ rows, series, prev, domain, bucketMs: bw, nowMs, nowLabel, prevLabel, otherLabel, tickLabel, valueFormat, height = 270, testId }: {
  rows: TrendRow[];
  /** 按总量降序；超过 6 条时第 6 条起并入「其他」 */
  series: TrendSeries[];
  /** 上一周期逐桶总量，x 已平移到当前窗口 */
  prev?: { x: number; v: number }[];
  domain: [number, number];
  bucketMs: number;
  nowMs?: number;
  nowLabel?: string;
  prevLabel?: string;
  otherLabel: (n: number) => string;
  tickLabel: (x: number) => string;
  valueFormat: (n: number) => string;
  height?: number;
  testId?: string;
}) {
  const ref = useRef<HTMLDivElement>(null);
  const clipId = `tc-clip-${useId().replace(/:/g, "")}`;
  const [w, setW] = useState(640);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    setW(el.clientWidth || 640);
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => setW(el.clientWidth || 640));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const MAIN = 5;
  const shown = series.length > MAIN + 1 ? series.slice(0, MAIN) : series;
  const rest = series.length > MAIN + 1 ? series.slice(MAIN) : [];
  const legend: TrendSeries[] = rest.length ? [...shown, { key: "__other", label: otherLabel(rest.length) }] : shown;
  const colorOf = (i: number, key: string) => (key === "__other" ? "var(--muted-foreground)" : seriesColor(i));
  // 后端桶按粒度取整，首桶起点可能早于窗口；整桶在窗口外的不画，跨边界的由裁剪区裁掉
  const stacks = rows.filter((r) => r.x + bw > domain[0] && r.x < domain[1]).map((r) => {
    const segs = legend.map((s) => ({ key: s.key, v: s.key === "__other" ? rest.reduce((a, b) => a + (r[b.key] ?? 0), 0) : (r[s.key] ?? 0) }));
    return { x: r.x, segs, total: segs.reduce((a, b) => a + b.v, 0) };
  });
  const maxV = Math.max(1, ...stacks.map((s) => s.total), ...(prev ?? []).map((p) => p.v));
  const mag = 10 ** Math.floor(Math.log10(maxV));
  const stepV = [1, 2, 2.5, 5, 10].map((m) => m * mag).find((s) => maxV / s <= 6) ?? 10 * mag;
  const top = Math.ceil(maxV / stepV) * stepV;
  const ticksY: number[] = [];
  for (let v = 0; v <= top + 1e-9; v += stepV) ticksY.push(v);
  const L = 44, R = 8, T = 18, B = 26;
  const iw = Math.max(40, w - L - R), ih = height - T - B;
  const [d0, d1] = domain;
  const sx = (x: number) => L + ((x - d0) / (d1 - d0)) * iw;
  const sy = (v: number) => T + ih - (v / top) * ih;
  const barW = Math.max(2, (bw / (d1 - d0)) * iw * 0.72);
  const tickEvery = Math.max(1, Math.ceil(((d1 - d0) / bw) / Math.max(2, Math.floor(iw / 70))));
  const ticksX: number[] = [];
  for (let x = d0, i = 0; x < d1; x += bw, i++) if (i % tickEvery === 0) ticksX.push(x);
  const fmtY = (v: number) => (v >= 1000 ? `${v / 1000}k` : String(v));
  const prevPath = prev && prev.length > 1 ? prev.map((p, i) => `${i ? "L" : "M"}${sx(p.x + bw / 2).toFixed(1)},${sy(p.v).toFixed(1)}`).join("") : "";
  const labelPt = prev && prev.length ? prev.reduce((b, p) => (Math.abs(p.x - (d0 + 0.62 * (d1 - d0))) < Math.abs(b.x - (d0 + 0.62 * (d1 - d0))) ? p : b), prev[0]!) : undefined;
  const showNow = nowMs != null && nowMs >= d0 && nowMs <= d1;
  return (
    <div ref={ref} className="ins-tc" data-testid={testId}>
      <svg width={w} height={height} role="img" aria-label="trend">
        <defs><clipPath id={clipId}><rect x={L} y={0} width={iw} height={height} /></clipPath></defs>
        {ticksY.map((v) => (
          <g key={v}>
            <line x1={L} x2={L + iw} y1={sy(v)} y2={sy(v)} stroke="var(--border)" strokeWidth={1} />
            <text x={L - 8} y={sy(v) + 4} textAnchor="end" className="ax">{fmtY(v)}</text>
          </g>
        ))}
        {ticksX.map((x) => <text key={x} x={sx(x) + barW / 2} y={height - 6} textAnchor="middle" className="ax">{tickLabel(x)}</text>)}
        <g clipPath={`url(#${clipId})`}>
        {stacks.map((s) => {
          let acc = 0;
          return (
            <g key={s.x} className="tc-col" data-x={s.x}>
              {s.segs.map((g, i) => {
                if (g.v <= 0) return null;
                const y0 = sy(acc + g.v), y1 = sy(acc);
                acc += g.v;
                return <rect key={g.key} x={sx(s.x)} y={y0} width={barW} height={Math.max(0.5, y1 - y0)} fill={colorOf(i, g.key)} />;
              })}
              <rect x={sx(s.x) - 1} y={T} width={barW + 2} height={ih} fill="transparent"><title>{`${tickLabel(s.x)}  ${valueFormat(s.total)}`}</title></rect>
            </g>
          );
        })}
        </g>
        {prevPath && (
          <g clipPath={`url(#${clipId})`}>
            <path d={prevPath} fill="none" stroke="var(--ins-tx2)" strokeWidth={1.4} strokeDasharray="4 3" data-testid="trend-prev" />
            {prevLabel && labelPt && <text x={sx(labelPt.x + bw / 2) + 6} y={sy(labelPt.v) - 8} className="ax">{prevLabel}</text>}
          </g>
        )}
        {showNow && (
          <g data-testid="trend-now">
            <line x1={sx(nowMs!)} x2={sx(nowMs!)} y1={T - 6} y2={T + ih} stroke="var(--accent)" strokeWidth={1.4} />
            {nowLabel && <text x={sx(nowMs!) + 4} y={T - 6} className="ax" style={{ fill: "var(--accent)" }}>{nowLabel}</text>}
          </g>
        )}
      </svg>
      <div className="ins-leg">
        {legend.map((s, i) => <span key={s.key}><i style={{ background: colorOf(i, s.key) }} />{s.label}</span>)}
      </div>
    </div>
  );
}
