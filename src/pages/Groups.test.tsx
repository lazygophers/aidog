// Groups.test.tsx — GroupsEmbedded 列表→详情全链（复现 2026-10-27 用户报「点第 N 组详情，展示的是第一组」）。
// 选择器锚稳定 testid；组名断言用 fixture 字面值（组名非 i18n 文案）。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor, testI18n } from "../test/render";

const plat = { id: 11, name: "P11", platform_type: "openai", base_url: "https://example.test", status: "enabled", enabled: true, models: {}, available_models: ["m1"], extra: "{}" };
// 批量操作四流程（票 08）+ 平台列表刷新计数的可控 mock。
// platList 可变：批次 5 的新用例在自身内追加带 api_key 平台（跑完恢复），不影响既有用例。
const platList: Record<string, unknown>[] = [];
const listMock = vi.hoisted(() => vi.fn(async () => platList));
const batchMocks = vi.hoisted(() => ({
  batchDelete: vi.fn(),
  batchOverrideModels: vi.fn(),
  batchSetStatus: vi.fn(),
  batchMoveGroup: vi.fn(),
}));
// 批次 5：写操作 / 单组刷新 / 优先级 / 一键测试 / quota 的可控 mock（impl 需 fixture 的在 beforeEach 补）。
const apiMocks = vi.hoisted(() => ({
  usageStats: vi.fn(async () => ({ total_requests: 3, today_requests: 1, today_cost: 0.1, success_count: 2, total_tokens: 100, today_tokens: 10, today_success: 1 })),
  update: vi.fn(async () => null),
  del: vi.fn(async () => {}),
  purgeDisabled: vi.fn(async () => ({ deletedIds: [] as number[], unassignedIds: [] as number[] })),
  purgeDisabledPreview: vi.fn(async () => [{ id: 12, name: "P12", action: "unassign" as const, reason: "expired" as const }]),
  errorStatus: vi.fn(async () => []),
  setPlatforms: vi.fn(async () => {}),
  groupUpdate: vi.fn(async () => {}),
  createGroup: vi.fn(async () => ({ id: 99, name: "New", group_key: "nk", routing_mode: "failover", is_default: false })),
  deleteGroup: vi.fn(async () => {}),
  setDefault: vi.fn(async () => {}),
  groupGet: vi.fn(),
  setLevelPriority: vi.fn(async () => {}),
  setPurpose: vi.fn(async () => {}),
}));
const modelTestMock = vi.hoisted(() => ({ test: vi.fn(async () => ({ success: true, duration_ms: 5 })) }));
const quotaMock = vi.hoisted(() => ({ query: vi.fn(async () => ({ success: true })) }));
const setUiExtraMock = vi.hoisted(() => vi.fn(async () => {}));
const plat2 = { ...plat, id: 12, name: "P12" };
// 带 api_key 的平台（quota 自动初拉 + 行展开持久化回灌）。
const platcc = { ...plat, id: 13, name: "PCC", api_key: "sk-test", extra: '{"_ui_expand_grp":true}' };
const g1 = {
  group: { id: 1, name: "First", group_key: "k1", routing_mode: "failover", is_default: false },
  platforms: [plat, plat2].map((platform, i) => ({ platform, priority: i + 1, weight: 1, level_priority: 5 })),
  model_mappings: [{ source_model: "src-model", target_platform_id: 11, target_model: "tgt-model" }],
};
const g2 = {
  group: { id: 2, name: "Work", group_key: "k2", routing_mode: "failover", is_default: false },
  platforms: [], model_mappings: [],
};
const g3 = {
  group: { id: 3, name: "Work Two", group_key: "k3", routing_mode: "failover", is_default: false, extra: '{"_ui_collapsed":true}' },
  platforms: [], model_mappings: [],
};
const allGroups = [g1, g2, g3, ...Array.from({ length: 10 }, (_, i) => ({
  group: { id: i + 4, name: `Group ${i + 4}`, group_key: `k${i + 4}`, routing_mode: "failover", is_default: false, ...(i === 0 ? { extra: "not-json" } : {}) },
  platforms: [], model_mappings: [],
}))];
platList.push(plat, plat2);

vi.mock("../services/api", async () => {
  const actual = await vi.importActual<typeof import("../services/api")>("../services/api");
  return {
    ...actual,
    groupDetailApi: {
      ...actual.groupDetailApi,
      listPaged: vi.fn(async (offset: number, limit: number) => allGroups.slice(offset, offset + limit)),
      list: vi.fn(async () => allGroups),
      reorderPlatforms: vi.fn(async () => {}),
      get: apiMocks.groupGet,
      setPlatformLevelPriority: apiMocks.setLevelPriority,
    },
    groupApi: {
      ...actual.groupApi,
      reorder: vi.fn(async () => {}),
      update: apiMocks.groupUpdate,
      setPlatforms: apiMocks.setPlatforms,
      create: apiMocks.createGroup,
      delete: apiMocks.deleteGroup,
      setDefault: apiMocks.setDefault,
      setPurpose: apiMocks.setPurpose,
    },
    platformApi: {
      ...actual.platformApi,
      list: listMock,
      ...batchMocks,
      usageStats: apiMocks.usageStats,
      update: apiMocks.update,
      delete: apiMocks.del,
      purgeDisabled: apiMocks.purgeDisabled,
      purgeDisabledPreview: apiMocks.purgeDisabledPreview,
      errorStatus: apiMocks.errorStatus,
    },
    modelTestApi: { ...actual.modelTestApi, test: modelTestMock.test },
    quotaApi: { ...actual.quotaApi, query: quotaMock.query },
    groupUsageApi: { ...actual.groupUsageApi, statsAll: vi.fn(async () => ({})) },
    proxyApi: { ...actual.proxyApi, getSettings: vi.fn(async () => ({ port: 9890 })) },
    groupFlowApi: { ...actual.groupFlowApi, daily: vi.fn(async () => []), flow: vi.fn(async () => []), latestRouting: vi.fn(async () => null) },
    onProxyLogUpdated: vi.fn(() => () => {}),
  };
});
vi.mock("../services/api/ui_extra", () => ({ setUiExtra: setUiExtraMock }));
// Radix Select 在 jsdom 无法开面板：换原生 select 壳（LogSettingsSection.test 同款）。
// 供「批量移组」目标组下拉用；不触碰本文件其它非 Select 交互。
vi.mock("@/components/ui/select", () => ({
  Select: ({ value, onValueChange, children }: { value: string; onValueChange: (v: string) => void; children: unknown }) => (
    <select data-testid="native-select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectValue: () => null,
  SelectContent: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children?: React.ReactNode }) => <option value={value}>{children}</option>,
}));

// 协议搜索词挂载拉取走 defaults docPromise（tauri IPC，jsdom 不可用）→ 空表 mock。
vi.mock("../domains/platforms/defaults", async () => {
  const actual = await vi.importActual<typeof import("../domains/platforms/defaults")>("../domains/platforms/defaults");
  return { ...actual, getProtocolSearchTermsMap: vi.fn(async () => ({})) };
});
vi.mock("../components/SortableList", () => ({
  SortableList: ({ items, onReorder, renderItem }: {
    items: { id: string }[];
    onReorder: (items: { id: string }[]) => void;
    renderItem: (item: { id: string }, handle: { ref: () => void; attributes: {}; listeners: { onPointerDown: (e: React.PointerEvent) => void }; isDragging: false }) => React.ReactNode;
  }) => <>
    {items.map(item => <div key={item.id}>{renderItem(item, {
      ref: () => {}, attributes: {}, isDragging: false,
      listeners: { onPointerDown: (e: React.PointerEvent) => { (e.currentTarget as HTMLElement).setAttribute("data-drag-activator", "true"); } },
    })}</div>)}
    <button data-testid="sortable-reorder" onClick={() => onReorder([...items].reverse())}>reorder</button>
  </>,
}));

import { GroupsEmbedded } from "./Groups";
import { groupApi, groupDetailApi } from "../services/api";

/** 分组头「…」菜单里点某项（Radix 菜单需 pointerDown 打开；详情 / 设置在菜单关闭后的宏任务里执行）。 */
async function clickGroupMenuItem(testId: string, index = 0) {
  const trigger = screen.getAllByTestId("group-section-menu")[index];
  fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
  fireEvent.click(trigger);
  // 详情 / 设置按钮已常显在分组头（不再收在 ⋯ 菜单里）；其余菜单项仍在菜单内
  fireEvent.click(screen.getAllByTestId(testId)[index]);
}

describe("GroupsEmbedded — 列表→详情全链", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
  });

  it("点第二组「详情」→ 详情页展示第二组（data-group-id=2 + pgtop 组名）", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-section-detail", 1);
    await waitFor(() => expect(document.querySelector('[data-testid="detail-members"]')).toBeTruthy());
    expect(document.querySelector('[data-testid="detail-members"]')!.getAttribute("data-group-id")).toBe("2");
    expect(screen.getByText("Work")).toBeTruthy();
  });

  it("J2c：列表芯片只有 L 步进器 → setPlatformLevelPriority；无 P 步进器", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    const section = await waitFor(() => {
      const found = document.querySelector<HTMLElement>("[data-group-id='1']");
      expect(found).not.toBeNull();
      return found!;
    });
    if (section.getAttribute("data-expanded") !== "true") fireEvent.click(section.querySelector("[data-testid='group-section-chev']")!);
    const row = section.querySelector<HTMLElement>("[data-platform-id='11']")!;
    fireEvent.click(row.querySelector("[data-testid='row-lp-chip']")!);
    expect(screen.queryByTestId("row-priority-inc")).toBeNull();
    fireEvent.click(screen.getByTestId("row-level-inc"));
    await waitFor(() => expect(apiMocks.setLevelPriority).toHaveBeenCalledWith(1, 11, expect.any(Number)));
  });

  it("J2c：按平台看切换后渲染平台列表（行首为所属分组芯片）", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    await waitFor(() => expect(document.querySelector("[data-group-id='1']")).not.toBeNull());
    fireEvent.click(screen.getByTestId("view-platform"));
    await waitFor(() => expect(screen.getByTestId("by-platform-list")).toBeTruthy());
    expect(screen.getAllByTestId("row-group-lp").length).toBeGreaterThan(0);
    expect(screen.queryAllByTestId("group-section").length).toBe(0);
    fireEvent.click(screen.getByTestId("view-group"));
    await waitFor(() => expect(screen.getAllByTestId("group-section").length).toBeGreaterThan(0));
  });

  it("组内平台首项拖到末尾时保存新顺序", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    const section = await waitFor(() => {
      const found = document.querySelector<HTMLElement>("[data-group-id='1']");
      expect(found).not.toBeNull();
      return found!;
    });
    if (section.getAttribute("data-expanded") !== "true") fireEvent.click(section.querySelector("[data-testid='group-section-chev']")!);
    const rows = [...section.querySelectorAll<HTMLElement>("[data-testid='platform-row']")];
    expect(rows.map(row => row.dataset.platformId)).toEqual(["11", "12"]);
    rows.forEach((row, i) => {
      row.getBoundingClientRect = () => ({ x: 0, y: i * 40, top: i * 40, bottom: (i + 1) * 40, left: 0, right: 200, width: 200, height: 40, toJSON: () => ({}) });
    });
    const originalElementFromPoint = document.elementFromPoint;
    Object.defineProperty(document, "elementFromPoint", { configurable: true, value: () => rows[1] });
    try {
      fireEvent.pointerDown(section.querySelector(".drag-handle-inline")!, { clientX: 1, clientY: 1 });
      fireEvent.pointerMove(document, { clientX: 20, clientY: 100 });
      fireEvent.pointerUp(document, { clientX: 20, clientY: 100 });
      await waitFor(() => expect(groupDetailApi.reorderPlatforms).toHaveBeenCalledWith(1, [12, 11]));
    } finally {
      if (originalElementFromPoint) Object.defineProperty(document, "elementFromPoint", { configurable: true, value: originalElementFromPoint });
      else Reflect.deleteProperty(document, "elementFromPoint");
    }
  });

  it("搜索命中的分组可排序，保存时保留完整 ID 顺序", async () => {
    render(<GroupsEmbedded onToast={() => {}} searchQuery="Work" />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(2));
    fireEvent.click(screen.getByTestId("sortable-reorder"));
    await waitFor(() => expect(groupApi.reorder).toHaveBeenCalledWith([1, 3, 2, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13]));
  });

  it("排序保存失败时显示错误", async () => {
    // 测试用 i18n 没有译文表：补带 {{err}} 插值的一条，才能断言原因被带出来。
    testI18n.addResourceBundle("zh-Hans", "translation", { group: { saveFailed: "SAVE {{err}}" } }, true, true);
    const onToast = vi.fn();
    vi.mocked(groupApi.reorder).mockRejectedValueOnce(new Error("isolated failure"));
    render(<GroupsEmbedded onToast={onToast} searchQuery="Work" />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(2));
    fireEvent.click(screen.getByTestId("sortable-reorder"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("isolated failure") })));
  });

  // 分组拖拽只由标题区的可见手柄启动，平台行继续使用自己的拖拽把手。
  it("标题区可见手柄启动分组排序，平台拖拽把手不触发分组排序", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    const head = await screen.findAllByTestId("group-section-head");
    const name = await screen.findAllByTestId("group-section-name");
    const groupHandle = await screen.findAllByTestId("group-drag-handle");
    const section = head[0].closest<HTMLElement>("[data-group-id]")!;
    if (section.getAttribute("data-expanded") !== "true") fireEvent.click(head[0]);
    const platformHandle = section.querySelector(".drag-handle-inline");

    fireEvent.pointerDown(head[0]);
    expect(head[0].getAttribute("data-drag-activator")).toBeNull();
    fireEvent.pointerDown(name[0]);
    expect(groupHandle[0].getAttribute("data-drag-activator")).toBe("true");
    fireEvent.pointerDown(platformHandle!);
    expect(groupHandle[0].getAttribute("data-drag-activator")).toBe("true");
  });

  // 回归：列表分支漏渲染 sharedModals（fa236ce94），多选工具栏「改状态」点了无弹窗。
  it("列表视图：多选 → 全选 → 改状态 弹出批量改状态 modal", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-batch-start");
    fireEvent.click(await screen.findByText(/selectAll|全选|Select all/i));
    fireEvent.click(await screen.findByText(/batchSetStatus$|改状态|Set status/i));
    expect(await screen.findByText(/batchSetStatusTitle|批量改状态|Batch set status/i)).toBeTruthy();
  });
});

// ── 批量操作四流程行为锁定（票 08）：成功 → target 清 / 刷新 / 成功 toast；失败 → target 清 / 失败 toast / 不刷新。
describe("批量操作四流程行为锁定（票 08）", () => {
  beforeAll(() => {
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });

  async function openBatchBar() {
    const onToast = vi.fn();
    render(<GroupsEmbedded onToast={onToast} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-batch-start");
    fireEvent.click(await screen.findByText(/selectAll|全选|Select all/i));
    return onToast;
  }

  it.each([
    ["删除", "group.batchDelete", "group.batchDeleteTitle"],
    ["覆盖模型", "group.batchOverrideModels", "group.batchOverrideModelsTitle"],
    ["改状态", "group.batchSetStatus", "group.batchSetStatusTitle"],
  ] as [string, string, string][])("%s：成功 → toast ok / modal 关 / 触发刷新", async (_name, toolText, titleKey) => {
    const onToast = await openBatchBar();
    fireEvent.click(await screen.findByText(toolText));
    expect(await screen.findByText(titleKey)).toBeTruthy();
    if (toolText === "group.batchOverrideModels") {
      fireEvent.change(await screen.findByTestId("batch-slot-default"), { target: { value: "m1" } });
    }
    const reloads = listMock.mock.calls.length;
    if (toolText === "group.batchDelete") batchMocks.batchDelete.mockResolvedValueOnce({ applied: 2 });
    if (toolText === "group.batchOverrideModels") batchMocks.batchOverrideModels.mockResolvedValueOnce({ applied: 2 });
    if (toolText === "group.batchSetStatus") batchMocks.batchSetStatus.mockResolvedValueOnce({ applied: 2 });
    fireEvent.click(await screen.findByText(/Confirm|确定/));
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith(expect.objectContaining({ ok: true })));
    expect(screen.queryByText(titleKey)).toBeNull();
    expect(listMock.mock.calls.length).toBeGreaterThan(reloads);
  });

  it.each([
    ["删除", "group.batchDelete", "group.batchDeleteTitle", "group.batchDeleteFailed", batchMocks.batchDelete],
    ["覆盖模型", "group.batchOverrideModels", "group.batchOverrideModelsTitle", "group.batchOverrideModelsFailed", batchMocks.batchOverrideModels],
    ["改状态", "group.batchSetStatus", "group.batchSetStatusTitle", "group.batchSetStatusFailed", batchMocks.batchSetStatus],
  ] as [string, string, string, string, ReturnType<typeof vi.fn>][])("%s：失败 → toast fail / modal 关 / 不刷新", async (_name, toolText, titleKey, failKey, mockFn) => {
    const onToast = await openBatchBar();
    fireEvent.click(await screen.findByText(toolText));
    expect(await screen.findByText(titleKey)).toBeTruthy();
    if (toolText === "group.batchOverrideModels") {
      fireEvent.change(await screen.findByTestId("batch-slot-default"), { target: { value: "m1" } });
    }
    const reloads = listMock.mock.calls.length;
    mockFn.mockRejectedValueOnce(new Error("boom"));
    fireEvent.click(await screen.findByText(/Confirm|确定/));
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith(expect.objectContaining({ ok: false })));
    expect(onToast.mock.lastCall![0].text).toContain(failKey);
    expect(screen.queryByText(titleKey)).toBeNull();
    expect(listMock.mock.calls.length).toBe(reloads);
  });

  /** 移组弹窗的目标组下拉：页面有多个原生 select 壳，按 option 值域（组 id）定位。 */
  const moveGroupSelect = () =>
    screen.getAllByTestId("native-select").find(s => Array.from((s as HTMLSelectElement).options).some(o => o.value === "2"))!;

  it("移组：选目标组 → 成功 → toast ok / modal 关 / 触发刷新", async () => {
    const onToast = await openBatchBar();
    fireEvent.click(await screen.findByText("group.batchMoveGroup"));
    expect(await screen.findByText("group.batchMoveGroupTitle")).toBeTruthy();
    fireEvent.change(moveGroupSelect(), { target: { value: "2" } });
    const reloads = listMock.mock.calls.length;
    batchMocks.batchMoveGroup.mockResolvedValueOnce({ applied: 2 });
    fireEvent.click(await screen.findByText(/batchMoveGroupConfirm/));
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith(expect.objectContaining({ ok: true })));
    expect(screen.queryByText("group.batchMoveGroupTitle")).toBeNull();
    expect(listMock.mock.calls.length).toBeGreaterThan(reloads);
  });

  it("移组：失败 → toast fail / modal 关 / 不刷新", async () => {
    const onToast = await openBatchBar();
    fireEvent.click(await screen.findByText("group.batchMoveGroup"));
    expect(await screen.findByText("group.batchMoveGroupTitle")).toBeTruthy();
    fireEvent.change(moveGroupSelect(), { target: { value: "2" } });
    const reloads = listMock.mock.calls.length;
    batchMocks.batchMoveGroup.mockRejectedValueOnce(new Error("boom"));
    fireEvent.click(await screen.findByText(/batchMoveGroupConfirm/));
    await waitFor(() => expect(onToast).toHaveBeenLastCalledWith(expect.objectContaining({ ok: false })));
    expect(onToast.mock.lastCall![0].text).toContain("group.batchMoveGroupFailed");
    expect(screen.queryByText("group.batchMoveGroupTitle")).toBeNull();
    expect(listMock.mock.calls.length).toBe(reloads);
  });
});

// ── 分组页刷新去重（票 09）：写路径广播恰好一次行重载 + 一次 groupDetails 刷新；拖入特例不重载行。
describe("分组页刷新去重（票 09）", () => {
  it("写路径广播：分组页恰好一次刷新", async () => {
    const onGroupsChanged = vi.fn();
    const ref: { current: (() => void) | null } = { current: null };
    render(<GroupsEmbedded onToast={() => {}} onGroupsChanged={onGroupsChanged} reloadRef={ref} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    const before = listMock.mock.calls.length;
    // 现行写路径（save/delete/purge/批量创建）原样广播：reloadRef + 无 detail 事件。
    ref.current?.();
    window.dispatchEvent(new Event("aidog-groups-changed"));
    await waitFor(() => expect(listMock.mock.calls.length).toBeGreaterThan(before));
    expect(listMock.mock.calls.length - before).toBe(1);
    expect(onGroupsChanged).toHaveBeenCalledTimes(1);
  });

  it("拖入特例（rowsChanged:false）：不触发整页行重载", async () => {
    const onGroupsChanged = vi.fn();
    render(<GroupsEmbedded onToast={() => {}} onGroupsChanged={onGroupsChanged} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    const before = listMock.mock.calls.length;
    window.dispatchEvent(new CustomEvent("aidog-groups-changed", { detail: { rowsChanged: false } }));
    await new Promise(r => setTimeout(r, 50));
    expect(listMock.mock.calls.length).toBe(before);
    expect(onGroupsChanged).toHaveBeenCalledTimes(1);
  });
});

// ══ 批次 5：视图态与写操作全链 ══
// 折叠持久化回灌（extra._ui_collapsed / 非法 JSON catch）在列表测试里顺带断言。

describe("批次 5 — 折叠持久化与列表基础", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  it("extra._ui_collapsed 回灌折叠态；非法 JSON extra 视作未折叠", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    expect(document.querySelector("[data-group-id='3']")!.getAttribute("data-expanded")).toBe("false");
    expect(document.querySelector("[data-group-id='4']")!.getAttribute("data-expanded")).toBe("true");
  });

  it("E1：分组视图内的平台行显示 usageStats 的延迟 p50（latency_p50_ms）", async () => {
    apiMocks.usageStats.mockResolvedValueOnce({ total_requests: 3, today_requests: 10, today_cost: 0.1, success_count: 2, total_tokens: 100, today_tokens: 10, today_success: 9, latency_p50_ms: 820, today_fail_rate: 10 } as never);
    render(<GroupsEmbedded onToast={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await waitFor(() => expect(document.querySelector("[data-group-id='1'] [data-testid='row-latency']")?.getAttribute("data-ms")).toBe("820"));
  });

  it("usageStats 命中 → 写 usageMap（行 usage 展示数据源）", async () => {
    render(<GroupsEmbedded onToast={() => {}} />);
    await waitFor(() => expect(apiMocks.usageStats).toHaveBeenCalled());
    await waitFor(() => expect(apiMocks.usageStats.mock.calls.some(c => c[0] === 11)).toBe(true));
  });
});

describe("批次 5 — 创建分组视图（openCreateGroupRef）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
  });

  async function openCreate(ref: { current: (() => void) | null }, onToast = vi.fn(), onGroupsChanged?: vi.Mock) {
    render(<GroupsEmbedded onToast={onToast} onGroupsChanged={onGroupsChanged} openCreateGroupRef={ref} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    ref.current?.();
    expect(await screen.findByPlaceholderText("group.name")).toBeTruthy();
    return onToast;
  }

  const createButton = () => screen.getByText("action.create").closest("button")!;
  const pickPlatformSelect = () =>
    screen.getAllByTestId("native-select").find(s => Array.from((s as HTMLSelectElement).options).some(o => o.value === "11"))!;

  it("创建成功：含平台关联 → create + setPlatforms + 刷新 + 弹窗关", async () => {
    const onGroupsChanged = vi.fn();
    const ref: { current: (() => void) | null } = { current: null };
    const onToast = await openCreate(ref);
    fireEvent.change(screen.getByPlaceholderText("group.name"), { target: { value: "Ng" } });
    fireEvent.change(pickPlatformSelect(), { target: { value: "11" } });
    fireEvent.click(createButton());
    await waitFor(() => expect(apiMocks.createGroup).toHaveBeenCalledWith(expect.objectContaining({ name: "Ng", routing_mode: "health_aware" })));
    expect(apiMocks.setPlatforms).toHaveBeenCalledWith(99, [{ platform_id: 11, priority: 1, weight: 1 }]);
    await waitFor(() => expect(onGroupsChanged).not.toHaveBeenCalled()); // 未传 onGroupsChanged 不炸
    await waitFor(() => expect(screen.queryByPlaceholderText("group.name")).toBeNull());
    expect(onToast).not.toHaveBeenCalledWith(expect.objectContaining({ ok: false }));
  });

  it("创建成功回调 onGroupsChanged；创建失败 → toast err", async () => {
    const onGroupsChanged = vi.fn();
    const ref: { current: (() => void) | null } = { current: null };
    const onToast = await openCreate(ref, vi.fn(), onGroupsChanged);
    fireEvent.change(screen.getByPlaceholderText("group.name"), { target: { value: "Ng" } });
    fireEvent.click(createButton());
    await waitFor(() => expect(onGroupsChanged).toHaveBeenCalledTimes(1));
    // 失败路径：再次打开创建视图
    await waitFor(() => expect(screen.queryByPlaceholderText("group.name")).toBeNull());
    ref.current?.();
    fireEvent.change(await screen.findByPlaceholderText("group.name"), { target: { value: "Ng2" } });
    apiMocks.createGroup.mockRejectedValueOnce(new Error("nope"));
    fireEvent.click(createButton());
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.createFailed") })));
  });
});

describe("批次 5 — 编辑分组视图（Settings → 保存 / 失败 / 取消）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  async function openEditView(onToast = vi.fn()) {
    const onGroupsChanged = vi.fn();
    render(<GroupsEmbedded onToast={onToast} onGroupsChanged={onGroupsChanged} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-section-settings");
    expect(await screen.findByText("action.save")).toBeTruthy();
    return { onToast, onGroupsChanged };
  }

  it("保存成功：group update + setPlatforms + 单组就地刷新", async () => {
    const { onGroupsChanged } = await openEditView();
    fireEvent.click(screen.getByText("action.save"));
    await waitFor(() => expect(apiMocks.groupUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 1, name: "First", routing_mode: "failover" })));
    expect(apiMocks.setPlatforms).toHaveBeenCalledWith(1, [
      { platform_id: 11, priority: 1, weight: 1 },
      { platform_id: 12, priority: 2, weight: 1 },
    ]);
    await waitFor(() => expect(apiMocks.groupGet).toHaveBeenCalledWith(1));
    await waitFor(() => expect(onGroupsChanged).toHaveBeenCalledTimes(1));
    // 保存成功 → 回列表
    expect((await screen.findAllByTestId("group-section-menu")).length).toBe(12);
  });

  it("E2：用途未改动 → 保存时不调 group_set_purpose", async () => {
    await openEditView();
    fireEvent.click(screen.getByText("action.save"));
    await waitFor(() => expect(apiMocks.groupUpdate).toHaveBeenCalled());
    expect(apiMocks.setPurpose).not.toHaveBeenCalled();
  });

  it("E2：用途改动 → 保存时调 group_set_purpose(id, trim 后文本)", async () => {
    await openEditView();
    fireEvent.change(screen.getByTestId("group-edit-purpose"), { target: { value: "  Coding agents " } });
    fireEvent.click(screen.getByText("action.save"));
    await waitFor(() => expect(apiMocks.setPurpose).toHaveBeenCalledWith(1, "Coding agents"));
  });

  it("保存失败 → toast err 不回列表；取消 → 回列表", async () => {
    const { onToast } = await openEditView();
    apiMocks.groupUpdate.mockRejectedValueOnce(new Error("save-boom"));
    fireEvent.click(screen.getByText("action.save"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("save-boom") })));
    expect(screen.getByText("action.save")).toBeTruthy(); // 仍在编辑视图
    fireEvent.click(screen.getAllByText("action.cancel").find(b => b.closest("button"))!);
    expect((await screen.findAllByTestId("group-section-menu")).length).toBe(12);
  });
});

describe("批次 5 — 分组详情页（映射 / 优先级 / 行操作 / 一键测试 / nav-reset）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  async function openDetail(onToast = vi.fn()) {
    const onGroupsChanged = vi.fn();
    const onNavigate = vi.fn();
    spies.onCreatePlatform = vi.fn();
    spies.onEditPlatform = vi.fn();
    render(<GroupsEmbedded
      onToast={onToast} onGroupsChanged={onGroupsChanged} onNavigate={onNavigate}
      onEditPlatform={spies.onEditPlatform} onCreatePlatform={spies.onCreatePlatform} onDuplicatePlatform={vi.fn()}
    />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-section-detail");
    expect(await screen.findByTestId("group-detail-page")).toBeTruthy();
    return { onToast, onGroupsChanged, onNavigate };
  }

  it("模型映射删除：group.update 带空映射 + 单组刷新", async () => {
    const { onGroupsChanged } = await openDetail();
    expect(screen.getByTestId("detail-mappings")).toBeTruthy();
    fireEvent.click(screen.getByTitle("group.deleteMapping"));
    await waitFor(() => expect(apiMocks.groupUpdate).toHaveBeenCalledWith(expect.objectContaining({ id: 1, model_mappings: [] })));
    await waitFor(() => expect(apiMocks.groupGet).toHaveBeenCalledWith(1));
    await waitFor(() => expect(onGroupsChanged).toHaveBeenCalledTimes(1));
  });

  it("候选优先级：输入 + 失焦提交 → setPlatformLevelPriority；失败回滚 + toast", async () => {
    const { onToast } = await openDetail();
    const lp = screen.getAllByTestId("row-level")[0] as HTMLInputElement;
    fireEvent.change(lp, { target: { value: "7" } });
    fireEvent.blur(lp);
    await waitFor(() => expect(apiMocks.setLevelPriority).toHaveBeenCalledWith(1, 11, 7));
    // 失败回滚
    apiMocks.setLevelPriority.mockRejectedValueOnce(new Error("lp-boom"));
    fireEvent.change(lp, { target: { value: "8" } });
    fireEvent.blur(lp);
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.levelPriorityFailed") })));
  });

  it("行操作：编辑 / 详情 / 复制 / 一键测试 / + 添加平台", async () => {
    const { onNavigate } = await openDetail();
    // + 添加平台（onCreatePlatform 预绑本组）
    fireEvent.click(screen.getByText("group.detail.addPlatform"));
    expect(spies.onCreatePlatform).toHaveBeenCalledWith([1], 1);
    // 行内编辑按钮 → onEditPlatform（Groups.tsx onEditPlatform={p => cardService.onEdit(p)} 直调父级）
    fireEvent.click(screen.getAllByTitle("action.edit").find(b => (b as HTMLElement).tagName === "BUTTON")!);
    await waitFor(() => expect(spies.onEditPlatform).toHaveBeenCalledWith(expect.objectContaining({ id: 11 })));
    // 一键测试本组
    fireEvent.click(screen.getByText("group.testAll"));
    await waitFor(() => expect(modelTestMock.test).toHaveBeenCalled());
    expect(modelTestMock.test.mock.calls[0]![0]).toMatchObject({ platform_id: 11 });
    // 行详情 → onNavigate("platforms", { detail: true })
    fireEvent.click(screen.getAllByTestId("row-chevron")[0]);
    fireEvent.pointerDown(screen.getAllByTestId("row-menu")[0], { button: 0, ctrlKey: false }); // 详情收进行尾 ⋯ 菜单
    fireEvent.click(screen.getByTestId("row-detail-item"));
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("platforms", expect.objectContaining({ detail: true, platformId: 11 })));
  });

  it("nav-reset：id=platforms 收起详情回列表；其他 id 不动", async () => {
    await openDetail();
    window.dispatchEvent(new CustomEvent("aidog:nav-reset", { detail: { id: "other" } }));
    expect(screen.getByTestId("group-detail-page")).toBeTruthy();
    window.dispatchEvent(new CustomEvent("aidog:nav-reset", { detail: { id: "platforms" } }));
    expect((await screen.findAllByTestId("group-section-menu")).length).toBe(12);
  });

  // ── 批次 15 补盖：detail 返回回调 + 成员行删除分发（makeGroupCardActions.onDelete 找到平台分支）──
  it("detail-back → onClose 回列表页（batch15）", async () => {
    await openDetail();
    fireEvent.click(screen.getByTestId("detail-back"));
    await waitFor(() => expect(screen.queryByTestId("group-detail-page")).not.toBeInTheDocument());
  });

  it("成员行 ⋯ 菜单「删除平台」→ makeGroupCardActions(gid).onDelete 命中平台（batch15）", async () => {
    await openDetail();
    fireEvent.click(document.querySelector('[data-plat-id="11"] [data-testid="row-chevron"]')!);
    const menu = document.querySelector('[data-plat-id="11"] [data-testid="row-menu"]')!;
    expect(menu).toBeTruthy();
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(menu);
    fireEvent.click(screen.getByText("platform.deletePlatformMenu"));
    // onDelete → handleGroupRemovePlatform → 拉 fresh 组列表 → 确认弹窗打开（不点确认）
    await waitFor(() => expect(screen.getByText("group.deletePlatformTitle")).toBeInTheDocument());
  });
});

// onCreatePlatform / onEditPlatform spy（用模块级可变变量，beforeEach 里重建）
const spies: Record<string, vi.Mock | undefined> = {};

// jsdom 无 EventSource：编辑视图 / 详情 flow / 一键测试面板经 modelPrices 订阅 registry 更新
// （transport.httpListen → new EventSource）。stub 掉，行为零外呼。
vi.stubGlobal("EventSource", class {
  url = ""; readyState = 0; withCredentials = false;
  onopen: unknown = null; onmessage: unknown = null; onerror: unknown = null; onclose: unknown = null;
  addEventListener() {} removeEventListener() {} close() {}
});

describe("批次 5 — 列表展开区行操作与删平台 modal", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  /** 渲染列表并展开第一组，返回该组 section 与平台行集合。 */
  async function openListWithRows(onToast = vi.fn(), onNavigate?: vi.Mock) {
    spies.onEditPlatform = vi.fn();
    render(<GroupsEmbedded onToast={onToast} onNavigate={onNavigate}
      onEditPlatform={spies.onEditPlatform} onPlatformDeleted={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    const section = document.querySelector<HTMLElement>("[data-group-id='1']")!;
    if (section.getAttribute("data-expanded") !== "true") fireEvent.click(section.querySelector("[data-testid='group-section-chev']")!);
    // 行内只留开关 / 编辑 / 展开：详情、菜单等其余操作在展开面板里，先展开各行。
    for (const chev of section.querySelectorAll<HTMLElement>("[data-testid='row-chevron']")) fireEvent.click(chev);
    const rowMenus = () => [...section.querySelectorAll<HTMLElement>("[data-testid='row-menu']")];
    await waitFor(() => expect(rowMenus().length).toBe(2));
    return { onToast, onNavigate, section, rowMenus };
  }

  // 只用 pointerDown 开菜单（trigger 的 click 会把刚开的菜单 toggle 关掉，时序不稳）；
  // 菜单内容 portal 到 body，等条目出现再继续。
  const openRowMenu = async (menu: HTMLElement) => {
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    await waitFor(() => expect(screen.getByText("platform.deletePlatformMenu")).toBeTruthy());
  };

  it("启停：乐观 patch + platformApi.update（写回 null 回滚语义）", async () => {
    await openListWithRows();
    const toggle = document.querySelector<HTMLElement>("[data-group-id='1'] [data-testid='row-toggle']")!;
    const before = toggle.getAttribute("data-state");
    fireEvent.click(toggle);
    await waitFor(() => expect(apiMocks.update).toHaveBeenCalledWith(expect.objectContaining({ id: 11, status: "disabled" })));
    expect(document.querySelector("[data-group-id='1'] [data-testid='row-toggle']")!.getAttribute("data-state")).toBe(before);
  });

  it("启停失败：乐观翻转后回滚到原状态，并 toast 失败（批次 3）", async () => {
    apiMocks.update.mockRejectedValueOnce("upstream refused");
    const { onToast } = await openListWithRows();
    const sel = "[data-group-id='1'] [data-testid='row-toggle']";
    const before = document.querySelector<HTMLElement>(sel)!.getAttribute("data-state");
    fireEvent.click(document.querySelector<HTMLElement>(sel)!);
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false })));
    expect(document.querySelector<HTMLElement>(sel)!.getAttribute("data-state")).toBe(before);
  });

  it("行详情 / 行复制 → onNavigate 携上下文", async () => {
    const onNavigate = vi.fn();
    await openListWithRows(vi.fn(), onNavigate);
    fireEvent.pointerDown(document.querySelector("[data-group-id='1'] [data-testid='row-menu']")!, { button: 0, ctrlKey: false });
    fireEvent.click(await screen.findByTestId("row-detail-item"));
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("platforms", expect.objectContaining({ detail: true, platformId: 11 })));
  });

  it("行菜单复制 → onNavigate duplicate；行内编辑 → onEditPlatform", async () => {
    const onNavigate = vi.fn();
    const { rowMenus } = await openListWithRows(vi.fn(), onNavigate);
    // 行内编辑按钮（title=action.edit）→ cardService.onEdit → cards.handleEdit → onEditPlatform prop
    const section = document.querySelector<HTMLElement>("[data-group-id='1']")!;
    fireEvent.click(section.querySelectorAll("[title='action.edit']")[0]);
    await waitFor(() => expect(spies.onEditPlatform).toHaveBeenCalledWith(expect.objectContaining({ id: 11 })));
    // 行菜单：Duplicate → cardService.onDuplicate 未传 onDuplicatePlatform → onNavigate duplicate:true
    await openRowMenu(rowMenus()[0]);
    fireEvent.click(await screen.findByText("platform.duplicate"));
    await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("platforms", expect.objectContaining({ duplicate: true, platformId: 11 })));
  });

  it("删平台 modal（单组）：确认 → platformApi.delete + onPlatformDeleted", async () => {
    const { rowMenus } = await openListWithRows();
    await openRowMenu(rowMenus()[0]);
    fireEvent.click(await screen.findByText("platform.deletePlatformMenu"));
    expect(await screen.findByText("group.deletePlatformTitle")).toBeTruthy();
    fireEvent.click(screen.getByText("group.deletePlatformAction"));
    await waitFor(() => expect(apiMocks.del).toHaveBeenCalledWith(11));
    await waitFor(() => expect(screen.queryByText("group.deletePlatformTitle")).toBeNull());
  });

  it("删平台 modal（跨组）：移出本组 → groupApi.setPlatforms 重设本组成员", async () => {
    g3.platforms.push({ platform: plat2, priority: 1, weight: 1, level_priority: 5 });
    try {
      const { rowMenus } = await openListWithRows();
      await openRowMenu(rowMenus()[1]);
      fireEvent.click(await screen.findByText("platform.deletePlatformMenu"));
      expect(await screen.findByText("group.deletePlatformMultiTitle")).toBeTruthy();
      fireEvent.click(screen.getByText("group.removeFromGroupAction"));
      await waitFor(() => expect(apiMocks.setPlatforms).toHaveBeenCalledWith(1, [{ platform_id: 11, priority: 1, weight: 1 }]));
      await waitFor(() => expect(screen.queryByText("group.deletePlatformMultiTitle")).toBeNull());
    } finally {
      g3.platforms.pop();
    }
  });

  it("删平台 modal（跨组）：移出本组失败 → toast err", async () => {
    g3.platforms.push({ platform: plat2, priority: 1, weight: 1, level_priority: 5 });
    try {
      const { onToast, rowMenus } = await openListWithRows();
      await openRowMenu(rowMenus()[1]);
      fireEvent.click(await screen.findByText("platform.deletePlatformMenu"));
      await screen.findByText("group.deletePlatformMultiTitle");
      apiMocks.setPlatforms.mockRejectedValueOnce(new Error("rm-boom"));
      fireEvent.click(screen.getByText("group.removeFromGroupAction"));
      await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.removeFromGroupFailed") })));
    } finally {
      g3.platforms.pop();
    }
  });

  it("删平台 modal（跨组）：fresh 拉取失败回退 details 仍弹 + 删除全部", async () => {
    g3.platforms.push({ platform: plat2, priority: 1, weight: 1, level_priority: 5 });
    try {
      const { rowMenus } = await openListWithRows();
      // fresh 拉取失败 → 回退前端 details（groupCountOf 路径）仍弹 multi
      vi.mocked(groupDetailApi.list).mockRejectedValueOnce(new Error("list-boom"));
      await openRowMenu(rowMenus()[1]);
      fireEvent.click(await screen.findByText("platform.deletePlatformMenu"));
      expect(await screen.findByText("group.deletePlatformMultiTitle")).toBeTruthy();
      fireEvent.click(screen.getByText("group.deleteFromAllGroupsAction"));
      await waitFor(() => expect(apiMocks.del).toHaveBeenCalledWith(12));
    } finally {
      g3.platforms.pop();
    }
  });

  it("删平台失败 → toast err + modal 关", async () => {
    const { onToast, rowMenus } = await openListWithRows();
    apiMocks.del.mockRejectedValueOnce(new Error("del-boom"));
    await openRowMenu(rowMenus()[0]);
    fireEvent.click(await screen.findByText("platform.deletePlatformMenu"));
    fireEvent.click(await screen.findByText("group.deletePlatformAction"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("platform.deleteFail") })));
    await waitFor(() => expect(screen.queryByText("group.deletePlatformTitle")).toBeNull());
  });
});

describe("批次 5 — 分组菜单（删除 / 默认 / 清理 / 一键测试）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  async function openGroupMenu(onToast = vi.fn()) {
    const onGroupsChanged = vi.fn();
    render(<GroupsEmbedded onToast={onToast} onGroupsChanged={onGroupsChanged} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    fireEvent.pointerDown(screen.getAllByTestId("group-section-menu")[0], { button: 0, ctrlKey: false });
    fireEvent.click(screen.getAllByTestId("group-section-menu")[0]);
    await waitFor(() => expect(screen.getByText("group.delete")).toBeTruthy());
    return { onToast, onGroupsChanged };
  }

  it("删除分组：菜单项 → 二次确认弹窗 → handleDeleteGroup", async () => {
    const { onGroupsChanged } = await openGroupMenu();
    fireEvent.click(screen.getByText("group.delete"));
    // GroupListView 的二次确认 AlertDialog（onDelete 只置 deleteGroupId）
    expect(await screen.findByText("group.deleteConfirm")).toBeTruthy();
    fireEvent.click(screen.getByText("action.delete"));
    await waitFor(() => expect(apiMocks.deleteGroup).toHaveBeenCalledWith(1));
    await waitFor(() => expect(onGroupsChanged).toHaveBeenCalled());
  });

  it("设为默认 → groupApi.setDefault(组 id)", async () => {
    await openGroupMenu();
    fireEvent.click(screen.getByText("group.setAsDefault"));
    await waitFor(() => expect(apiMocks.setDefault).toHaveBeenCalledWith(1));
  });

  it("清理失效：preview 两段展示 + 确认（none / 有清理 / 失败三态）", async () => {
    const { onToast } = await openGroupMenu();
    fireEvent.click(screen.getByText("group.purgeDisabled"));
    expect(await screen.findByText("platform.purgeDisabledActionUnassign")).toBeTruthy();
    // 零清理
    apiMocks.purgeDisabled.mockResolvedValueOnce({ deletedIds: [], unassignedIds: [] });
    fireEvent.click(await screen.findByText("group.purgeConfirmAction"));
    await waitFor(() => expect(apiMocks.purgeDisabled).toHaveBeenCalledWith(1));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: true, text: "platform.purgeDisabledNone" })));
    // 有清理（delete 段也需要 preview 数据：默认 preview 只给 unassign，改 mock 覆盖 delete 段）
    apiMocks.purgeDisabledPreview.mockResolvedValueOnce([{ id: 12, name: "P12", action: "delete" as const, reason: "auth_failed" as const }]);
    apiMocks.purgeDisabled.mockResolvedValueOnce({ deletedIds: [12], unassignedIds: [] });
    fireEvent.pointerDown(screen.getAllByTestId("group-section-menu")[0], { button: 0, ctrlKey: false });
    fireEvent.click(screen.getAllByTestId("group-section-menu")[0]);
    fireEvent.click(await screen.findByText("group.purgeDisabled"));
    expect(await screen.findByText("platform.purgeDisabledActionDelete")).toBeTruthy();
    fireEvent.click(await screen.findByText("group.purgeConfirmAction"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: true, text: expect.stringContaining("group.purgeDisabledDone") })));
    // 失败
    apiMocks.purgeDisabled.mockRejectedValueOnce(new Error("purge-boom"));
    fireEvent.pointerDown(screen.getAllByTestId("group-section-menu")[0], { button: 0, ctrlKey: false });
    fireEvent.click(screen.getAllByTestId("group-section-menu")[0]);
    fireEvent.click(await screen.findByText("group.purgeDisabled"));
    fireEvent.click(await screen.findByText("group.purgeConfirmAction"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.purgeDisabled") })));
  });

  it("菜单一键测试 → modelTestApi.test", async () => {
    await openGroupMenu();
    fireEvent.click(screen.getByText("group.testAll"));
    await waitFor(() => expect(modelTestMock.test).toHaveBeenCalled());
  });
});

describe("批次 5 — quota 自动初拉 + 行展开回灌", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
  });

  it("api_key 平台：quota 自动初拉 + 行展开持久化回灌", async () => {
    platList.push(platcc);
    g1.platforms.push({ platform: platcc, priority: 3, weight: 1, level_priority: 5 });
    try {
      const onToast = vi.fn();
      const onNavigate = vi.fn();
      render(<GroupsEmbedded onToast={onToast} onNavigate={onNavigate} />);
      await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
      // quota 自动初拉（api_key 平台）+ 行展开回灌（extra._ui_expand_grp）
      await waitFor(() => expect(quotaMock.query).toHaveBeenCalled());
      const section = document.querySelector<HTMLElement>("[data-group-id='1']")!;
      if (section.getAttribute("data-expanded") !== "true") fireEvent.click(section.querySelector("[data-testid='group-section-chev']")!);
      await waitFor(() => expect(section.querySelector("[data-platform-id='13'] [data-testid='row-detail']")).toBeTruthy());
      // E3：展开面板的「高峰期禁用」开关 → platformApi.update(extra 含 disable_during_peak)
      fireEvent.click(section.querySelector("[data-platform-id='13'] [data-testid='row-detail-peak-switch']")!);
      await waitFor(() => expect(apiMocks.update).toHaveBeenCalledWith(expect.objectContaining({ id: 13, extra: expect.stringContaining('"disable_during_peak":true') })));
    } finally {
      platList.pop();
      g1.platforms.pop();
    }
  });
});

describe("批次 5 — 批量删除 fresh 拉取失败回退 details", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
  });

  it("groupDetailApi.list 失败 → 仍用前端 details 弹批量删除确认", async () => {
    render(<GroupsEmbedded onToast={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-batch-start");
    fireEvent.click(await screen.findByText(/selectAll|全选|Select all/i));
    vi.mocked(groupDetailApi.list).mockRejectedValueOnce(new Error("fresh-boom"));
    fireEvent.click(await screen.findByText("group.batchDelete"));
    expect(await screen.findByText("group.batchDeleteTitle")).toBeTruthy();
  });
});

describe("批次 5 — 收尾缺口（modal cancel / 写失败 toast / 平台名搜索）", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.stubGlobal("IntersectionObserver", class { observe() {} disconnect() {} unobserve() {} });
    Element.prototype.hasPointerCapture ??= () => false;
    Element.prototype.setPointerCapture ??= () => {};
    Element.prototype.releasePointerCapture ??= () => {};
    Element.prototype.scrollIntoView ??= () => {};
    apiMocks.groupGet.mockImplementation(async () => g1);
  });

  it("四个批量 modal 的取消按钮 → onClose（不执行批量）", async () => {
    render(<GroupsEmbedded onToast={vi.fn()} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-batch-start");
    fireEvent.click(await screen.findByText(/selectAll|全选|Select all/i));
    for (const [tool, title] of [
      ["group.batchDelete", "group.batchDeleteTitle"],
      ["group.batchOverrideModels", "group.batchOverrideModelsTitle"],
      ["group.batchSetStatus", "group.batchSetStatusTitle"],
      ["group.batchMoveGroup", "group.batchMoveGroupTitle"],
    ] as [string, string][]) {
      fireEvent.click(await screen.findByText(tool));
      expect(await screen.findByText(title)).toBeTruthy();
      fireEvent.click(screen.getByText("action.cancel"));
      await waitFor(() => expect(screen.queryByText(title)).toBeNull());
      expect(batchMocks.batchDelete).not.toHaveBeenCalled();
      expect(batchMocks.batchOverrideModels).not.toHaveBeenCalled();
      expect(batchMocks.batchSetStatus).not.toHaveBeenCalled();
      expect(batchMocks.batchMoveGroup).not.toHaveBeenCalled();
    }
  });

  it("创建视图取消 → 回列表（closeCreate）", async () => {
    const ref: { current: (() => void) | null } = { current: null };
    render(<GroupsEmbedded onToast={vi.fn()} openCreateGroupRef={ref} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    ref.current?.();
    expect(await screen.findByPlaceholderText("group.name")).toBeTruthy();
    fireEvent.click(screen.getByText("action.cancel"));
    expect((await screen.findAllByTestId("group-section-menu")).length).toBe(12);
  });

  it("删除分组失败 → toast err", async () => {
    const onToast = vi.fn();
    render(<GroupsEmbedded onToast={onToast} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    fireEvent.pointerDown(screen.getAllByTestId("group-section-menu")[0], { button: 0, ctrlKey: false });
    fireEvent.click(screen.getAllByTestId("group-section-menu")[0]);
    fireEvent.click(await screen.findByText("group.delete"));
    await screen.findByText("group.deleteConfirm");
    apiMocks.deleteGroup.mockRejectedValueOnce(new Error("del-group-boom"));
    fireEvent.click(screen.getByText("action.delete"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.deleteFailed") })));
  });

  it("设默认失败 → toast err", async () => {
    const onToast = vi.fn();
    render(<GroupsEmbedded onToast={onToast} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    fireEvent.pointerDown(screen.getAllByTestId("group-section-menu")[0], { button: 0, ctrlKey: false });
    fireEvent.click(screen.getAllByTestId("group-section-menu")[0]);
    apiMocks.setDefault.mockRejectedValueOnce(new Error("default-boom"));
    fireEvent.click(await screen.findByText("group.setAsDefault"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.setDefaultFailed") })));
  });

  it("模型映射删除失败 → toast err", async () => {
    const onToast = vi.fn();
    render(<GroupsEmbedded onToast={onToast} />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(12));
    await clickGroupMenuItem("group-section-detail");
    expect(await screen.findByTestId("detail-mappings")).toBeTruthy();
    apiMocks.groupUpdate.mockRejectedValueOnce(new Error("mapping-boom"));
    fireEvent.click(screen.getByTitle("group.deleteMapping"));
    await waitFor(() => expect(onToast).toHaveBeenCalledWith(expect.objectContaining({ ok: false, text: expect.stringContaining("group.deleteMappingFailed") })));
  });

  it("平台名搜索（组名不命中）：只显命中平台所在组", async () => {
    render(<GroupsEmbedded onToast={vi.fn()} searchQuery="P11" />);
    await waitFor(() => expect(screen.getAllByTestId("group-section-menu").length).toBe(1));
    expect(document.querySelector("[data-group-id='1']")).toBeTruthy();
  });
});
