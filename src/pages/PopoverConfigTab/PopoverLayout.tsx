// ─── 浮窗配置页 JSX 区块（说明 / 编辑器 / 预览）──
// 自 PopoverConfigTab 主组件 JSX 外迁（arch 阶段6 S5），state/actions 在 usePopoverConfig。
import {
  DndContext,
  pointerWithin,
  DragOverlay,
} from "@dnd-kit/core";
import {
  renderGrid,
  type PopoverData,
} from "../../components/PopoverCards";
import type { PopoverConfigData } from "./usePopoverConfig";
import { TYPE_LABELS, GROUP_TYPES } from "./constants";
import { RowContainer } from "./RowContainer";
import { SortableCard } from "./SortableCard";
import { CardEditor } from "./CardEditor";
import { Button } from "@/components/ui/button";
import { StPageHead, StSec } from "../../components/settings/st";

export function PopoverLayout(d: PopoverConfigData) {
  const {
    t, loading, message, config, groups, groupDetails, platforms,
    todayStats, platformToday, statsCtx, activeItem,
    rowGroups, colsForRow, availableTypes,
    sensors, toggleVisible, removeItem, updateItem, addItem, setRowCols,
    showLayoutHint, handleDragStart, handleDragOver, handleDragEnd,
    previewValue, trendSummary,
  } = d;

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

  return (
    <div data-testid="popover-config">
      <StPageHead
        title={t("appSettings.popoverTab")}
        sub={t("popover.descGrid", "Tray popover content — toggle, 2D drag layout, columns per row, per-card size and color.")}
      />

      {/* 展示项布局编辑器 + 实时预览（draft state，即改即见；与真实浮窗共用 renderGrid） */}
      <StSec
        id="layout"
        first
        title={t("st.popover.layout", "Layout and preview")}
        sub={t("popover.previewHint", "Renders the popover with your current layout instantly — no save needed.")}
        right={<Button variant="ghost" size="sm" onClick={showLayoutHint}>{t("popover.rowHintBtn", "Layout help")}</Button>}
      >
        <div style={{ display: "grid", gridTemplateColumns: "minmax(0,1fr) 316px", gap: 28, paddingTop: 10 }} className="st-pgl">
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
                <div style={{ display: "flex", flexDirection: "column", gap: 10 }}>
                  {rowGroups.map((items, row) => (
                    <RowContainer
                      key={`row-${row}`}
                      row={row}
                      cols={colsForRow(row)}
                      items={items}
                      onSetCols={(c) => setRowCols(row, c)}
                    >
                      {items.map((item) => (
                        <SortableCard key={item.id} item={item}>
                          <CardEditor
                            item={item}
                            t={t}
                            platforms={platforms}
                            groups={groups}
                            summary={
                              item.item_type === "cost_trend" || item.item_type === "platform_metric" || GROUP_TYPES.has(item.item_type)
                                ? trendSummary(item)
                                : previewValue(item.item_type)
                            }
                            onToggleVisible={() => toggleVisible(item.id)}
                            onRemove={() => removeItem(item.id)}
                            onUpdate={(patch) => updateItem(item.id, patch)}
                          />
                        </SortableCard>
                      ))}
                    </RowContainer>
                  ))}
                </div>
                <DragOverlay>
                  {activeItem ? (
                    <div
                      style={{
                        padding: "8px 10px", borderRadius: 8, fontSize: 14, fontWeight: 500,
                        background: "var(--accent-subtle)", border: "1px solid var(--accent)",
                        boxShadow: "var(--shadow-lg)",
                      }}>
                      {t(TYPE_LABELS[activeItem.item_type].key, TYPE_LABELS[activeItem.item_type].fallback)}
                    </div>
                  ) : null}
                </DragOverlay>
              </DndContext>
            )}
          </div>
          <div data-testid="popover-preview" style={{ minWidth: 0 }}>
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
              + {t(TYPE_LABELS[ty].key, TYPE_LABELS[ty].fallback)}
            </button>
          ))}
          {availableTypes.length === 0 && <span className="st-hint">{t("st.popover.allAdded", "Every item is already on the popover.")}</span>}
        </div>
      </StSec>

      {message && <div className="st-hint">{message}</div>}
    </div>
  );
}
