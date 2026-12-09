// ClientUsage 页就近测试：渲染真组件，mock api，断言走 data-testid / data-state。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  consentGet: vi.fn(),
  consentSet: vi.fn(),
  status: vi.fn(),
  summary: vi.fn(),
  trend: vi.fn(),
  byModel: vi.fn(),
  sessions: vi.fn(),
  refresh: vi.fn(),
}));
vi.mock("../services/api/clientUsage", () => ({ clientUsageApi: api }));

// Radix Select 换原生 select 桩（照 editors/_shared.test.tsx idiom），驱动 onValueChange。
vi.mock("../components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: import("react").ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: import("react").ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children: import("react").ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

import { ClientUsage } from "./ClientUsage";

const DAY = 86400000;
const NOW = Date.now();

const consent = (asked: boolean, enabled: Record<string, boolean> = {}) => ({
  asked,
  enabled,
});

const statusPayload = (asked: boolean, enabled: Record<string, boolean> = {}) => ({
  consent: consent(asked, enabled),
  import: {
    running: false, clientCode: "", startedAtMs: 0, filesTotal: 0, filesDone: 0,
    callsImported: 0, parseErrors: 0, finishedAtMs: 0, error: "",
  },
  persistedParseErrors: 0,
  perClient: {} as Record<string, { finishedAtMs: number; callsImported: number }>,
});

const dataPayload = (calls: number) => ({
  summary: {
    calls,
    unpricedCalls: calls > 0 ? 1 : 0,
    inputTokens: calls * 100,
    outputTokens: calls * 20,
    cacheReadTokens: 0,
    cacheWriteTokens: 0,
    reasoningTokens: 0,
    cost: calls > 0 ? 1.5 : 0,
  },
  trend: calls > 0
    ? [{ dayMs: NOW - DAY, calls, inputTokens: 100, outputTokens: 20, cost: 1.5, unpricedCalls: 0 }]
    : [],
  byModel: calls > 0
    ? [
        { model: "claude-opus-4-6", calls, inputTokens: 100, outputTokens: 20, cacheReadTokens: 1234, cacheWriteTokens: 56, cost: 1.5, unpricedCalls: 0 },
        { model: "unknown-model-x", calls: 2, inputTokens: 10, outputTokens: 5, cacheReadTokens: 0, cacheWriteTokens: 0, cost: 0, unpricedCalls: 2 },
      ]
    : [],
  sessions: calls > 0
    ? [
        { clientCode: "claude_code", sessionId: "s1", title: "演示会话", workdir: "/tmp/demo", firstCallMs: NOW - DAY, lastCallMs: NOW, calls, cost: 1.5, unpricedCalls: 0, inputTokens: 100, outputTokens: 20 },
        { clientCode: "codex", sessionId: "s2", title: "未定价会话", workdir: "", firstCallMs: NOW - DAY, lastCallMs: NOW - 3600_000, calls: 2, cost: 0, unpricedCalls: 2, inputTokens: 10, outputTokens: 5 },
        { clientCode: "codex", sessionId: "s3", title: "免费模型会话", workdir: "", firstCallMs: NOW - DAY, lastCallMs: NOW - 7200_000, calls: 1, cost: 0, unpricedCalls: 0, inputTokens: 10, outputTokens: 5 },
      ]
    : [],
});

beforeEach(() => {
  vi.clearAllMocks();
  api.consentSet.mockResolvedValue(undefined);
  api.refresh.mockResolvedValue({ running: false, clientCode: "", startedAtMs: 0, filesTotal: 0, filesDone: 0, callsImported: 0, parseErrors: 0, finishedAtMs: 0, error: "" });
});

describe("ClientUsage", () => {
  it("四家都未启用时只显示引导卡，按钮跳设置子页", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: false }));
    const onNavigate = vi.fn();
    render(<ClientUsage onNavigate={onNavigate} />);
    await waitFor(() => expect(screen.getByTestId("client-usage-guide")).toBeTruthy());
    expect(screen.queryByTestId("summary-card")).toBeNull();
    expect(screen.queryByTestId("client-switches")).toBeNull();
    expect(screen.queryByTestId("consent-card")).toBeNull();
    expect(api.summary).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("client-usage-guide-go"));
    expect(onNavigate).toHaveBeenCalledWith("settings/client_usage");
  });

  it("部分启用时授权块带开关 + 一行提示 + 跳转链接", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    const onNavigate = vi.fn();
    render(<ClientUsage onNavigate={onNavigate} />);
    await waitFor(() => expect(screen.getByTestId("client-usage-partial-hint")).toBeTruthy());
    expect(screen.getByTestId("client-usage-partial-hint").getAttribute("data-disabled")).toBe("codex,gemini_cli,opencode");
    expect(screen.queryByTestId("client-usage-guide")).toBeNull();
    expect(screen.getByTestId("client-switch-codex").getAttribute("data-state")).toBe("off");
    expect(screen.getByTestId("client-switch-claude_code").getAttribute("data-state")).toBe("on");
    fireEvent.click(screen.getByTestId("client-usage-partial-go"));
    expect(onNavigate).toHaveBeenCalledWith("settings/client_usage");
  });

  it("J1：授权卡每个客户端取 status.perClient 的上次导入时间与新增条数；无记录显示「—」", async () => {
    api.status.mockResolvedValue({
      ...statusPayload(true, { claude_code: true, codex: true }),
      perClient: { claude_code: { finishedAtMs: NOW - 3600_000, callsImported: 12 } },
    });
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("client-last-import-claude_code").getAttribute("data-calls")).toBe("12"));
    expect(screen.getByTestId("client-last-import-codex").getAttribute("data-calls")).toBe("");
    expect(screen.getByTestId("client-last-import-codex").textContent).toBe("—");
  });

  it("J2：按模型表「缓存读」列取 cacheReadTokens", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getAllByTestId("model-cache-read").length).toBe(2));
    expect(screen.getAllByTestId("model-cache-read").map((e) => e.getAttribute("data-value"))).toEqual(["1234", "0"]);
  });

  it("四家全启用时不显示部分启用提示", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true, codex: true, gemini_cli: true, opencode: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("data-loaded")).toBeTruthy());
    expect(screen.queryByTestId("client-usage-partial-hint")).toBeNull();
  });

  it("查不到官方价的花费列显示未定价标记", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("sessions-card")).toBeTruthy());
    // 会话表：s2 全未定价（unpricedCalls==calls）→ 唯一未定价标记；s3 免费模型（cost=0 已定价）→ 不带标记。
    const marks = screen.getAllByTestId("session-unpriced");
    expect(marks).toHaveLength(1);
    // 按模型表：cost=0 的模型显示未定价 + 计数。
    const mark = screen.getByTestId("unpriced-mark");
    expect(mark.textContent).toContain("2");
  });

  it("混合会话显示金额与未定价计数", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    // s1 改成混合：2 次调用 1 次未定价 → 金额 + ×1 小标。
    api.sessions.mockResolvedValue([
      { ...d.sessions[0], calls: 2, cost: 1.5, unpricedCalls: 1 },
    ]);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("sessions-card")).toBeTruthy());
    const mixed = screen.getByTestId("session-mixed-cost");
    expect(mixed.textContent).toContain("1.50");
    expect(mixed.textContent).toContain("×1");
  });

  it("所选时间范围无数据时显示空态", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(0);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    // 等「数据已加载」标记：避免 waitFor 命中 summary=null 的首帧瞬时空态。
    await waitFor(() => expect(screen.getByTestId("data-loaded")).toBeTruthy());
    expect(screen.getByTestId("summary-empty")).toBeTruthy();
    expect(screen.queryByTestId("sessions-card")).toBeNull();
    expect(screen.queryByTestId("by-model-card")).toBeNull();
  });
});

// ── 批次 13 补测：时间范围 / 局部失败 / 刷新 / 导入轮询 / status 失败 ──

describe("ClientUsage — 时间范围", () => {
  async function renderEnabled() {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("data-loaded")).toBeTruthy());
    return d;
  }

  it("preset 切 today：loadData 以今日 00:00 为起点重拉", async () => {
    await renderEnabled();
    const before = api.summary.mock.calls.length;
    fireEvent.click(screen.getByTestId("range-today"));
    await waitFor(() => expect(api.summary.mock.calls.length).toBe(before + 1));
    const [fromMs, toMs] = api.summary.mock.calls.at(-1)!;
    const midnight = new Date();
    midnight.setHours(0, 0, 0, 0);
    expect(fromMs).toBe(midnight.getTime());
    expect(toMs).toBeGreaterThan(midnight.getTime());
  });

  it("preset 切 custom：起止日期输入驱动 loadData 边界", async () => {
    await renderEnabled();
    const before = api.summary.mock.calls.length;
    fireEvent.click(screen.getByTestId("range-custom"));
    fireEvent.change(screen.getByTestId("range-from"), { target: { value: "2026-01-01" } });
    fireEvent.change(screen.getByTestId("range-to"), { target: { value: "2026-01-31" } });
    // from/to 各触发一次重拉，等最后一次落在完整边界上
    const want = [new Date("2026-01-01T00:00:00").getTime(), new Date("2026-01-31T23:59:59.999").getTime()];
    await waitFor(() => expect(api.summary.mock.calls.at(-1)).toEqual(want));
    expect(before).toBeLessThan(api.summary.mock.calls.length);
    const [fromMs, toMs] = api.summary.mock.calls.at(-1)!;
    expect(fromMs).toBe(new Date("2026-01-01T00:00:00").getTime());
    expect(toMs).toBe(new Date("2026-01-31T23:59:59.999").getTime());
  });
});

describe("ClientUsage — 读取授权开关", () => {
  it("点开关写回整份 consent（其余客户端状态保留）并重读状态", async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("data-loaded")).toBeTruthy());
    const before = api.status.mock.calls.length;
    fireEvent.click(screen.getByTestId("client-switch-toggle-codex"));
    await waitFor(() => expect(api.consentSet).toHaveBeenCalledWith({ asked: true, enabled: { claude_code: true, codex: true } }));
    await waitFor(() => expect(api.status.mock.calls.length).toBe(before + 1));
  });
});

describe("ClientUsage — 失败分支", () => {
  const enableAndRender = async () => {
    api.status.mockResolvedValue(statusPayload(true, { claude_code: true }));
    const d = dataPayload(5);
    api.summary.mockResolvedValue(d.summary);
    api.trend.mockResolvedValue(d.trend);
    api.byModel.mockResolvedValue(d.byModel);
    api.sessions.mockResolvedValue(d.sessions);
    render(<ClientUsage />);
    await waitFor(() => expect(screen.getByTestId("data-loaded")).toBeTruthy());
    return d;
  };

  it("status RPC 失败 → 页级错误提示", async () => {
    api.status.mockRejectedValue("status-down");
    render(<ClientUsage />);
    expect(await screen.findByTestId("page-error")).toBeTruthy();
  });

  it("summary 失败 → data-error；trend/byModel/sessions 失败 → 空数据兜底不炸", async () => {
    await enableAndRender();
    api.summary.mockRejectedValue("sum-down");
    api.trend.mockRejectedValue("trend-down");
    api.byModel.mockRejectedValue("model-down");
    api.sessions.mockRejectedValue("sess-down");
    // 切范围触发重拉
    fireEvent.click(screen.getByTestId("range-today"));
    expect(await screen.findByTestId("data-error")).toHaveTextContent("sum-down");
    // summary 失败 → sum=null，旧 summary 保留（calls>0 非空态）；trend 兜底为空数组
    expect(screen.getByTestId("trend-calls")).toBeTruthy();
    expect(screen.getByTestId("by-model-card")).toBeTruthy();
  });

  it("刷新成功回写导入状态；刷新失败显错误", async () => {
    await enableAndRender();
    api.refresh.mockResolvedValueOnce({ running: false, clientCode: "", startedAtMs: 0, filesTotal: 0, filesDone: 0, callsImported: 7, parseErrors: 0, finishedAtMs: 0, error: "" });
    fireEvent.click(screen.getByTestId("client-usage-refresh"));
    expect(await screen.findByTestId("import-done")).toHaveTextContent("clientUsage.importDone"); // 空 resources 回退 key
    api.refresh.mockRejectedValueOnce("refresh-down");
    fireEvent.click(screen.getByTestId("client-usage-refresh"));
    expect(await screen.findByTestId("page-error")).toHaveTextContent("refresh-down");
  });

  it("导入进行中：进度条渲染且 1.5s 后轮询 status", async () => {
    api.status.mockResolvedValue({
      ...statusPayload(true, { claude_code: true }),
      import: { running: true, clientCode: "claude_code", startedAtMs: 0, filesTotal: 9, filesDone: 3, callsImported: 0, parseErrors: 0, finishedAtMs: 0, error: "" },
    });
    api.summary.mockResolvedValue(dataPayload(0).summary);
    api.trend.mockResolvedValue([]);
    api.byModel.mockResolvedValue([]);
    api.sessions.mockResolvedValue([]);
    render(<ClientUsage />);
    expect(await screen.findByTestId("import-progress")).toHaveTextContent("clientUsage.importing"); // 空 resources 回退 key
    const callsAfterMount = api.status.mock.calls.length;
    await waitFor(() => expect(api.status.mock.calls.length).toBe(callsAfterMount + 1), { timeout: 3000 });
  });
});
