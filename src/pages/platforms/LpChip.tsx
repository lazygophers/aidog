// L 芯片：行首序号旁的「L8」，点击弹小浮层（Popover，非抽屉）步进档位 L（1-10）。组内先后只用于显示排序，不展示、不参与调度。
import { useState } from "react";
import type { TFunction } from "i18next";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { LevelPriorityInput } from "./LevelPriorityInput";

function Stepper({ label, value, min, max, onChange, testId }: {
  label: string; value: number; min: number; max: number; onChange: (v: number) => void; testId: string;
}) {
  const btn: React.CSSProperties = {
    width: 26, height: 26, borderRadius: 8, border: "1px solid var(--border)", background: "transparent",
    color: "var(--foreground)", cursor: "pointer", fontSize: 14, lineHeight: 1, padding: 0,
  };
  return (
    <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 10 }}>
      <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>{label}</span>
      <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
        <button type="button" data-testid={`${testId}-dec`} aria-label={`${label} -`} disabled={value <= min} style={btn} onClick={() => onChange(Math.max(min, value - 1))}>{"\u2212"}</button>
        <LevelPriorityInput testId={testId} value={value} min={min} max={max} onChange={onChange} />
        <button type="button" data-testid={`${testId}-inc`} aria-label={`${label} +`} disabled={value >= max} style={btn} onClick={() => onChange(Math.min(max, value + 1))}>+</button>
      </span>
    </div>
  );
}

export function LpChip({ level, effect, onLevel, t }: {
  level: number; effect: string; onLevel: (v: number) => void; t: TFunction;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" data-testid="row-lp-chip" className="hit24" onClick={(e) => e.stopPropagation()}
          title={t("group.lp.chipHint", { level, defaultValue: "Tier L{{level}} (1–10): higher tiers are used first. Click to change" })}
          style={{
            fontFamily: "var(--font-mono, monospace)", fontSize: 14, fontWeight: 600, whiteSpace: "nowrap", cursor: "pointer",
            padding: "1px 7px", borderRadius: 6, border: "1px solid var(--border)", background: "var(--secondary)", color: "var(--foreground)",
          }}>
          L{level}
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" onClick={(e) => e.stopPropagation()} style={{ width: 290, display: "flex", flexDirection: "column", gap: 10 }}>
        <Stepper label={t("group.lp.level", "Tier L (1-10)")} value={level} min={1} max={10} onChange={onLevel} testId="row-level" />
        <div data-testid="row-lp-effect" style={{ fontSize: 14, lineHeight: 1.5, color: "var(--text-secondary)", borderTop: "1px solid var(--border)", paddingTop: 8 }}>{effect}</div>
      </PopoverContent>
    </Popover>
  );
}
