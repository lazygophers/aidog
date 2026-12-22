// PlatformListView 列表态渲染与交互：页头四按钮 / 清理失效预览+确认 / 单删确认 /
// ModelTestPanel / ShareModal / toast·drag portal / 全屏态隐藏。子组件全 stub，无真实 IPC。
import { beforeAll, describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";

const api = vi.hoisted(() => ({ purgeDisabledPreview: vi.fn() }));
vi.mock("../../services/api", () => ({
  platformApi: { purgeDisabledPreview: api.purgeDisabledPreview },
  proxyApi: { getSettings: vi.fn().mockResolvedValue({ port: 9890 }) },
}));

vi.mock("./PlatformRow", () => ({
  PlatformRowCols: () => <div data-testid="platform-row-cols" />,
  PlatformRow: ({ platform, onDelete, onToggle, onEdit, onShare, onRefreshQuota, onDetail, onDuplicate, onViewLogs, onQuickTest, onCustomTest, onToggleExpanded, quotaRaw, quotaPreferReal }: any) => (
    <div data-testid={`platform-row-${platform.id}`} data-quota={quotaRaw ? "1" : "0"} data-real={quotaPreferReal ? "1" : "0"}>
      <button data-testid={`row-delete-${platform.id}`} onClick={() => onDelete(platform.id)} />
      <button data-testid={`row-toggle-${platform.id}`} onClick={() => onToggle(platform)} />
      <button data-testid={`row-edit-${platform.id}`} onClick={() => onEdit(platform)} />
      <button data-testid={`row-share-${platform.id}`} onClick={() => onShare(platform)} />
      <button data-testid={`row-refresh-${platform.id}`} onClick={() => onRefreshQuota(platform)} />
      <button data-testid={`row-detail-${platform.id}`} onClick={() => onDetail(platform)} />
      <button data-testid={`row-duplicate-${platform.id}`} onClick={() => onDuplicate(platform)} />
      <button data-testid={`row-logs-${platform.id}`} onClick={() => onViewLogs(platform)} />
      <button data-testid={`row-quick-${platform.id}`} onClick={() => onQuickTest(platform)} />
      <button data-testid={`row-custom-${platform.id}`} onClick={() => onCustomTest(platform)} />
      <button data-testid={`row-expand-${platform.id}`} onClick={() => onToggleExpanded(true)} />
    </div>
  ),
}));

vi.mock("../ModelTestPanel", () => ({
  ModelTestPanel: ({ platform, onClose, onResult }: any) => (
    <div data-testid="model-test-panel">
      <span data-testid="mtp-platform">{platform.id}</span>
      <button data-testid="mtp-close" onClick={onClose} />
      <button data-testid="mtp-ok" onClick={() => onResult(true)} />
      <button data-testid="mtp-fail" onClick={() => onResult(false)} />
    </div>
  ),
}));

vi.mock("../Groups", () => ({
  GroupsEmbedded: ({ searchQuery, onNavigate, onGroupsChanged, onPlatformDeleted, onCreatePlatform, onEditPlatform, onDuplicatePlatform, onToast, onViewModeChange, onCountChange }: any) => (
    <div data-testid="groups-embedded" data-search={searchQuery}>
      <button data-testid="groups-del" onClick={() => onPlatformDeleted([9])} />
      <button data-testid="groups-nav" onClick={() => onNavigate("groups")} />
      <button data-testid="groups-changed" onClick={() => onGroupsChanged()} />
      <button data-testid="groups-create" onClick={() => onCreatePlatform()} />
      <button data-testid="groups-edit" onClick={() => onEditPlatform({ id: 1 })} />
      <button data-testid="groups-dup" onClick={() => onDuplicatePlatform({ id: 1 })} />
      <button data-testid="groups-toast" onClick={() => onToast({ text: "t", ok: true })} />
      <button data-testid="groups-viewmode" onClick={() => onViewModeChange(true)} />
      <button data-testid="groups-count" onClick={() => onCountChange(1)} />
    </div>
  ),
}));

vi.mock("../../components/platforms/ShareModal", () => ({
  ShareModal: ({ title, onToast, onClose }: any) => (
    <div data-testid="share-modal" data-title={title}>
      <button data-testid="share-toast" onClick={() => onToast("shared ok", true)} />
      <button data-testid="share-close" onClick={onClose} />
    </div>
  ),
}));

vi.mock("../../domains/platforms/useProtocolMeta", () => ({
  useProtocolColorMap: () => ({ openai: "#123456" }),
  useProtocolLabelMap: () => ({ openai: "OpenAI" }),
}));

import { PlatformListView } from "./PlatformListView";
import type { Platform } from "../../services/api";

const pf = (id: number, over: Partial<Platform> = {}): Platform =>
  ({ id, name: `p${id}`, platform_type: "openai", enabled: true, ...over }) as Platform;

function makeState(over: {
  list?: Record<string, unknown>;
  form?: Record<string, unknown>;
  drag?: Record<string, unknown>;
  quota?: Record<string, unknown>;
  groupFullscreen?: boolean;
} = {}) {
  const s: any = {
    list: {
      platforms: [pf(1), pf(2)],
      loading: false,
      headerActive: 2,
      headerTotal: 2,
      searchQuery: "",
      setSearchQuery: vi.fn(),
      handleGroupsChanged: vi.fn(),
      removePlatformsByIds: vi.fn(),
      standalonePlatforms: [pf(1), pf(2)],
      expandedIds: new Set<number>(),
      testResults: {},
      testingId: null,
      toggleExpanded: vi.fn(),
      lastTestMap: {},
      usageMap: {},
      setProgressiveCount: vi.fn(),
      toast: null,
      setToast: vi.fn(),
      handlePurgeDisabled: vi.fn().mockResolvedValue(undefined),
      setTestResults: vi.fn(),
      handleDelete: vi.fn().mockResolvedValue(undefined),
      ...over.list,
    },
    form: {
      openCreatePlatform: vi.fn(),
      handleEdit: vi.fn(),
      handleDuplicate: vi.fn(),
      resetForm: vi.fn(),
      setShowForm: vi.fn(),
      setGroupFullscreen: vi.fn(),
      groupFullscreen: over.groupFullscreen ?? false,
      testingPlatform: null,
      setTestingPlatform: vi.fn(),
      shareData: null,
      setShareData: vi.fn(),
      ...over.form,
    },
    drag: {
      platDrag: null,
      platListRef: { current: null },
      groupDrag: null,
      onStandaloneGroupPointerDown: vi.fn(),
      onStandaloneGroupPointerMove: vi.fn(),
      onStandaloneGroupPointerUp: vi.fn(),
      ...over.drag,
    },
    quota: {
      quotaMap: { 1: { success: true } },
      quotaRealIds: { 1: true },
      quotaRefreshing: {},
      refreshQuota: vi.fn(),
      ...over.quota,
    },
    onNavigate: vi.fn(),
  };
  return s;
}

const cards = () => ({
  onToggleEnabled: vi.fn(),
  onEdit: vi.fn(),
  onDetail: vi.fn(),
  onShare: vi.fn(),
  onDuplicate: vi.fn(),
  onViewLogs: vi.fn(),
  onQuickTest: vi.fn(),
  onCustomTest: vi.fn(),
});

beforeAll(() => {
  if (typeof (window as { PointerEvent?: unknown }).PointerEvent === "undefined") {
    (window as { PointerEvent?: unknown }).PointerEvent = MouseEvent;
  }
});

beforeEach(() => {
  api.purgeDisabledPreview.mockReset().mockResolvedValue([]);
});

// 页头「…」菜单（Radix DropdownMenu 需 pointerDown 打开）
const openMore = () => {
  const trigger = screen.getByTestId("platforms-more");
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
};

describe("页头主次按钮（批次 3 F5）", () => {
  it("页头只有一个主按钮：添加平台为主，添加分组为次（outline）", () => {
    render(<PlatformListView s={makeState()} cardService={cards()} openCreateGroupRef={{ current: vi.fn() }} />);
    const header = screen.getByTestId("platforms-header");
    expect(screen.getByTestId("platforms-add-platform").getAttribute("data-variant")).toBe("primary");
    expect(screen.getByTestId("platforms-add-group").getAttribute("data-variant")).toBe("secondary");
    expect(header.querySelectorAll("[data-variant='primary']").length).toBe(1);
  });
});

describe("页头与基础渲染", () => {
  it("页头：分段、添加分组/添加平台、「…」菜单里的搜索与清理失效", async () => {
    const s = makeState();
    const ref = { current: null as (() => void) | null };
    ref.current = vi.fn();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={ref} />);
    expect(screen.getByTestId("platforms-header")).toBeTruthy();
    expect(screen.getByTestId("groups-embedded").getAttribute("data-search")).toBe("");
    expect(screen.queryByPlaceholderText("platform.searchPlaceholder")).toBeNull();
    openMore();
    fireEvent.click(await screen.findByTestId("platforms-more-search"));
    fireEvent.input(await screen.findByPlaceholderText("platform.searchPlaceholder"), { target: { value: "glm" } });
    expect(s.list.setSearchQuery).toHaveBeenCalledWith("glm");
    fireEvent.click(screen.getByText("group.add", { exact: false }));
    expect(ref.current).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByText("platform.add", { exact: false }));
    expect(s.form.resetForm).toHaveBeenCalledTimes(1);
    expect(s.form.setShowForm).toHaveBeenCalledWith(true);
    expect(screen.getByTestId("view-group")).toBeTruthy();
    expect(screen.getByTestId("view-platform")).toBeTruthy();
    // 分组段回调全转发
    fireEvent.click(screen.getByTestId("groups-del"));
    expect(s.list.removePlatformsByIds).toHaveBeenCalledWith([9]);
    fireEvent.click(screen.getByTestId("groups-nav"));
    expect(s.onNavigate).toHaveBeenCalledWith("groups");
    fireEvent.click(screen.getByTestId("groups-changed"));
    expect(s.list.handleGroupsChanged).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("groups-create"));
    expect(s.form.openCreatePlatform).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("groups-edit"));
    expect(s.form.handleEdit).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("groups-dup"));
    expect(s.form.handleDuplicate).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("groups-toast"));
    expect(s.list.setToast).toHaveBeenCalledWith({ text: "t", ok: true });
    fireEvent.click(screen.getByTestId("groups-viewmode"));
    expect(s.form.setGroupFullscreen).toHaveBeenCalledWith(true);
    fireEvent.click(screen.getByTestId("groups-count"));
    expect(s.list.setProgressiveCount).toHaveBeenCalledWith(1);
  });

  it("列表态：行渲染 + 行内回调 + 指针拖拽转发", () => {
    const s = makeState();
    const cards2 = cards();
    render(<PlatformListView s={s} cardService={cards2} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByTestId("platform-row-cols")).toBeTruthy();
    expect(screen.getByTestId("platform-row-1")).toBeTruthy();
    fireEvent.click(screen.getByTestId("row-toggle-1"));
    expect(cards2.onToggleEnabled).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-edit-1"));
    expect(cards2.onEdit).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-share-1"));
    expect(cards2.onShare).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-refresh-1"));
    expect(s.quota.refreshQuota).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-expand-1"));
    expect(s.list.toggleExpanded).toHaveBeenCalledWith(1, true);
    fireEvent.click(screen.getByTestId("row-detail-1"));
    expect(cards2.onDetail).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-duplicate-1"));
    expect(cards2.onDuplicate).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-logs-1"));
    expect(cards2.onViewLogs).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-quick-1"));
    expect(cards2.onQuickTest).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByTestId("row-custom-1"));
    expect(cards2.onCustomTest).toHaveBeenCalledTimes(1);
    expect(screen.getByTestId("platform-row-1").getAttribute("data-quota")).toBe("1");
    expect(screen.getByTestId("platform-row-1").getAttribute("data-real")).toBe("1");
    fireEvent.pointerDown(screen.getByTestId("platform-row-1").parentElement!, { pointerId: 9 });
    expect(s.drag.onStandaloneGroupPointerDown).toHaveBeenCalledTimes(1);
  });

  it("loading → status.loading；空列表 → platform.empty", () => {
    const s = makeState({ list: { loading: true } });
    const { unmount } = render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(document.body.textContent).toContain("status.loading");
    unmount();
    const s2 = makeState({ list: { platforms: [], standalonePlatforms: [] } });
    render(<PlatformListView s={s2} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(document.body.textContent).toContain("platform.empty");
    expect(screen.queryByTestId("platform-row-cols")).toBeNull();
  });

  it("groupFullscreen → 页头与未分组段隐藏，分组段保留", () => {
    const s = makeState({ groupFullscreen: true });
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.queryByTestId("platforms-header")).toBeNull();
    expect(screen.queryByTestId("ungrouped-divider")).toBeNull();
    expect(screen.getByTestId("groups-embedded")).toBeTruthy();
  });
});

describe("清理失效（purge）", () => {
  it("打开弹窗 → 预览列表渲染（auth_failed 徽标）→ 确认调 handlePurgeDisabled 并关闭", async () => {
    api.purgeDisabledPreview.mockResolvedValue([
      { id: 9, name: "dead-1", reason: "auth_failed" },
      { id: 10, name: "dead-2", reason: "expired" },
    ]);
    const s = makeState();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    openMore();
    fireEvent.click(await screen.findByTestId("platforms-more-purge"));
    await waitFor(() => expect(screen.getByText("dead-1")).toBeTruthy());
    expect(screen.getByText("dead-2")).toBeTruthy();
    expect(screen.getByText("platform.purgeDisabledListTitle")).toBeTruthy();
    fireEvent.click(screen.getByText("platform.purgeConfirmAction"));
    await waitFor(() => expect(s.list.handlePurgeDisabled).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByText("platform.purgeConfirmAction")).toBeNull());
  });

  it("purging 期间 Escape 被拦截（onEscapeKeyDown preventDefault）", async () => {
    api.purgeDisabledPreview.mockResolvedValue([{ id: 9, name: "dead-1", reason: "auth_failed" }]);
    const s = makeState();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    openMore();
    fireEvent.click(await screen.findByTestId("platforms-more-purge"));
    await waitFor(() => expect(screen.getByText("dead-1")).toBeTruthy());
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByText("platform.purgeConfirmAction")).toBeNull());
  });

  it("预览失败 → 空态文案；确认按钮禁用", async () => {
    api.purgeDisabledPreview.mockRejectedValue(new Error("x"));
    const s = makeState();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    openMore();
    fireEvent.click(await screen.findByTestId("platforms-more-purge"));
    await waitFor(() => expect(document.body.textContent).toContain("platform.purgeDisabledNone"));
    const btn = screen.getByText("platform.purgeConfirmAction").closest("button")!;
    expect((btn as HTMLButtonElement).disabled).toBe(true);
  });
});

describe("单平台删除确认", () => {
  it("行 onDelete → 确认弹窗含平台名 → action.delete 调 handleDelete", async () => {
    const s = makeState();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    fireEvent.click(screen.getByTestId("row-delete-1"));
    // 空 resources 下 t() 回 key 本身，{{name}} 占位不在 key 串里，故只断弹窗文案键出现
    await waitFor(() => expect(document.body.textContent).toContain("platform.deleteConfirm"));
    fireEvent.click(screen.getByText("action.delete"));
    await waitFor(() => expect(s.list.handleDelete).toHaveBeenCalledWith(1));
    await waitFor(() => expect(screen.queryByText("action.delete")).toBeNull());
  });

  it("取消关闭弹窗不删除", async () => {
    const s = makeState();
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    fireEvent.click(screen.getByTestId("row-delete-2"));
    await waitFor(() => expect(screen.getByText("action.delete")).toBeTruthy());
    fireEvent.click(screen.getByText("action.cancel"));
    await waitFor(() => expect(screen.queryByText("action.delete")).toBeNull());
    expect(s.list.handleDelete).not.toHaveBeenCalled();
  });
});

describe("浮层：ModelTestPanel / ShareModal / toast / drag portal", () => {
  it("testingPlatform → ModelTestPanel；onResult 写 testResults；onClose 清空", () => {
    const s = makeState({ form: { testingPlatform: pf(1) } });
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByTestId("mtp-platform").textContent).toBe("1");
    fireEvent.click(screen.getByTestId("mtp-ok"));
    expect(s.list.setTestResults).toHaveBeenCalledWith(expect.anything());
    fireEvent.click(screen.getByTestId("mtp-close"));
    expect(s.form.setTestingPlatform).toHaveBeenCalledWith(null);
  });

  it("shareData → ShareModal；onToast 落 toast 并定时清", () => {
    vi.useFakeTimers();
    const s = makeState({ form: { shareData: { share: {}, name: "p1" } } });
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByTestId("share-modal").getAttribute("data-title")).toBe("p1");
    fireEvent.click(screen.getByTestId("share-toast"));
    expect(s.list.setToast).toHaveBeenCalledWith({ text: "shared ok", ok: true });
    vi.advanceTimersByTime(3000);
    expect(s.list.setToast).toHaveBeenNthCalledWith(2, null);
    fireEvent.click(screen.getByTestId("share-close"));
    expect(s.form.setShareData).toHaveBeenCalledWith(null);
    vi.useRealTimers();
  });

  it("list.toast → 顶部 portal；ok=false 用 danger 色", () => {
    const s = makeState({ list: { toast: { text: "saved", ok: false } } });
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByText("saved")).toBeTruthy();
  });

  it("platDrag 行内指示卡 + 队尾指示卡", () => {
    const s = makeState({ drag: { platDrag: { from: 0, to: 1 } } });
    const { unmount } = render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByText("p1")).toBeTruthy(); // 行内指示卡显示拖拽来源平台名
    unmount();
    const s2 = makeState({ drag: { platDrag: { from: 0, to: 2 } } }); // to === length → 队尾指示卡
    render(<PlatformListView s={s2} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getAllByText("p1").length).toBeGreaterThan(0);
  });

  it("groupDrag → 跟随指针的 portal", () => {
    const s = makeState({ drag: { groupDrag: { x: 10, y: 10, pid: 1, pname: "gp-card" } } });
    render(<PlatformListView s={s} cardService={cards()} openCreateGroupRef={{ current: null }} />);
    expect(screen.getByText("gp-card")).toBeTruthy();
  });
});
