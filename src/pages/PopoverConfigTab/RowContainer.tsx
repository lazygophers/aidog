// ─── 行卡（droppable）：行号 + 列数分段 + 删除整行 + 该行 grid 子项（J3 稿） ──
import type { ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { useDroppable } from "@dnd-kit/core";
import { SortableContext, rectSortingStrategy } from "@dnd-kit/sortable";
import { Trash2 } from "lucide-react";
import type { PopoverItem } from "../../services/api";
import { MAX_COLS } from "./constants";
import { StSeg } from "../../components/settings/st";

export function RowContainer({
  row, cols, items, onSetCols, onRemove, children,
}: {
  row: number;
  cols: number;
  items: PopoverItem[];
  onSetCols: (c: number) => void;
  onRemove: () => void;
  children: ReactNode;
}) {
  const { t } = useTranslation();
  const { setNodeRef, isOver } = useDroppable({ id: `row-${row}` });
  return (
    <div ref={setNodeRef} className={`pv-row${isOver ? " over" : ""}`} data-testid={`popover-row-${row}`}>
      <div className="pv-rl">
        <div className="pv-rt">
          <b>{t("popover.rowLabel", "Row {{n}}", { n: row + 1 })}</b>
          <small>{t("popover.cols", "Columns")} {cols}</small>
        </div>
        <SortableContext items={items.map((i) => i.id)} strategy={rectSortingStrategy}>
          <div className="pv-grid" style={{ gridTemplateColumns: `repeat(${Math.min(cols, MAX_COLS)}, minmax(0, 1fr))` }}>
            {children}
          </div>
        </SortableContext>
      </div>
      <div className="pv-rc">
        <StSeg
          value={String(cols) as "1" | "2" | "3"}
          label={t("popover.cols", "Columns")}
          onChange={(v) => onSetCols(Number(v))}
          options={[1, 2, 3].map((c) => ({ id: String(c) as "1" | "2" | "3", label: String(c), testId: `popover-cols-${row}-${c}` }))}
        />
        <button type="button" className="tp-ib" data-testid={`popover-row-remove-${row}`} aria-label={t("popover.removeRow", "Remove row")} title={t("popover.removeRow", "Remove row")} onClick={onRemove}>
          <Trash2 size={16} aria-hidden />
        </button>
      </div>
    </div>
  );
}
