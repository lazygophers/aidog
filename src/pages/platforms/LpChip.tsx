// L·P 芯片：行首序号旁的「L8 · P1」，点击弹小浮层（Popover，非抽屉）步进档位 L（1-10）与组内优先 P（1-N）。
// P = 组内位置，写回走 group_platform_reorder（priority = 位置 + 1，与拖拽一致）。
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

export function LpChip({ level, position, total, effect, onLevel, onPosition, t }: {
  level: number; position: number; total: number; effect: string;
  onLevel: (v: number) => void; onPosition: (v: number) => void; t: TFunction;
}) {
  const [open, setOpen] = useState(false);
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <button type="button" data-testid="row-lp-chip" onClick={(e) => e.stopPropagation()}
          title={t("group.lp.title", "Tier L and in-group order P")}
          style={{
            fontFamily: "var(--font-mono, monospace)", fontSize: 14, fontWeight: 600, whiteSpace: "nowrap", cursor: "pointer",
            padding: "1px 7px", borderRadius: 6, border: "1px solid var(--border)", background: "var(--secondary)", color: "var(--foreground)",
          }}>
          L{level} {"\u00b7"} P{position}
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" onClick={(e) => e.stopPropagation()} style={{ width: 290, display: "flex", flexDirection: "column", gap: 10 }}>
        <Stepper label={t("group.lp.level", "Tier L (1-10)")} value={level} min={1} max={10} onChange={onLevel} testId="row-level" />
        <Stepper label={t("group.lp.order", "In-group order P")} value={position} min={1} max={Math.max(1, total)} onChange={onPosition} testId="row-priority" />
        <div data-testid="row-lp-effect" style={{ fontSize: 14, lineHeight: 1.5, color: "var(--text-secondary)", borderTop: "1px solid var(--border)", paddingTop: 8 }}>{effect}</div>
      </PopoverContent>
    </Popover>
  );
}
