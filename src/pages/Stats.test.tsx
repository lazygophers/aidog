// Stats 维度排行表渲染测试：成功率列显示值 / 0 请求 / 点表头升降序。
// 选择器锚稳定 testid（dim-success-rate），不锚文案与 DOM 层级。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";
import { statsApi, sessionApi } from "../services/api";

const dim = (name: string, total_requests: number, success_count: number) => ({
  name, total_requests, success_count, input_tokens: 0, output_tokens: 0, cache_tokens: 0,
  cache_rate: 0, avg_duration_ms: 0, total_cost: 0,
});
const result = {
  overview: {
    total_requests: 15, success_rate: 93, total_input_tokens: 0, total_output_tokens: 0,
    total_cache_tokens: 0, cache_rate: 0, avg_duration_ms: 0, total_cost: 0,
  },
  buckets: [],
  // 默认按请求数降序：A(10) / C(5) / B(0)
  dimension_data: [dim("A", 10, 9), dim("B", 0, 0), dim("C", 5, 5)],
  available_models: [],
  series: [],
};
// 会话 tab（magpie 票 09）：一条有标题、一条空标题（显示「未命名会话」key）
const sessions = [
  { session_key: "s1", title: "帮我写个登录页", requests: 12, input_tokens: 100, output_tokens: 200, cache_tokens: 300, est_cost: 1.25, first_created_at: 0, last_created_at: 0, group_key: "teamA", client: "claude_code", session_id: "sid-1" },
  { session_key: "s2", title: "", requests: 3, input_tokens: 0, output_tokens: 0, cache_tokens: 0, est_cost: 0, first_created_at: 0, last_created_at: 0, group_key: "", client: "", session_id: "" },
];

// 统一 WS 通道 mock：捕获 sessions topic 的 onData，测试手动投递事件
const sessionsHandler = vi.fn();
vi.mock("../services/transport", async () => {
  const actual = await vi.importActual<typeof import("../services/transport")>("../services/transport");
  return {
    ...actual,
    subscribeTopic: vi.fn((_topic: string, onData: (ev: unknown) => void, onStatus?: (s: string) => void) => {
      sessionsHandler.mockImplementation(onData);
      onStatus?.("open");
      return () => {};
    }),
  };
});

vi.mock("../services/api", async () => {
  const actual = await vi.importActual<typeof import("../services/api")>("../services/api");
  return {
    ...actual,
    statsApi: { ...actual.statsApi, query: vi.fn(async () => result), sessionStats: vi.fn(async () => sessions) },
    sessionApi: { openTerminal: vi.fn(async () => {}) },
    groupDetailApi: { ...actual.groupDetailApi, list: vi.fn(async () => []) },
    platformApi: { ...actual.platformApi, list: vi.fn(async () => []) },
    onProxyLogUpdated: vi.fn(() => () => {}),
  };
});
// 协议搜索词挂载拉取走 defaults docPromise（tauri IPC，jsdom 不可用）→ 空表 mock。
vi.mock("../domains/platforms/defaults", async () => {
  const actual = await vi.importActual<typeof import("../domains/platforms/defaults")>("../domains/platforms/defaults");
  return { ...actual, getProtocolSearchTermsMap: vi.fn(async () => ({})) };
});

import { Stats } from "./Stats";

const rateTh = () => screen.getAllByText("stats.successRate").find((e) => e.closest("th"))!;
const rates = () => screen.getAllByTestId("dim-success-rate").map((c) => c.textContent);

describe("Stats 维度排行 — 成功率列", () => {
  it("显示 90.0% / 100.0%，0 请求行显示 0.0%", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    expect(rates()).toEqual(["90.0%", "100.0%", "0.0%"]);
  });

  it("点成功率表头：先降序再升序", async () => {
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(rateTh());
    expect(rates()).toEqual(["100.0%", "90.0%", "0.0%"]);
    fireEvent.click(rateTh());
    expect(rates()).toEqual(["0.0%", "90.0%", "100.0%"]);
  });
});

describe("Stats 会话 tab（magpie 票 09）", () => {
  it("渲染标题/请求/Token/花费，空标题显示未命名会话，行点击带 sessionKey 跳日志页", async () => {
    const onNavigate = vi.fn();
    render(<Stats onNavigate={onNavigate} />);
    // 主查询先落（tab 列表挂在 overview 分支内），再点会话 tab
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    const rows = await waitFor(() => screen.getAllByTestId("session-row"));
    expect(rows.length).toBe(2);
    const titles = screen.getAllByTestId("session-title").map((c) => c.textContent);
    expect(titles).toEqual(["帮我写个登录页", "stats.sessionUntitled"]);
    // Token 列 = input+output+cache 合计（100+200+300=600）
    expect(rows[0].textContent).toContain("600");
    expect(rows[0].textContent).toContain("$1.25");
    fireEvent.click(rows[0]);
    expect(onNavigate).toHaveBeenCalledWith("logs", { sessionKey: "s1" });
  });

  it("空列表显示诚实空态", async () => {
    (statsApi.sessionStats as ReturnType<typeof vi.fn>).mockResolvedValue([]);
    render(<Stats />);
    // 主查询先落（tab 列表挂在 overview 分支内），再点会话 tab
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    await waitFor(() => expect(screen.getByText("stats.sessionEmpty")).toBeTruthy());
  });

  it("行内显示分组 / 客户端徽标，双空显示占位", async () => {
    (statsApi.sessionStats as ReturnType<typeof vi.fn>).mockResolvedValue(sessions);
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    const rows = await waitFor(() => screen.getAllByTestId("session-row"));
    expect(rows[0].querySelector('[data-testid="session-badges"]')?.textContent).toContain("teamA");
    expect(rows[0].querySelector('[data-testid="session-badges"]')?.textContent).toContain("claude_code");
    expect(rows[1].querySelector('[data-testid="session-badges"]')?.textContent).toContain("—");
  });

  it("活跃会话 + WS open + 有事件 → 画实时速度流图；无事件不画（降级）", async () => {
    // s1 末条请求 1 分钟前 → 活跃（窗口 5 分钟）
    (statsApi.sessionStats as ReturnType<typeof vi.fn>).mockResolvedValue([
      { ...sessions[0], last_created_at: Date.now() - 60_000 },
    ]);
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    const row = await waitFor(() => screen.getByTestId("session-row"));
    expect(row.textContent).toContain("stats.sessionLive");
    // 无 WS 事件：不画流图（降级口径）
    expect(screen.queryByTestId("session-speed")).toBeNull();
    // 投递一条 sessions 事件 → 流图出现
    await waitFor(() => expect(sessionsHandler).toBeTruthy());
    sessionsHandler({ session_key: "s1", input_tokens: 100, output_tokens: 50, cache_tokens: 0, ts: Date.now() });
    await waitFor(() => expect(screen.getByTestId("session-speed")).toBeTruthy());
  });

  it("非活跃会话不画流图", async () => {
    // 默认 fixture last_created_at=0（1970）→ 非活跃
    (statsApi.sessionStats as ReturnType<typeof vi.fn>).mockResolvedValue(sessions);
    render(<Stats />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    await waitFor(() => expect(screen.getAllByTestId("session-row").length).toBe(2));
    sessionsHandler({ session_key: "s1", input_tokens: 100, output_tokens: 50, cache_tokens: 0, ts: Date.now() });
    expect(screen.queryByTestId("session-speed")).toBeNull();
  });

  it("session_id 非空出复制/继续按钮：复制写剪贴板、继续调命令，点击不冒泡跳日志", async () => {
    (statsApi.sessionStats as ReturnType<typeof vi.fn>).mockResolvedValue(sessions);
    const writeText = vi.fn(async () => {});
    Object.defineProperty(window.navigator, "clipboard", { value: { writeText }, configurable: true });
    const onNavigate = vi.fn();
    render(<Stats onNavigate={onNavigate} />);
    await waitFor(() => expect(screen.getAllByTestId("dim-success-rate").length).toBe(3));
    fireEvent.click(screen.getByRole("tab", { name: "stats.tabSessions" }));
    const copyBtn = await waitFor(() => screen.getByTestId("session-copy-resume"));
    fireEvent.click(copyBtn);
    await waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(`claude --resume 'sid-1' --settings "$HOME"/.aidog/'settings.teamA.json'`),
    );
    fireEvent.click(screen.getByTestId("session-resume-terminal"));
    await waitFor(() => expect(sessionApi.openTerminal).toHaveBeenCalledWith("sid-1", "teamA"));
    expect(onNavigate).not.toHaveBeenCalled();
    // s2 无 session_id：无按钮
    expect(screen.queryByTestId("session-copy-resume")).toBeTruthy(); // s1 的还在
    expect(screen.getAllByTestId("session-row")[1].querySelector('[data-testid="session-copy-resume"]')).toBeNull();
  });
});

describe("Stats 首字延迟与错误状态码分布（F1 / F2）", () => {
  const withTtft = {
    ...result,
    overview: { ...result.overview, total_requests: 100 },
    buckets: [
      { time_bucket: "2026-12-09T10:00:00", total_requests: 50, success_count: 40, error_count: 10, input_tokens: 0, output_tokens: 0, cache_tokens: 0, avg_duration_ms: 900, total_cost: 0, ttft_p50_ms: 420 },
      { time_bucket: "2026-12-09T11:00:00", total_requests: 50, success_count: 40, error_count: 10, input_tokens: 0, output_tokens: 0, cache_tokens: 0, avg_duration_ms: 950, total_cost: 0, ttft_p50_ms: null },
    ],
    ttft_p50_ms: 611.6, ttft_p95_ms: 2480.2,
    error_by_status: [{ code: 429, count: 12 }, { code: 502, count: 5 }, { code: 503, count: 1 }, { code: 499, count: 2 }, { code: 400, count: 3 }],
  };

  it("读数「平均首字」与右栏 P50 / P95 取 ttft_p50_ms / ttft_p95_ms；无样本显示「—」", async () => {
    (statsApi.query as ReturnType<typeof vi.fn>).mockImplementation(async () => withTtft);
    const { unmount } = render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-latency-p50-value").textContent).toBe("612"));
    expect(screen.getByTestId("stats-latency-p95-value").textContent).toBe("2,480");
    expect(screen.getByTestId("stats-ro-latency").textContent).toContain("612");
    unmount();
    (statsApi.query as ReturnType<typeof vi.fn>).mockImplementation(async () => ({ ...withTtft, ttft_p50_ms: null, ttft_p95_ms: null }));
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-latency-p50-value").textContent).toBe("—"));
    expect(screen.getByTestId("stats-latency-p95-value").textContent).toBe("—");
  });

  it("错误按状态码分布：429 / 5xx 合并 / 499 / 其它各自计数", async () => {
    (statsApi.query as ReturnType<typeof vi.fn>).mockImplementation(async () => withTtft);
    render(<Stats />);
    await waitFor(() => expect(screen.getByTestId("stats-err-429").getAttribute("data-count")).toBe("12"));
    expect(screen.getByTestId("stats-err-5xx").getAttribute("data-count")).toBe("6");
    expect(screen.getByTestId("stats-err-499").getAttribute("data-count")).toBe("2");
    expect(screen.getByTestId("stats-err-etc").getAttribute("data-count")).toBe("3");
    (statsApi.query as ReturnType<typeof vi.fn>).mockImplementation(async () => result);
  });
});
