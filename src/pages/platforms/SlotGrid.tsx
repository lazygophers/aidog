// 模型槽位网格：展开面板内，点格变输入框（带候选），回车保存、Esc 取消。折叠行不显示任何模型信息。
import { useState } from "react";
import type { TFunction } from "i18next";
import type { Platform, PlatformModels } from "../../services/api";
import { MODEL_SLOTS } from "../../domains/platforms/constants";
import { slotList } from "../../domains/platforms/slotValue";

/** 设计稿 8 槽：fable / jev 仅在已配置时出现。 */
export function visibleSlots(p: Platform) {
  const models = (p.models ?? {}) as Record<string, unknown>;
  return MODEL_SLOTS.filter((s) => (s.key !== "fable" && s.key !== "jev") || slotList(models[s.key] as never).length > 0);
}

export function SlotGrid({ platform: p, t, onSave, fallbackModels }: {
  platform: Platform; t: TFunction;
  onSave?: (p: Platform, models: PlatformModels) => Promise<void> | void;
  /** 未显式配置时的 registry 默认模型（只读提示，不写回） */
  fallbackModels?: string[];
}) {
  const slots = visibleSlots(p);
  const models = (p.models ?? {}) as Record<string, never>;
  const [editing, setEditing] = useState<string | null>(null);
  const [draft, setDraft] = useState("");
  const filled = slots.filter((s) => slotList(models[s.key]).length > 0).length;

  const commit = async (key: string) => {
    const list = draft.split(",").map((x) => x.trim()).filter(Boolean);
    setEditing(null);
    const cur = slotList(models[key]);
    if (list.join(",") === cur.join(",")) return;
    const next = { ...(p.models ?? {}) } as Record<string, unknown>;
    if (list.length === 0) delete next[key]; else next[key] = list;
    await onSave?.(p, next as PlatformModels);
  };

  return (
    <div data-testid="row-slot-grid">
      <div style={{ display: "flex", alignItems: "baseline", gap: 10, marginBottom: 8, fontSize: 14 }}>
        <b style={{ fontWeight: 650 }}>{t("platform.slots.title", "Model slots")}</b>
        <span className="num" data-testid="row-slot-count" style={{ color: "var(--text-tertiary)", fontVariantNumeric: "tabular-nums" }}>{filled}/{slots.length}</span>
        <span style={{ color: "var(--text-tertiary)" }}>{t("platform.slots.hint", "Click a cell to edit; the first model in a slot is primary.")}</span>
      </div>
      <div style={{ display: "grid", gridTemplateColumns: "repeat(auto-fill, minmax(190px, 1fr))", gap: 8 }}>
        {slots.map((s) => {
          const list = slotList(models[s.key]);
          const isEditing = editing === s.key;
          return (
            <div key={s.key} data-testid={`slot-${s.key}`} data-filled={list.length > 0 ? "true" : "false"}
              onClick={() => { if (!isEditing && onSave) { setEditing(s.key); setDraft(list.join(", ")); } }}
              style={{
                border: "1px solid var(--border)", borderRadius: 10, padding: "7px 10px", minWidth: 0, cursor: onSave ? "text" : "default",
                background: list.length > 0 ? "var(--card)" : "transparent",
              }}>
              <div style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{t(s.labelKey, s.key)}</div>
              {isEditing ? (
                <input autoFocus data-testid={`slot-input-${s.key}`} value={draft} list={`slot-opts-${p.id}`}
                  onChange={(e) => setDraft(e.target.value)}
                  onBlur={() => setEditing(null)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter") { e.preventDefault(); void commit(s.key); }
                    else if (e.key === "Escape") setEditing(null);
                  }}
                  onClick={(e) => e.stopPropagation()}
                  style={{ width: "100%", fontSize: 14, fontFamily: "var(--font-mono, monospace)", background: "transparent", border: "none", outline: "none", padding: 0, color: "var(--foreground)" }} />
              ) : (
                <div style={{ fontSize: 14, fontFamily: "var(--font-mono, monospace)", overflowWrap: "anywhere", color: list.length > 0 ? "var(--foreground)" : "var(--text-tertiary)" }}>
                  {list.length > 0 ? list.join(", ") : (s.key === "default" && fallbackModels && fallbackModels.length > 0 ? fallbackModels[0] : t("platform.slots.empty", "Not set"))}
                </div>
              )}
            </div>
          );
        })}
      </div>
      <datalist id={`slot-opts-${p.id}`}>
        {(p.available_models ?? []).map((m) => <option key={m} value={m} />)}
      </datalist>
    </div>
  );
}
