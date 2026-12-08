// 额度同心环：每个平台取最紧张窗口的已用比例，最多 3 环（外 → 内按已用比例降序）。
// 数据源 platformApi.quotaWindowLevels（Home.load 汇总后传入）；无数据 → 灰色空环 + 「—」。
import { useEffect, useState } from "react";

export interface QuotaRingItem {
  id: string;
  name: string;
  /** 窗口说明（维度 · 重置方式） */
  window: string;
  /** 已用百分比 0-100 */
  pct: number;
  /** 剩余量文案；空 = 不显示 */
  left: string;
}

const COLORS = ["var(--hm-purple)", "var(--chart-3)", "var(--chart-1)"];
const R = [40, 31, 22];
const SW = 8;

export function QuotaRings({ items, leftLabel }: { items: QuotaRingItem[]; leftLabel: (v: string) => string }) {
  // 首帧环为空，下一帧补间到目标值（入场填充动画）
  const [on, setOn] = useState(false);
  useEffect(() => { const id = requestAnimationFrame(() => setOn(true)); return () => cancelAnimationFrame(id); }, []);
  const shown = items.slice(0, 3);
  return (
    <div className="hm-quota" data-testid="home-quota">
      <svg className="hm-rings" viewBox="0 0 96 96" role="img" aria-hidden style={{ direction: "ltr" }}>
        {R.map((r, i) => {
          const c = 2 * Math.PI * r;
          const it = shown[i];
          const f = it ? Math.min(1, Math.max(0, it.pct / 100)) : 0;
          return (
            <g key={r} transform="rotate(-90 48 48)">
              <circle cx={48} cy={48} r={r} fill="none" stroke="var(--secondary)" strokeWidth={SW} />
              {it && (
                <circle data-testid="home-quota-ring" data-pct={it.pct} cx={48} cy={48} r={r} fill="none" stroke={COLORS[i]} strokeWidth={SW} strokeLinecap="round"
                  strokeDasharray={c} strokeDashoffset={on ? c * (1 - f) : c} />
              )}
            </g>
          );
        })}
      </svg>
      <div className="hm-legend">
        {shown.length === 0 && <div style={{ gridTemplateColumns: "1fr", color: "var(--muted-foreground)" }}>—</div>}
        {shown.map((it, i) => (
          <div key={it.id} data-testid="home-quota-row" title={`${it.name} · ${it.window}`}>
            <i style={{ background: COLORS[i] }} />
            <span className="n">{it.name}<em>{it.window}{it.left ? ` · ${leftLabel(it.left)}` : ""}</em></span>
            <span className="pc">{Math.round(it.pct)}%</span>
          </div>
        ))}
      </div>
    </div>
  );
}
