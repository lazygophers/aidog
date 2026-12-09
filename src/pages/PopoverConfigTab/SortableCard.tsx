// ─── 单卡（sortable wrapper）：左侧手柄拖拽 + 名称 + 尺寸小标 ──
// PointerSensor，不依赖 WKWebView HTML5 DnD。点名称打开该项的编辑对话框。
import type { CSSProperties } from "react";
import { useSortable } from "@dnd-kit/sortable";
import { CSS } from "@dnd-kit/utilities";
import { GripVertical } from "lucide-react";
import type { PopoverItem } from "../../services/api";

export function SortableCard({ item, label, sizeLabel, handleLabel, onOpen, onCycleSize }: {
  item: PopoverItem;
  label: string;
  sizeLabel: string;
  handleLabel: string;
  onOpen: () => void;
  onCycleSize: () => void;
}) {
  const { attributes, listeners, setNodeRef, setActivatorNodeRef, transform, transition, isDragging } = useSortable({ id: item.id });
  const style: CSSProperties = {
    transform: CSS.Transform.toString(transform),
    transition,
    opacity: isDragging ? 0.5 : item.visible ? 1 : 0.5,
    zIndex: isDragging ? 10 : undefined,
  };
  return (
    <div ref={setNodeRef} style={style} className={`pv-chip${isDragging ? " drag" : ""}${item.visible ? "" : " off"}`} data-testid={`popover-card-${item.id}`} data-state={item.visible ? "visible" : "hidden"}>
      <span ref={setActivatorNodeRef} {...attributes} {...listeners} className="pv-grip" aria-label={handleLabel}>
        <GripVertical size={14} aria-hidden />
      </span>
      <button type="button" className="pv-nm" onClick={onOpen} data-testid={`popover-open-${item.id}`}>{label}</button>
      <button type="button" className="pv-sz" onClick={onCycleSize} data-testid={`popover-size-${item.id}`} data-size={item.size ?? "m"}>{sizeLabel}</button>
    </div>
  );
}
