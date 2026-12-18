// GroupDetailPage 就近测试：三栏挂载 + 成员行 + 切组 + 趋势卡。
// 选择器锚稳定 testid；文案断言用 i18n key（test/render 回退 key）。
import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { fireEvent } from "@testing-library/react";
import { render, screen, waitFor } from "../../test/render";
import type { GroupDailyBreakdown } from "../../services/api";

vi.mock("../ModelTestPanel", () => ({
  ModelTestPanel: (props: { platform: { id: number }; onResult: (ok: boolean) => void; onClose: () => void }) => (
    <div data-testid="model-test-panel">
      mtp-{props.platform.id}
      <button data-testid="mtp-ok" onClick={() => props.onResult(true)} />
      <button data-testid="mtp-fail" onClick={() => props.onResult(false)} />
      <button data-testid="mtp-close" onClick={() => props.onClose()} />
    </div>
  ),
}));
vi.mock("../../services/api", async () => {
  const actual = await vi.importActual<typeof import("../../services/api")>("../../services/api");
  return {
    ...actual,
    platformApi: { ...actual.platformApi, errorStatus: vi.fn() },
    groupFlowApi: {
      flow: vi.fn().mockResolvedValue([]),
      latestRouting: vi.fn().mockResolvedValue(null),
      daily: vi.fn(),
    },
  };
});
// 批量条「按状态选」：Radix Select 换原生 select（onFocus 触发 onOpenChange 展开语义）
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange, onOpenChange }: {
    children: React.ReactNode; value: string;
    onValueChange: (v: string) => void; onOpenChange?: (open: boolean) => void;
  }) => (
    <select
      data-testid="mock-select"
      value={value}
      onFocus={() => onOpenChange?.(true)}
      onChange={(e) => onValueChange?.(e.target.value)}
    >
      {children}
    </select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value, ...rest }: { children: React.ReactNode; value: string } & React.OptionHTMLAttributes<HTMLOptionElement>) => (
    <option value={value} {...rest}>{children}</option>
  ),
}));

// 币种 store 首次订阅的 refresh 固定回 USD（空操作）；用例用 setDisplayCurrency 同步注入 CNY。
vi.mock("../../services/api/currency", () => ({
  DISPLAY_CURRENCY_EVENT: "display-currency-updated",
  displayCurrencyApi: { get: vi.fn().mockResolvedValue({ code: "USD", symbol: "$", decimals: 2, rate: 1, table: [] }) },
}));

import { groupFlowApi, platformApi } from "../../services/api";
import { setDisplayCurrency, USD_DISPLAY } from "../../utils/displayCurrency";
import { GroupDetailPage } from "./GroupDetailPage";

const daily: GroupDailyBreakdown[] = [
  { day: "2026-10-25", platform_id: 1, requests: 100, est_cost: 0.5 },
  { day: "2026-10-25", platform_id: 2, requests: 40, est_cost: 0.2 },
  { day: "2026-10-26", platform_id: 1, requests: 60, est_cost: 0.3 },
];

const detail = {
  group: { id: 1, name: "main", group_key: "gk", routing_mode: "failover", is_default: true },
  platforms: [
    { platform: { id: 1, platform_type: "glm_coding", status: "enabled" }, priority: 1, weight: 1, level_priority: 8 },
    { platform: { id: 2, platform_type: "deepseek", status: "auto_disabled" }, priority: 2, weight: 1, level_priority: 5 },
  ],
  model_mappings: [{ source_model: "gpt-5.2", target_platform_id: 2, target_model: "deepseek-v4", request_timeout_secs: 60, connect_timeout_secs: 10 }],
} as never;
const details = [detail] as never;
const platforms = [
  { id: 1, platform_type: "glm_coding", status: "enabled", endpoints: [{ protocol: "openai" }], models: {} },
  { id: 2, platform_type: "deepseek", status: "auto_disabled", endpoints: [], models: {} },
] as never;
const cards = {
  quotaMap: { 1: { success: true, error: null, queried_at: 0, balance: { remaining: 30, total: 100, used: 70, currency: "CNY", is_valid: true }, coding_plan: null } },
  quotaRealIds: {}, quotaRefreshing: {}, usageMap: {
    1: { total_requests: 800, success_count: 790, total_input_tokens: 1, total_output_tokens: 1, total_cache_tokens: 0, cache_rate: 0, recent_failures: 0, recent_total: 0, total_cost: 3.2, today_tokens: 1248, today_cost: 4.8 },
    2: { total_requests: 200, success_count: 100, total_input_tokens: 1, total_output_tokens: 1, total_cache_tokens: 0, cache_rate: 0, recent_failures: 9, recent_total: 10, total_cost: 0.4, today_tokens: 56, today_cost: 0.03 },
  },
  expandedIds: new Set<number>(), testResults: {}, testingId: null, faviconFailed: new Set<number>(), lastTestMap: { 1: { success: true, status_code: 200, duration_ms: 342, created_at: 0, error: "", response_body: "" } },
  refreshQuota: vi.fn().mockResolvedValue(undefined),
} as never;

const baseProps = {
  detail, details, platforms,
  t: ((k: string) => k) as never,
  groupStats: { gk: { total_requests: 1000, success_count: 890, total_input_tokens: 1, total_output_tokens: 1, total_cache_tokens: 0, cache_rate: 0, recent_failures: 0, recent_total: 0, total_cost: 4.83, today_tokens: 1248, today_cost: 4.8 } } as never,
  groupLast: {},
  cards,
  cardService: { onQuickTest: vi.fn(), onEdit: vi.fn(), onShare: vi.fn(), onDuplicate: vi.fn(), onViewLogs: vi.fn(), onCustomTest: vi.fn(), onToggleEnabled: vi.fn() } as never,
  groupTestRunning: false,
  onMemberPointerDown: vi.fn(), memberDropIndicator: null,
  onSelectGroup: vi.fn(), onClose: vi.fn(), onEditGroup: vi.fn(),
  onTestGroup: vi.fn(), onEditPlatform: vi.fn(),
  onDeleteMapping: vi.fn(), onAddPlatform: vi.fn(), onSetLevelPriority: vi.fn(),
  onDeletePlatform: vi.fn(),
  onBatchDelete: vi.fn(), onBatchOverrideModels: vi.fn(), onBatchSetStatus: vi.fn(), onBatchMoveGroup: vi.fn(),
};

describe("GroupDetailPage — 观测台三栏", () => {
  beforeEach(() => vi.clearAllMocks());

  it("顶栏显示最近请求：失败带原因，点击导航到日志详情", () => {
    vi.mocked(groupFlowApi.daily).mockResolvedValue([]);
    const onNavigate = vi.fn();
    const last = { id: "log-9", status_code: 502, created_at: Date.now(), duration_ms: 1, blocked_reason: "", error: "boom" };
    render(<GroupDetailPage {...baseProps} groupLast={{ gk: last }} onNavigate={onNavigate} />);
    const el = screen.getByTestId("group-last-request");
    expect(el.getAttribute("data-state")).toBe("failed");
    expect(screen.getByTestId("group-last-request-reason").getAttribute("title")).toBe("boom");
    fireEvent.click(el);
    expect(onNavigate).toHaveBeenCalledWith("logs", { groupKey: "gk", logId: "log-9" });
  });

  it("双栏挂载：统计带 / flow / 成员表 / 趋势", async () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue(daily);
    render(<GroupDetailPage {...baseProps} />);
    expect(document.querySelector('[data-testid="detail-group-list"]')).toBeNull(); // 左栏 GROUPS 已移除
    expect(document.querySelector('[data-testid="detail-stats"]')).toBeTruthy();
    await waitFor(() => expect(document.querySelector('[data-testid="detail-flow"]')).toBeTruthy());
    expect(document.querySelector('[data-testid="detail-members"]')).toBeTruthy();
    // pgtop 必须显示当前组名（否则全页无组名可辨，误判开成别的组）
    expect(screen.getByText("main")).toBeTruthy();
    // 成员行（复用 PlatformRow）：平台名 + 熔断徽标 + 配额条 + 刷新按钮 + 优先级输入
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-chevron"]')!); // 协议 / 刷新按钮在展开面板里
    expect(document.querySelector('[data-plat-id="1"]')!.textContent).toContain("glm_coding");
    expect(document.querySelector('[data-plat-id="2"]')!.textContent).toContain("platform.autoDisabledBadge");
    expect(document.querySelector('[data-plat-id="1"] [data-testid="row-quota-bar"]')).toBeTruthy();
    // 刷新额度收进行尾 ⋯ 菜单（批次 3 F8）
    expect(document.querySelector('[data-plat-id="1"] [data-testid="row-level"]')).toBeTruthy();
    fireEvent.pointerDown(document.querySelector('[data-plat-id="1"] [data-testid="row-menu"]')!, { button: 0, ctrlKey: false });
    fireEvent.click(screen.getByTestId("row-refresh-quota"));
    expect(cards.refreshQuota).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
    // 模型映射 chip 链
    expect(document.querySelector('[data-testid="detail-mappings"]')!.textContent).toContain("gpt-5.2");
    // 趋势卡拿到 daily 后渲染两排柱（top2 平台）
    await waitFor(() => expect(document.querySelector('[data-testid="detail-trend"] [title*="2026-10-25"]')).toBeTruthy());
  });

  it("pgtop 不展示全局统计（其它分组的信息），只显当前组成员数", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    const page = document.querySelector('[data-testid="group-detail-page"]')!;
    // 2026-10-27 用户报：详情页 pgtop 显示「7 个分组 · 13 个平台关联」——details.length
    // 是全部分组数、totalPlatLinks 是全部分组的关联和，都是别的分组的信息，禁入详情页
    expect(page.textContent).not.toContain("group.detail.countGroups");
    expect(page.textContent).not.toContain("group.detail.countLinks");
    expect(page.textContent).toContain("group.platforms"); // 当前组自己的成员数
  });

  it("返回 → onClose", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-back"]')!);
    expect(baseProps.onClose).toHaveBeenCalled();
  });

  it("映射删除按钮 → onDeleteMapping(groupId, index)", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    const del = document.querySelector('[data-testid="detail-mappings"] button')!;
    fireEvent.click(del);
    expect(baseProps.onDeleteMapping).toHaveBeenCalledWith(1, 0);
  });
});

describe("GroupDetailPage — 展开面板高峰期禁用开关", () => {
  it("传 onSetDisableDuringPeak 时点开关 → 以 (平台, 取反值) 回调", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    const onSetDisableDuringPeak = vi.fn();
    render(<GroupDetailPage {...baseProps} onSetDisableDuringPeak={onSetDisableDuringPeak} />);
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-chevron"]')!);
    const sw = document.querySelector('[data-plat-id="1"] [data-testid="row-detail-peak-switch"]') as HTMLButtonElement;
    expect(sw.disabled).toBe(false);
    fireEvent.click(sw);
    expect(onSetDisableDuringPeak).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }), true);
  });
});

describe("GroupDetailPage — 成员行拖拽把手", () => {
  it("传 onMemberPointerDown 时渲染把手，pointerDown 冒 pid/gid", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    const handle = document.querySelector('[data-testid="detail-drag-handle"]')!;
    expect(handle).toBeTruthy();
    fireEvent.pointerDown(handle, { clientX: 10, clientY: 10 });
    expect(baseProps.onMemberPointerDown).toHaveBeenCalledWith(
      expect.anything(), 1, 1,
    );
  });
});

describe("GroupDetailPage — 成员多选与批量操作（对齐列表页）", () => {
  it("多选入口 → 批量条出现；勾选平台 → data-selected；批量删除带选中 ids + gid", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-multi-select"]')!);
    expect(document.querySelector('[data-testid="detail-batchbar"]')).toBeTruthy();
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-select"]')!);
    expect(document.querySelector('[data-plat-id="1"] [data-testid="platform-row"]')!.getAttribute("data-selected")).toBe("true");
    fireEvent.click(document.querySelector('[data-testid="detail-batch-delete"]')!);
    expect(baseProps.onBatchDelete).toHaveBeenCalledWith([1], 1);
  });

  it("全选两行；batchDoneSignal 递增 → 自动退出多选（批量条消失）", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    const { rerender } = render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-multi-select"]')!);
    fireEvent.click(document.querySelector('[data-testid="detail-batch-select-all"]')!);
    expect(document.querySelector('[data-plat-id="2"] [data-testid="platform-row"]')!.getAttribute("data-selected")).toBe("true");
    rerender(<GroupDetailPage {...baseProps} batchDoneSignal={1} />);
    expect(document.querySelector('[data-testid="detail-batchbar"]')).toBeNull();
    expect(document.querySelector('[data-plat-id="1"] [data-testid="platform-row"]')!.getAttribute("data-selected")).toBeNull();
  });

  it("成员行 ⋯ 菜单「删除平台…」→ onDeletePlatform(pid)", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-chevron"]')!);
    const menu = document.querySelector('[data-plat-id="1"] [data-testid="row-menu"]')!;
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(menu);
    const item = screen.getByText("platform.deletePlatformMenu");
    fireEvent.click(item);
    expect(baseProps.onDeletePlatform).toHaveBeenCalledWith(1);
  });

  it("成员行 ⋯ 菜单「自定义测试」→ cardService.onCustomTest(p)", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-chevron"]')!);
    const menu = document.querySelector('[data-plat-id="1"] [data-testid="row-menu"]')!;
    fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
    fireEvent.click(menu);
    fireEvent.click(screen.getByText("platform.customTest"));
    expect(baseProps.cardService.onCustomTest).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
  });

  it("cards.testingPlatform 非空 → 挂 ModelTestPanel", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    const setTestingPlatform = vi.fn();
    render(<GroupDetailPage {...baseProps} cards={{ ...cards, testingPlatform: { id: 1 } as never, setTestingPlatform }} />);
    expect(document.querySelector('[data-testid="model-test-panel"]')).toBeTruthy();
  });
});

describe("GroupDetailPage — 显示币种（票 04）", () => {
  afterEach(() => setDisplayCurrency(USD_DISPLAY));

  it("统计带今日费用随币种变化：USD $4.80 → CNY(×7) ¥33.60", () => {
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    const { unmount } = render(<GroupDetailPage {...baseProps} />);
    expect(screen.getByTestId("detail-stats").textContent).toContain("$4.80");
    unmount();
    setDisplayCurrency({ code: "CNY", symbol: "¥", decimals: 2, rate: 7, table: [] });
    render(<GroupDetailPage {...baseProps} />);
    const txt = screen.getByTestId("detail-stats").textContent!;
    expect(txt).toContain("¥33.60");
    expect(txt).not.toContain("$");
  });
});

// ── 覆盖率批次 12：批量四按钮 / 按状态选 / 批量取消 / 成员展开 / 行内动作 / 测试全部 / 测试面板回写 ──
describe("GroupDetailPage — 批次 12", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
    vi.mocked(platformApi.errorStatus!).mockResolvedValue([
      { platform_id: 1, code: 429, source: "log", until_ms: null },
      { platform_id: 2, code: 402, source: "cooldown", until_ms: Date.now() - 10000 },
      { platform_id: 2, code: 401, source: "cooldown", until_ms: Date.now() + 60000 },
    ] as never);
  });

  const enterSelect = () => {
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-multi-select"]')!);
    expect(document.querySelector('[data-testid="detail-batchbar"]')).toBeTruthy();
  };

  it("批量条四按钮：move / status / override 带选中 ids + gid", () => {
    enterSelect();
    fireEvent.click(document.querySelector('[data-testid="detail-batch-select-all"]')!);
    fireEvent.click(document.querySelector('[data-testid="detail-batch-move"]')!);
    expect(baseProps.onBatchMoveGroup).toHaveBeenCalledWith([1, 2], 1);
    fireEvent.click(document.querySelector('[data-testid="detail-batch-status"]')!);
    expect(baseProps.onBatchSetStatus).toHaveBeenCalledWith([1, 2], 1);
    fireEvent.click(document.querySelector('[data-testid="detail-batch-override"]')!);
    expect(baseProps.onBatchOverrideModels).toHaveBeenCalledWith([1, 2], 1);
  });

  it("按状态选：展开触发 errorStatus（过期 cooldown 项被过滤）；动态分类 option 渲染；选中写回", async () => {
    enterSelect();
    const { waitFor } = await import("../../test/render");
    const select = document.querySelector('[data-testid="detail-batchbar"] [data-testid="mock-select"]')!;
    fireEvent.focus(select);
    await waitFor(() => expect(platformApi.errorStatus).toHaveBeenCalled());
    // 动态选项出现：c:rate_limit（平台 1 命中 429）；402 过期 cooldown 项不进 balance
    await waitFor(() => {
      expect(document.querySelector('[data-testid="group-batch-status-opt-c:rate_limit"]')).toBeTruthy();
    });
    // 402 是已过期 cooldown 项 → balance 计 0 → 该动态选项不渲染
    expect(document.querySelector('[data-testid="group-batch-status-opt-c:balance"]')).toBeNull();
    // 选 s:enabled → 平台 1（status enabled）选中
    fireEvent.change(select, { target: { value: "s:enabled" } });
    expect(document.querySelector('[data-plat-id="1"] [data-testid="platform-row"]')!.getAttribute("data-selected")).toBe("true");
    expect(document.querySelector('[data-plat-id="2"] [data-testid="platform-row"]')!.getAttribute("data-selected")).toBeNull();
  });

  it("批量条取消 → 退出多选", () => {
    enterSelect();
    fireEvent.click(document.querySelector('[data-testid="detail-batch-cancel"]')!);
    expect(document.querySelector('[data-testid="detail-batchbar"]')).toBeNull();
  });

  it("成员行展开/收起 → row-detail 出现再消失", () => {
    render(<GroupDetailPage {...baseProps} />);
    expect(document.querySelector('[data-testid="row-detail"]')).toBeNull();
    // 展开点击锚在行内 prow-grid（platform-row 容器无 onClick）
    const grid = document.querySelector('[data-plat-id="1"] .prow2-grid')!;
    fireEvent.click(grid);
    expect(document.querySelector('[data-testid="row-detail"]')).toBeTruthy();
    fireEvent.click(document.querySelector('[data-plat-id="1"] .prow2-grid')!);
    expect(document.querySelector('[data-testid="row-detail"]')).toBeNull();
  });

  it("成员行 row-toggle → cardService.onToggleEnabled", () => {
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="row-toggle"]')!);
    expect(baseProps.cardService.onToggleEnabled).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
  });

  it("成员行菜单：viewLogs / share / duplicate 各自回调", () => {
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-plat-id="1"] [data-testid="row-chevron"]')!); // 菜单在展开面板里
    const openMenu = () => {
      const menu = document.querySelector('[data-plat-id="1"] [data-testid="row-menu"]')!;
      fireEvent.pointerDown(menu, { button: 0, ctrlKey: false });
      fireEvent.click(menu);
    };
    // Radix 菜单点一项即关 → 每项重开
    openMenu();
    fireEvent.click(screen.getByText("platform.viewLogs"));
    expect(baseProps.cardService.onViewLogs).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
    openMenu();
    fireEvent.click(screen.getByText("platform.share.button"));
    expect(baseProps.cardService.onShare).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
    openMenu();
    fireEvent.click(screen.getByText("platform.duplicate"));
    expect(baseProps.cardService.onDuplicate).toHaveBeenCalledWith(expect.objectContaining({ id: 1 }));
  });

  it("测试全部：无 enabled 成员时禁用；有则走 onTestGroup(group, gps)", () => {
    const { rerender } = render(<GroupDetailPage {...baseProps} />);
    const testBtn = screen.getAllByRole("button").find((b) => b.textContent === "group.testAll")!;
    expect(testBtn.hasAttribute("disabled")).toBe(false);
    fireEvent.click(testBtn);
    expect(baseProps.onTestGroup).toHaveBeenCalledWith(
      expect.objectContaining({ id: 1 }),
      expect.arrayContaining([expect.objectContaining({ platform: expect.objectContaining({ id: 1 }) })]),
    );
    // 全部禁用 → disabled
    const disabledDetail = {
      ...detail,
      platforms: detail.platforms.map((gp: { platform: { status: string } }) => ({ ...gp, platform: { ...gp.platform, status: "disabled" } })),
    };
    rerender(<GroupDetailPage {...baseProps} detail={disabledDetail as never} />);
    expect(screen.getAllByRole("button").find((b) => b.textContent === "group.testAll")!.hasAttribute("disabled")).toBe(true);
  });

  it("ModelTestPanel onResult(true/false) → setTestResults；onClose → setTestingPlatform(null)", () => {
    const setTestResults = vi.fn((f: (prev: Record<number, string>) => Record<number, string>) => f({}));
    const setTestingPlatform = vi.fn();
    render(<GroupDetailPage {...baseProps} cards={{ ...cards, testingPlatform: { id: 1 } as never, setTestingPlatform, setTestResults } as never} />);
    fireEvent.click(document.querySelector('[data-testid="mtp-close"]')!);
    expect(setTestingPlatform).toHaveBeenCalledWith(null);
    fireEvent.click(document.querySelector('[data-testid="mtp-ok"]')!);
    expect(setTestResults).toHaveBeenCalled();
    const updater = setTestResults.mock.calls[0][0] as (p: Record<number, string>) => Record<number, string>;
    expect(updater({})).toEqual({ 1: "ok" });
    fireEvent.click(document.querySelector('[data-testid="mtp-fail"]')!);
    const failUpdater = setTestResults.mock.calls[1][0] as (p: Record<number, string>) => Record<number, string>;
    expect(failUpdater({})).toEqual({ 1: "fail" });
  });

  it("daily 拉取失败 → 趋势卡空态", async () => {
    const { waitFor } = await import("../../test/render");
    vi.mocked(groupFlowApi.daily!).mockRejectedValue(new Error("net"));
    render(<GroupDetailPage {...baseProps} />);
    await waitFor(() => expect(document.querySelector('[data-testid="detail-trend"] [data-empty="yes"]')).toBeTruthy());
  });
});

describe("GroupDetailPage — 批次 12b：优先级 / 自动退出 / 失败兜底 / 编辑", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(groupFlowApi.daily!).mockResolvedValue([]);
  });

  it("成员优先级输入 commit → onSetLevelPriority(groupId, pid, v)", () => {
    render(<GroupDetailPage {...baseProps} />);
    const input = document.querySelector<HTMLInputElement>('[data-plat-id="1"] [data-testid="row-level"]')!;
    fireEvent.change(input, { target: { value: "9" } });
    fireEvent.blur(input);
    expect(baseProps.onSetLevelPriority).toHaveBeenCalledWith(1, 1, 9);
  });

  it("选中成员从组内全部消失 → 自动退出多选模式", () => {
    const emptyDetail = { ...detail, platforms: [] } as never;
    const { rerender } = render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-multi-select"]')!);
    fireEvent.click(document.querySelector('[data-testid="detail-batch-select-all"]')!);
    rerender(<GroupDetailPage {...baseProps} detail={emptyDetail} />);
    expect(document.querySelector('[data-testid="detail-batchbar"]')).toBeNull();
  });

  it("errorStatus 拉取失败 → 动态分类选项不出（catch 兜底空数组）", async () => {
    const { waitFor } = await import("../../test/render");
    vi.mocked(platformApi.errorStatus!).mockRejectedValue(new Error("net"));
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(document.querySelector('[data-testid="detail-multi-select"]')!);
    fireEvent.focus(document.querySelector('[data-testid="detail-batchbar"] [data-testid="mock-select"]')!);
    await waitFor(() => expect(platformApi.errorStatus).toHaveBeenCalled());
    expect(document.querySelector('[data-testid="group-batch-status-opt-c:rate_limit"]')).toBeNull();
    // 静态启用状态选项仍在
    expect(document.querySelector('[data-testid="group-batch-status-opt-s:enabled"]')).toBeTruthy();
  });

  it("Edit 按钮 → onEditGroup(detail)", () => {
    render(<GroupDetailPage {...baseProps} />);
    fireEvent.click(screen.getAllByRole("button").find((b) => b.textContent === "action.edit")!);
    expect(baseProps.onEditGroup).toHaveBeenCalledWith(detail);
  });
});
