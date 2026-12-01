// Platforms orchestrator 就近测试：state hook + 三区块子组件整包 mock，
// 只验路由（列表 / 编辑表单 / 详情全页）与 cardService 八个回调到 hook handler 的转接。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen } from "../test/render";
import { Platforms } from "./Platforms";

const P = { id: 7, name: "p7", platform_type: "openai", base_url: "u", api_key: "k", extra: "", models: {}, available_models: [], endpoints: [], enabled: true, status: "enabled" } as never;

const st = vi.hoisted(() => ({
  form: { showForm: false, handleEdit: vi.fn(), handleDuplicate: vi.fn(), handleViewLogs: vi.fn(), setTestingPlatform: vi.fn() },
  list: { toggleExpanded: vi.fn(), handleToggle: vi.fn(), handleShare: vi.fn(), handleDelete: vi.fn(), handleQuickTest: vi.fn(), setFaviconFailed: vi.fn() },
  drag: { handlePlatPointerDown: vi.fn(), handlePlatPointerMove: vi.fn(), handlePlatPointerUp: vi.fn() },
  detailPlatform: null as unknown,
  handleDetail: vi.fn(),
  closeDetail: vi.fn(),
  refreshQuota: vi.fn(),
}));

vi.mock("./platforms/usePlatformsState", () => ({
  usePlatformsState: () => ({
    list: st.list,
    drag: st.drag,
    form: st.form,
    quota: { refreshQuota: st.refreshQuota },
    detail: { detailPlatform: st.detailPlatform, handleDetail: st.handleDetail, closeDetail: st.closeDetail },
    platformMembership: new Map(),
  }),
}));

vi.mock("./platforms/PlatformEditForm", () => ({
  PlatformEditForm: () => <div data-testid="stub-edit-form" />,
}));

vi.mock("./platforms/PlatformListView", () => ({
  PlatformListView: ({ cardService }: { cardService: Record<string, (p: never) => void> }) => (
    <div>
      <button data-testid="cs-toggle-enabled" onClick={() => cardService.onToggleEnabled(P)} />
      <button data-testid="cs-edit" onClick={() => cardService.onEdit(P)} />
      <button data-testid="cs-share" onClick={() => cardService.onShare(P)} />
      <button data-testid="cs-duplicate" onClick={() => cardService.onDuplicate(P)} />
      <button data-testid="cs-view-logs" onClick={() => cardService.onViewLogs(P)} />
      <button data-testid="cs-quick-test" onClick={() => cardService.onQuickTest(P)} />
      <button data-testid="cs-custom-test" onClick={() => cardService.onCustomTest(P)} />
      <button data-testid="cs-detail" onClick={() => cardService.onDetail(P)} />
    </div>
  ),
}));

vi.mock("./platforms/PlatformDetail", () => ({
  PlatformDetail: ({ onBack, onRefreshQuota }: { onBack: () => void; onRefreshQuota: (p: never) => void }) => (
    <div>
      <button data-testid="detail-back" onClick={onBack} />
      <button data-testid="detail-refresh" onClick={() => onRefreshQuota(P)} />
    </div>
  ),
}));

describe("Platforms 路由", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    st.form.showForm = false;
    st.detailPlatform = null;
  });

  it("默认渲染列表；cardService 八回调转接到对应 handler", () => {
    render(<Platforms />);
    fireEvent.click(screen.getByTestId("cs-toggle-enabled"));
    expect(st.list.handleToggle).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-edit"));
    expect(st.form.handleEdit).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-share"));
    expect(st.list.handleShare).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-duplicate"));
    expect(st.form.handleDuplicate).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-view-logs"));
    expect(st.form.handleViewLogs).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-quick-test"));
    expect(st.list.handleQuickTest).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-custom-test"));
    expect(st.form.setTestingPlatform).toHaveBeenCalledWith(P);
    fireEvent.click(screen.getByTestId("cs-detail"));
    expect(st.handleDetail).toHaveBeenCalledWith(P);
  });

  it("showForm=true 渲染编辑表单（不渲染列表）", () => {
    st.form.showForm = true;
    render(<Platforms />);
    expect(screen.getByTestId("stub-edit-form")).toBeTruthy();
  });

  it("detailPlatform 存在渲染详情全页；返回与刷新走回调", () => {
    st.detailPlatform = P;
    render(<Platforms />);
    fireEvent.click(screen.getByTestId("detail-back"));
    expect(st.closeDetail).toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("detail-refresh"));
    expect(st.refreshQuota).toHaveBeenCalledWith(P);
  });
});
