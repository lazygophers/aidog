import { useEffect, useState } from "react";

/** per-group 候选优先级（1-10）数字输入框：失焦/回车提交，clamp 1-10，Esc 还原。列表页行与分组详情成员表共用。 */
export function LevelPriorityInput({ value, onChange, testId, title, min = 1, max = 10 }: {
  value: number; onChange: (v: number) => void; testId: string; title?: string; min?: number; max?: number;
}) {
  const [draft, setDraft] = useState(String(value));
  useEffect(() => { setDraft(String(value)); }, [value]);
  const commit = () => {
    const n = Math.round(Number(draft));
    const clamped = draft.trim() !== "" && Number.isFinite(n) ? Math.min(max, Math.max(min, n)) : value;
    setDraft(String(clamped));
    if (clamped !== value) onChange(clamped);
  };
  return (
    <input data-testid={testId} type="text" inputMode="numeric" title={title} value={draft}
      onChange={(e) => { if (/^-?\d{0,2}$/.test(e.target.value)) setDraft(e.target.value); }}
      onBlur={commit}
      onKeyDown={(e) => {
        if (e.key === "Enter") e.currentTarget.blur();
        else if (e.key === "Escape") { setDraft(String(value)); e.currentTarget.blur(); }
      }}
      onClick={(e) => e.stopPropagation()}
      style={{ width: 26, height: 18, lineHeight: 1, border: "1px solid var(--border)", borderRadius: 4,
        background: "transparent", color: "var(--text-secondary)", cursor: "pointer", fontSize: 14, padding: 0,
        fontFamily: "var(--font-mono, monospace)", textAlign: "center", flexShrink: 0, marginLeft: 2 }} />
  );
}
