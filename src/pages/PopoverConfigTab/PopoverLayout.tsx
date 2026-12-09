// ─── 浮窗配置页 JSX 区块（说明 / 编辑器 / 预览）──
// 自 PopoverConfigTab 主组件 JSX 外迁（arch 阶段6 S5），state/actions 在 usePopoverConfig。
// J3 稿：每行一张卡（行号 / 列数 / 芯片 / 列数分段 / 删行），芯片 = 手柄 + 名称 + 尺寸小标，点名称打开该项编辑对话框；
// 右侧实时预览卡；「布局说明」收进页头「…」。
import { useState } from "react";
import {
  DndContext,
  pointerWithin,
  DragOverlay,
} from "@dnd-kit/core";
import { Plus } from "lucide-react";
import {
  renderGrid,
  type PopoverData,
} from "../../components/PopoverCards";
import type { PopoverConfigData } from "./usePopoverConfig";
import { TYPE_LABELS, GROUP_TYPES, SIZE_OPTIONS } from "./constants";
import { RowContainer } from "./RowContainer";
import { SortableCard } from "./SortableCard";
import { CardEditor } from "./CardEditor";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StDialogMenu, StPageHead, StSec } from "../../components/settings/st";

export function PopoverLayout(d: PopoverConfigData) {
  const {
    t, loading, message, config, groups, groupDetails, platforms,
    todayStats, platformToday, statsCtx, activeItem,
    rowGroups, colsForRow, availableTypes,
    sensors, toggleVisible, removeItem, removeRow, updateItem, addItem, setRowCols,
    handleDragStart, handleDragOver, handleDragEnd,
    previewValue, trendSummary,
  } = d;
  const [editId, setEditId] = useState<string | null>(null);
  const editItem = editId ? rowGroups.flat().find((i) => i.id === editId) ?? null : null;

  if (loading) {
    return <div className="text-secondary" style={{ fontSize: 14, padding: 20 }}>{t("common.loading", "Loading...")}</div>;
  }

  // 实时预览数据：用 draft config + 已轮询 stats 合成 PopoverData（与真实浮窗共用 renderGrid）。
  const previewData: PopoverData = {
    config,
    entries: [], // platform_balance 余额行来自托盘配置，预览不可得，此处留空（卡片自隐）。
    today_stats: todayStats ?? { tokens: 0, input_tokens: 0, output_tokens: 0, cache_tokens: 0, cache_rate: 0, cost: 0, total_requests: 0 },
    platform_today: platformToday,
    proxy_running: true,
    proxy_port: 0,
  };

  const labelOf = (ty: keyof typeof TYPE_LABELS) => t(TYPE_LABELS[ty].key, TYPE_LABELS[ty].fallback);
  const sizeLabel = (s: string) => t(`popover.size_${s}`, s === "s" ? "Small" : s === "l" ? "Large" : "Medium");

  return (
    <div data-testid="popover-config">
      <StPageHead
        title={t("appSettings.popoverTab")}
        sub={t("popover.descGrid", "Tray popover content — toggle, 2D drag layout, columns per row, per-card size and color.")}
        acts={
          <StDialogMenu
            testId="popover-more"
            items={[{
              key: "hint",
              label: t("popover.rowHintBtn", "Layout help"),
              content: <p className="st-hint" style={{ lineHeight: 1.6 }}>{t("popover.layoutHint", "Tip: adding an item creates a new row; drag the top-left handle to move across/within rows; each row supports 1-3 columns.")}</p>,
            }]}
          />
        }
      />

      {/* 展示项布局编辑器 + 实时预览（draft state，即改即见；与真实浮窗共用 renderGrid） */}
      <StSec
        id="layout"
        first
        title={t("st.popover.layout", "Layout and preview")}
        sub={t("popover.previewHint", "Renders the popover with your current layout instantly — no save needed.")}
      >
        <div className="pv-wrap st-pgl">
          <div style={{ minWidth: 0 }}>
            {rowGroups.length === 0 ? (
              <div className="st-empty">{t("popover.empty", "No items yet. Click \"Add item\".")}</div>
            ) : (
              <DndContext
                sensors={sensors}
                collisionDetection={pointerWithin}
                onDragStart={handleDragStart}
                onDragOver={handleDragOver}
                onDragEnd={handleDragEnd}
              >
                <div className="pv-rows">
                  {rowGroups.map((items, row) => (
                    <RowContainer
                      key={`row-${row}`}
                      row={row}
                      cols={colsForRow(row)}
                      items={items}
                      onSetCols={(c) => setRowCols(row, c)}
                      onRemove={() => removeRow(row)}
                    >
                      {items.map((item) => {
                        const scoped = item.item_type === "cost_trend" || item.item_type === "platform_metric" || GROUP_TYPES.has(item.item_type);
                        return (
                          <SortableCard
                            key={item.id}
                            item={item}
                            label={scoped ? `${labelOf(item.item_type)} · ${trendSummary(item)}` : labelOf(item.item_type)}
                            sizeLabel={sizeLabel(item.size ?? "m")}
                            handleLabel={t("popover.dragHandle", "Drag to move")}
                            onOpen={() => setEditId(item.id)}
                            onCycleSize={() => updateItem(item.id, { size: SIZE_OPTIONS[(SIZE_OPTIONS.indexOf(item.size ?? "m") + 1) % SIZE_OPTIONS.length] })}
                          />
                        );
                      })}
                    </RowContainer>
                  ))}
                </div>
                <DragOverlay>
                  {activeItem ? (
                    <div className="pv-chip drag">
                      <span className="pv-nm">{labelOf(activeItem.item_type)}</span>
                    </div>
                  ) : null}
                </DragOverlay>
              </DndContext>
            )}
            <button type="button" className="pv-add" data-testid="popover-add-row" onClick={() => document.getElementById("st-catalog")?.scrollIntoView?.({ block: "center", behavior: "smooth" })}>
              <Plus size={14} aria-hidden />{t("popover.addItem", "Add item")}
            </button>
          </div>
          <div data-testid="popover-preview" className="pv-prev" style={{ minWidth: 0 }}>
            <div className="pv-ph">{t("st.popover.live", "Live preview")}</div>
            {rowGroups.length === 0 ? (
              <div className="st-empty">{t("popover.empty", "No items yet. Click \"Add item\".")}</div>
            ) : (
              <div className="popover-root" style={{ margin: 0 }}>
                {renderGrid(config, previewData, groups, groupDetails, t, statsCtx)}
              </div>
            )}
          </div>
        </div>
      </StSec>

      <StSec id="catalog" title={t("st.popover.catalog", "Available items")} sub={t("st.popover.catalogDesc", "Click to add to a new row.")}>
        <div className="st-chips" data-testid="popover-catalog">
          {availableTypes.map((ty) => (
            <button key={ty} type="button" className="st-chip" data-testid={`popover-add-${ty}`} onClick={() => addItem(ty)}>
              {labelOf(ty)}
            </button>
          ))}
          {availableTypes.length === 0 && <span className="st-hint">{t("st.popover.allAdded", "Every item is already on the popover.")}</span>}
        </div>
      </StSec>

      {message && <div className="st-hint">{message}</div>}

      <Dialog open={editItem != null} onOpenChange={(o) => { if (!o) setEditId(null); }}>
        <DialogContent style={{ maxWidth: 520, maxHeight: "86vh", overflow: "auto" }}>
          <DialogHeader>
            <DialogTitle>{editItem ? labelOf(editItem.item_type) : ""}</DialogTitle>
            <DialogDescription className="sr-only">{t("popover.itemEdit", "Edit item")}</DialogDescription>
          </DialogHeader>
          {editItem && (
            <CardEditor
              item={editItem}
              t={t}
              platforms={platforms}
              groups={groups}
              summary={
                editItem.item_type === "cost_trend" || editItem.item_type === "platform_metric" || GROUP_TYPES.has(editItem.item_type)
                  ? trendSummary(editItem)
                  : previewValue(editItem.item_type)
              }
              onToggleVisible={() => toggleVisible(editItem.id)}
              onRemove={() => { removeItem(editItem.id); setEditId(null); }}
              onUpdate={(patch) => updateItem(editItem.id, patch)}
            />
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
