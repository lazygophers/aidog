// 额度同心环：每个平台取最紧张档的已用比例，最多 3 环（外 → 内按已用比例降序）；
// 图例行不设上限（全部条目可见），环只取前 3。无数据 → 灰色空环 + 「—」。
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";

export interface QuotaRingItem {
  id: string;
  name: string;
  /** 窗口说明（维度 · 重置方式） */
  window: string;
  /** 已用百分比 0-100 */
  pct: number;
}

const COLORS = ["var(--hm-purple)", "var(--chart-3)", "var(--chart-1)"];
const R = [40, 31, 22];
const SW = 8;

/** 剩余百分比 = 100 − 已显示的已用百分比（不足 1% 按 1% 计，与图例「<1%」一致），夹在 [0, 100]。 */
const remainPct = (pct: number) => Math.max(0, 100 - (pct > 0 && pct < 1 ? 1 : Math.round(pct)));

export function QuotaRings({ items }: { items: QuotaRingItem[] }) {
  // 首帧环为空，下一帧补间到目标值（入场填充动画）
  const { t } = useTranslation();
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
              {/* 不足 1% 不画：strokeLinecap round 在极短弧上只剩一个圆点，像坏掉的进度 */}
              {it && it.pct >= 1 && (
                <circle data-testid="home-quota-ring" data-pct={it.pct} cx={48} cy={48} r={r} fill="none" stroke={COLORS[i]} strokeWidth={SW} strokeLinecap="round"
                  strokeDasharray={c} strokeDashoffset={on ? c * (1 - f) : c} />
              )}
            </g>
          );
        })}
      </svg>
      <div className="hm-legend">
        {items.length === 0 && <div style={{ gridTemplateColumns: "1fr", color: "var(--muted-foreground)" }}>—</div>}
        {items.map((it, i) => (
          <div key={it.id} data-testid="home-quota-row" title={`${it.name} · ${it.window}`}>
            <i style={{ background: COLORS[i % COLORS.length] }} />
            <span className="n">{it.name}<em>{it.window}</em></span>
            <span className="pc" dir={it.pct > 0 ? "ltr" : undefined} data-testid="home-quota-pct" data-state={it.pct > 0 ? "used" : "unused"}>{it.pct <= 0 ? t("home.quotaUnused", "Unused") : it.pct < 1 ? "<1%" : `${Math.round(it.pct)}%`}</span>
            <span className="rm" data-testid="home-quota-remain" data-value={remainPct(it.pct)}>{t("home.quotaRemain", { pct: `${remainPct(it.pct)}%` })}</span>
          </div>
        ))}
      </div>
    </div>
  );
}
