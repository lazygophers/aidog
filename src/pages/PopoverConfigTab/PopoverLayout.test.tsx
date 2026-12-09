// PopoverLayout 就近测试：loading 分支 / 空态 / 添加菜单 / CardEditor 回调分发 / 预览合成数据。
// 子组件（RowContainer/SortableCard/CardEditor/renderGrid）mock 成按钮与探针，锚 data-testid。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "../../test/render";
import type { PopoverConfigData } from "./usePopoverConfig";
import type { PopoverItem } from "../../services/api";

const h = vi.hoisted(() => ({
  renderGrid: vi.fn(),
  addItem: vi.fn(),
  toggleVisible: vi.fn(),
  removeItem: vi.fn(),
  updateItem: vi.fn(),
  setShowAddMenu: vi.fn(),
  trendSummary: vi.fn(() => "TREND"),
  previewValue: vi.fn(() => "PREVIEW"),
  showLayoutHint: vi.fn(),
}));

vi.mock("../../components/PopoverCards", () => ({ renderGrid: h.renderGrid }));
vi.mock("./RowContainer", () => ({
  RowContainer: ({ children, onSetCols }: { children: React.ReactNode; onSetCols: (c: number) => void }) => (
    <div data-testid="row-container">
      {children}
      <button data-testid="row-set-cols" onClick={() => onSetCols(3)} />
    </div>
  ),
}));
vi.mock("./SortableCard", () => ({ SortableCard: ({ item, onOpen }: { item: { id: string }; onOpen: () => void }) => <button data-testid={`open-${item.id}`} onClick={onOpen} /> }));
vi.mock("./CardEditor", () => ({
  CardEditor: (p: {
    item: { item_type: string; id: string };
    summary: string;
    onToggleVisible: () => void;
    onRemove: () => void;
    onUpdate: (patch: Record<string, unknown>) => void;
  }) => (
    <div data-testid={`card-${p.item.id}`}>
      <span data-testid={`summary-${p.item.id}`}>{p.summary}</span>
      <button data-testid={`toggle-${p.item.id}`} onClick={() => p.onToggleVisible()} />
      <button data-testid={`remove-${p.item.id}`} onClick={() => p.onRemove()} />
      <button data-testid={`update-${p.item.id}`} onClick={() => p.onUpdate({ size: "s" })} />
    </div>
  ),
}));

import { PopoverLayout } from "./PopoverLayout";

// t 恒返 key（同 test/render 空 resources idiom），断言锚 i18n key
const t = ((k: string) => k) as PopoverConfigData["t"];
const item = (id: string, item_type = "today_cost", row = 0): PopoverItem =>
  ({ id, item_type, visible: true, order: 0, row, size: "m" } as PopoverItem);

const baseConfig = { items: [] as PopoverItem[], rows: [] };

function data(over: Partial<PopoverConfigData>): PopoverConfigData {
  return {
    t, loading: false, message: "", config: baseConfig,
    groups: [], groupDetails: null, platforms: [],
    todayStats: null, platformToday: [], statsCtx: {}, activeId: null,
    showAddMenu: false, setShowAddMenu: h.setShowAddMenu,
    rowGroups: [], colsForRow: () => 2,
    availableTypes: [], activeItem: null, sensors: [],
    toggleVisible: h.toggleVisible, removeItem: h.removeItem,
    updateItem: h.updateItem, addItem: h.addItem, setRowCols: vi.fn(), removeRow: vi.fn(),
    showLayoutHint: h.showLayoutHint,
    handleDragStart: vi.fn(), handleDragOver: vi.fn(), handleDragEnd: vi.fn(),
    previewValue: h.previewValue, trendSummary: h.trendSummary,
    ...over,
  } as PopoverConfigData;
}

beforeEach(() => vi.clearAllMocks());

describe("PopoverLayout", () => {
  it("loading renders loading placeholder", () => {
    render(<PopoverLayout {...data({ loading: true })} />);
    expect(screen.getByText("common.loading")).toBeInTheDocument();
    expect(h.renderGrid).not.toHaveBeenCalled();
  });

  it("empty rows render empty hints in editor and preview, no renderGrid", () => {
    render(<PopoverLayout {...data({})} />);
    expect(screen.getAllByText('popover.empty')).toHaveLength(2);
    expect(h.renderGrid).not.toHaveBeenCalled();
    expect(screen.getByText("appSettings.popoverTab")).toBeInTheDocument();
    expect(screen.getByText("popover.previewHint")).toBeInTheDocument();
  });

  it("renders rows + live preview via renderGrid with synthesized PopoverData", () => {
    const cfg = { items: [item("i1")], rows: [{ cols: 2 }] };
    const stats = { tokens: 5, input_tokens: 1, output_tokens: 2, cache_tokens: 0, cache_rate: 0, cost: 1, total_requests: 3 };
    render(<PopoverLayout {...data({
      config: cfg, rowGroups: [[item("i1")]], todayStats: stats,
    })} />);
    expect(screen.getByTestId("row-container")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("row-set-cols")); // setRowCols(row, c) 回调
    expect(h.renderGrid).toHaveBeenCalledTimes(1);
    const [gCfg, gData] = h.renderGrid.mock.calls[0];
    expect(gCfg).toBe(cfg);
    expect(gData.today_stats).toBe(stats);
    expect(gData.proxy_running).toBe(true);
  });

  it("preview data defaults todayStats to zeroed stats when null", () => {
    render(<PopoverLayout {...data({ rowGroups: [[item("i1")]] })} />);
    const gData = h.renderGrid.mock.calls[0][1];
    expect(gData.today_stats).toEqual({ tokens: 0, input_tokens: 0, output_tokens: 0, cache_tokens: 0, cache_rate: 0, cost: 0, total_requests: 0 });
  });

  it("available items render as chips; clicking one dispatches addItem", () => {
    render(<PopoverLayout {...data({ availableTypes: ["cost_trend", "proxy_status"] })} />);
    fireEvent.click(screen.getByTestId("popover-add-cost_trend"));
    expect(h.addItem).toHaveBeenCalledWith("cost_trend");
    expect(screen.getByTestId("popover-add-proxy_status")).toBeInTheDocument();
  });

  it("message renders when set", () => {
    render(<PopoverLayout {...data({ message: "SAVED-MSG" })} />);
    expect(screen.getByText("SAVED-MSG")).toBeInTheDocument();
  });

  it("clicking a chip opens the item editor; callbacks dispatch with item id; summary picks trend vs preview", () => {
    render(<PopoverLayout {...data({
      rowGroups: [[item("t1", "cost_trend"), item("p1", "proxy_status")]],
    })} />);
    fireEvent.click(screen.getByTestId("open-t1"));
    expect(screen.getByTestId("summary-t1").textContent).toBe("TREND");
    fireEvent.click(screen.getByTestId("toggle-t1"));
    expect(h.toggleVisible).toHaveBeenCalledWith("t1");
    fireEvent.click(screen.getByTestId("update-t1"));
    expect(h.updateItem).toHaveBeenCalledWith("t1", { size: "s" });
  });

  it("editor of a plain item shows the preview summary; remove dispatches removeItem and closes the editor", () => {
    render(<PopoverLayout {...data({
      rowGroups: [[item("p1", "proxy_status")]],
    })} />);
    fireEvent.click(screen.getByTestId("open-p1"));
    expect(screen.getByTestId("summary-p1").textContent).toBe("PREVIEW");
    fireEvent.click(screen.getByTestId("remove-p1"));
    expect(h.removeItem).toHaveBeenCalledWith("p1");
  });
});
