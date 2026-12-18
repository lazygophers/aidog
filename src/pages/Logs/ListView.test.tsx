// ListView 就近测试（覆盖率批次 12）：header 按钮组（刷新 / 清理过期 / 清空）、筛选条
// 各输入与会话 chip、表格行 / 分页 / 加载与空态、清空确认 AlertDialog。filters / list
// 手工构造（useLogsFilters / useLogsList 形状）；协议搜索词 mock。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import type { ProxyLogSummary } from "../../services/api";

vi.mock("../../domains/platforms/defaults", () => ({
  getProtocolSearchTermsMap: vi.fn(async () => ({ glm_coding: ["zhipu", "zp"] })),
}));

import { ListView } from "./ListView";

const t = ((k: string) => k) as never;

const log = {
  id: "log-1",
  created_at: 1730000000000,
  group_key: "gk",
  platform_id: 7,
  retry_count: 1,
  source_protocol: "anthropic",
  model: "m1",
  actual_model: "m2",
  is_stream: true,
  blocked_reason: "rate_limit",
  blocked_by: "router",
  user_agent: "UA/1",
  status_code: 502,
  duration_ms: 88,
  input_tokens: 10,
  output_tokens: 20,
} as never as ProxyLogSummary;

function mkFilters(over: Record<string, unknown> = {}) {
  return {
    t,
    platforms: [{ id: 7, name: "GLM", platform_type: "glm_coding" }],
    groups: [{ group: { group_key: "gk", name: "main" } }],
    filterPlatform: "", filterGroup: "", filterStatus: "", filterTime: "",
    filterModel: "", filterActualModel: "", filterPath: "", filterObserved: "",
    filterType: "", filterSession: "", filterPromptId: "", filterSessionId: "",
    filterClients: [], setFilterClients: vi.fn(), clientCodes: [],
    setFilterPlatform: vi.fn(), setFilterGroup: vi.fn(), setFilterStatus: vi.fn(), setFilterTime: vi.fn(),
    setFilterModel: vi.fn(), setFilterActualModel: vi.fn(), setFilterPath: vi.fn(),
    setFilterObserved: vi.fn(), setFilterType: vi.fn(), setFilterSession: vi.fn(),
    setFilterPromptId: vi.fn(), setFilterSessionId: vi.fn(),
    modelOptions: ["m1", "m9"], actualModelOptions: ["m2"],
    hasFilter: false, clearFilter: vi.fn(),
    platformMap: new Map([[7, "GLM"]]),
    groupName: vi.fn((k: string) => (k === "gk" ? "main" : k)),
    ...over,
  } as never;
}

function mkList(over: Record<string, unknown> = {}) {
  return {
    logs: [log], hasMore: true, offset: 0, pageSize: 20, loading: false,
    load: vi.fn(), setOffset: vi.fn(), setPageSize: vi.fn(),
    handleClear: vi.fn(), handleCleanupExpired: vi.fn(),
    showClearConfirm: false, setShowClearConfirm: vi.fn(), cleanupMessage: "",
    ...over,
  } as never;
}

beforeEach(() => vi.clearAllMocks());

// Radix 菜单在 jsdom 里靠键盘事件打开
const openMenu = () => fireEvent.keyDown(screen.getByTestId("logs-more"), { key: "Enter" });

describe("ListView — header", () => {
  it("空日志：空态文案 + 隐藏清理/清空按钮", () => {
    render(<ListView filters={mkFilters()} list={mkList({ logs: [] })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getAllByText("logs.empty").length).toBeGreaterThanOrEqual(1);
    expect(screen.queryByText("logs.cleanupExpired")).toBeNull();
    expect(screen.queryByText("logs.clear")).toBeNull();
  });

  it("清理过期（破坏性）不与刷新同权重：页头无独立按钮，收进「…」菜单，且需确认才执行", async () => {
    const list = mkList();
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.queryByTestId("logs-cleanup-btn")).toBeNull();
    openMenu();
    fireEvent.click(screen.getByTestId("logs-cleanup-expired"));
    await waitFor(() => expect(screen.queryByTestId("logs-cleanup-confirm")).not.toBeNull());
    expect(list.handleCleanupExpired).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("logs-cleanup-confirm"));
    expect(list.handleCleanupExpired).toHaveBeenCalledTimes(1);
  });

  it("清理过期确认弹窗取消：不执行", async () => {
    const list = mkList();
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} copyRow={vi.fn()} />);
    openMenu();
    fireEvent.click(screen.getByTestId("logs-cleanup-expired"));
    fireEvent.click(await screen.findByTestId("logs-cleanup-cancel"));
    expect(list.handleCleanupExpired).not.toHaveBeenCalled();
  });

  it("刷新 / 清理过期 / 清空（打开确认弹窗）", async () => {
    const list = mkList();
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} copyRow={vi.fn()} />);
    fireEvent.click(screen.getByTestId("logs-refresh"));
    expect(list.load).toHaveBeenCalled();
    // 「清空全部」收进页头「…」菜单；onSelect 延后一拍再打开确认弹窗（先例 GroupListItem）
    openMenu();
    fireEvent.click(screen.getByTestId("logs-clear-all"));
    await waitFor(() => expect(list.setShowClearConfirm).toHaveBeenCalledWith(true));
  });

  it("cleanupMessage 上屏", () => {
    render(<ListView filters={mkFilters()} list={mkList({ cleanupMessage: "done 3 rows" })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getByText("done 3 rows")).toBeTruthy();
  });
});

describe("ListView — 筛选条", () => {
  it("path / prompt-id / session-id 输入写回；会话 chip 可移除；有筛选时清除按钮", async () => {
    const filters = mkFilters({ filterSession: "sess-9", hasFilter: true });
    render(<ListView filters={filters} list={mkList()} openDetail={vi.fn()} copyRow={vi.fn()} />);
    // 路径 / 提示词 ID / 会话 ID 都是低频项，收在「更多筛选」弹窗里
    fireEvent.click(screen.getByTestId("logs-more-filters-btn"));
    fireEvent.change(await screen.findByTestId("log-filter-path"), { target: { value: "/v1/x" } });
    expect(filters.setFilterPath).toHaveBeenCalledWith("/v1/x");
    fireEvent.change(await screen.findByTestId("log-filter-prompt-id"), { target: { value: "pid" } });
    expect(filters.setFilterPromptId).toHaveBeenCalledWith("pid");
    fireEvent.change(screen.getByTestId("log-filter-session-id"), { target: { value: "sid" } });
    expect(filters.setFilterSessionId).toHaveBeenCalledWith("sid");
    fireEvent.click(screen.getByTestId("logs-chip-session"));
    expect(filters.setFilterSession).toHaveBeenCalledWith("");
    fireEvent.click(screen.getByTestId("logs-clear-chip"));
    expect(filters.clearFilter).toHaveBeenCalled();
  });

  it("协议搜索词加载后供平台下拉使用（不抛错即过）", async () => {
    render(<ListView filters={mkFilters()} list={mkList()} openDetail={vi.fn()} copyRow={vi.fn()} />);
    await waitFor(() => expect(screen.getByText("stats.allPlatforms")).toBeTruthy());
    expect(screen.getAllByText("logs.colModel").length).toBeGreaterThan(0);
  });
});

describe("ListView — 筛选栏收纳（F7）", () => {
  it("栏内只留常用筛选；低频项（路径 / 模型 / 会话 ID / 客户端）在「更多筛选」弹窗里", async () => {
    render(<ListView filters={mkFilters()} list={mkList()} openDetail={vi.fn()} copyRow={vi.fn()} />);
    const bar = screen.getByTestId("logs-filters");
    for (const id of ["log-filter-path", "log-filter-model", "log-filter-session-id", "log-filter-client"]) {
      expect(bar.querySelector(`[data-testid="${id}"]`)).toBeNull();
    }
    fireEvent.click(screen.getByTestId("logs-more-filters-btn"));
    const dlg = await screen.findByTestId("logs-more-dialog");
    for (const id of ["log-filter-path", "log-filter-model", "log-filter-session-id", "log-filter-client"]) {
      expect(dlg.querySelector(`[data-testid="${id}"]`)).not.toBeNull();
    }
  });

  it("低频筛选生效时按钮显示生效数；无生效时不显示", () => {
    const { unmount } = render(<ListView filters={mkFilters()} list={mkList()} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.queryByTestId("logs-more-filters-count")).toBeNull();
    unmount();
    render(<ListView filters={mkFilters({ filterPath: "/v1", filterModel: "m1", filterType: "tunnel", filterClients: ["codex"] })} list={mkList()} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getByTestId("logs-more-filters-count").textContent).toBe("4");
  });
});

describe("ListView — 新行滑入（B4-6）", () => {
  it("enteringIds 里的行带 data-state=entering，其余行没有", () => {
    const other = { ...log, id: "log-2" } as ProxyLogSummary;
    render(<ListView filters={mkFilters()} list={mkList({ logs: [log, other], enteringIds: new Set(["log-1"]) })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    const rows = screen.getAllByTestId("log-row");
    expect(rows[0].getAttribute("data-state")).toBe("entering");
    expect(rows[1].getAttribute("data-state")).toBeNull();
  });
});

describe("ListView — 表格 / 分页 / 弹窗", () => {
  it("行渲染：blocked 徽标 + 流式标记 + 重试标记；点击行 → openDetail", () => {
    const openDetail = vi.fn();
    render(<ListView filters={mkFilters()} list={mkList()} openDetail={openDetail} />);
    const row = screen.getByText("m1").closest("tr")!;
    expect(row.textContent).toContain("logs.blockedRateLimit");
    expect(row.textContent).toContain("logs.attemptsN");
    fireEvent.click(row);
    expect(openDetail).toHaveBeenCalledWith("log-1", expect.any(HTMLElement));
    expect(screen.getByTestId("log-row-actual-model").textContent).toBe("m2");
    expect(screen.getByTestId("log-row-model").textContent).toBe("m1");
  });

  it.each([
    { actual_model: "m1", blocked_reason: "", displayed: "m1", requested: undefined },
    { actual_model: "", blocked_reason: "", displayed: "-", requested: "m1" },
    { actual_model: "", blocked_reason: "rate_limit", displayed: "logs.notForwarded", requested: "m1" },
  ])("展示上游模型 $displayed", ({ actual_model, blocked_reason, displayed, requested }) => {
    const list = mkList({ logs: [{ ...log, actual_model, blocked_reason }] });
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} />);
    expect(screen.getByTestId("log-row-actual-model").textContent).toBe(displayed);
    expect(screen.queryByTestId("log-row-model")?.textContent).toBe(requested);
  });

  it("Token 列分别展示输入、输出、缓存读和两档缓存写", () => {
    const list = mkList({ logs: [{ ...log, cache_tokens: 30, cache_write_tokens: 40, cache_write_1h_tokens: 50 }] });
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} />);
    expect(screen.getByTestId("log-row-input-tokens").textContent).toContain("10");
    expect(screen.getByTestId("log-row-output-tokens").textContent).toContain("20");
    expect(screen.getByTestId("log-row-cache-tokens").textContent).toContain("30");
    expect(screen.getByTestId("log-row-cache-write-tokens").textContent).toContain("40");
    expect(screen.getByTestId("log-row-long-cache-write-tokens").textContent).toContain("50");
  });

  it("分页：下一页 → setOffset(pageSize)", () => {
    const list = mkList({ offset: 20, pageSize: 20 });
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} copyRow={vi.fn()} />);
    fireEvent.click(screen.getByTestId("logs-next"));
    expect(list.setOffset).toHaveBeenCalledWith(40);
    fireEvent.click(screen.getByTestId("logs-prev"));
    expect(list.setOffset).toHaveBeenCalledWith(0);
  });

  it("loading 态：不渲染表格", () => {
    render(<ListView filters={mkFilters()} list={mkList({ loading: true })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getByText("status.loading")).toBeTruthy();
    expect(screen.queryByText("m1")).toBeNull();
  });

  it("清空确认弹窗：确认走 handleClear", () => {
    const list = mkList({ showClearConfirm: true });
    render(<ListView filters={mkFilters()} list={list} openDetail={vi.fn()} copyRow={vi.fn()} />);
    fireEvent.click(screen.getAllByText("logs.clear").at(-1)!);
    expect(list.handleClear).toHaveBeenCalled();
  });
});

describe("ListView — 页头状态计数（G2）", () => {
  it("counts 有值：总数 / 成功 / 失败取后端计数；null 显示「—」", () => {
    const { unmount } = render(<ListView filters={mkFilters()} list={mkList({ counts: { total: 1234, success: 1200, failed: 34 } })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getByTestId("logs-total").getAttribute("data-value")).toBe("1234");
    expect(screen.getByTestId("logs-count-ok").getAttribute("data-value")).toBe("1200");
    expect(screen.getByTestId("logs-count-err").getAttribute("data-value")).toBe("34");
    unmount();
    render(<ListView filters={mkFilters()} list={mkList({ counts: null })} openDetail={vi.fn()} copyRow={vi.fn()} />);
    expect(screen.getByTestId("logs-count-ok").getAttribute("data-value")).toBe("");
    expect(screen.getByTestId("logs-count-ok").textContent).toContain("—");
  });
});
