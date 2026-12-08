// 今日花费预算条：预算 = 启用平台中「每日重置 · 美元」手动预算之和（platform.manual_budgets）。无预算 → 空条 + 「—」。
import { useEffect, useState } from "react";
import { formatMoney } from "../../utils/formatters";

export function BudgetBar({ cost, budget }: { cost: number; budget: number }) {
  const [on, setOn] = useState(false);
  useEffect(() => { const id = requestAnimationFrame(() => setOn(true)); return () => cancelAnimationFrame(id); }, []);
  const has = budget > 0;
  const f = has ? Math.min(1, cost / budget) : 0;
  const w = on ? f * 100 : 0;
  return (
    <div className="hm-bar" data-testid="home-budget-bar" data-has-budget={has ? "yes" : "no"}>
      {has && <span className="mk" data-testid="home-budget-marker" style={{ insetInlineStart: `${w}%` }} />}
      <div className="track">
        <div className={`fill${f >= 1 ? " over" : f >= 0.8 ? " hot" : ""}`} style={{ width: `${w}%` }} />
      </div>
      <div className="ticks" style={{ direction: "ltr" }}>
        {has ? [0, 0.25, 0.5, 0.75, 1].map(p => <span key={p}>{formatMoney(budget * p)}</span>) : <span>—</span>}
      </div>
    </div>
  );
}
