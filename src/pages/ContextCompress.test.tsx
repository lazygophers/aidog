// ContextCompress 页就近测试：渲染真组件，mock api，断言走 data-testid / data-state。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({ status: vi.fn(), install: vi.fn(), setRtk: vi.fn(), setRtkClient: vi.fn(), setSqz: vi.fn(), stats: vi.fn(), statsCached: vi.fn(), contextModeSessions: vi.fn() }));
vi.mock("../services/api/contextCompress", () => ({ contextCompressApi: api }));

import { ContextCompress, DailyTooltip } from "./ContextCompress";

const STATUS = {
  rtk_version: "1.2.0",
  rtk_claude: true,
  rtk_codex: false,
  codex_present: true,
  sqz_version: "2.2.0",
  sqz_mcp_version: "2.2.0",
  sqz_enabled: false,
  sqz_missing: ["wrap:claude:octo"],
  sqz_claude: false,
  sqz_codex: true,
  context_mode_version: null as string | null,
};

const RTK_RESULT = { status: STATUS, claude_error: null, codex_error: null };

// 当地 ISO 日（YYYY-MM-DD），与组件的区间过滤同一口径。
const isoDay = (offset: number) => {
  const d = new Date();
  d.setDate(d.getDate() - offset);
  const y = d.getFullYear();
  const m = String(d.getMonth() + 1).padStart(2, "0");
  const day = String(d.getDate()).padStart(2, "0");
  return `${y}-${m}-${day}`;
};

const RTK_DAILY = [
  { date: isoDay(0), commands: 10, input_tokens: 1000, output_tokens: 600, saved_tokens: 400, savings_pct: 40 },
  { date: isoDay(5), commands: 20, input_tokens: 2000, output_tokens: 1200, saved_tokens: 800, savings_pct: 40 },
  { date: isoDay(20), commands: 30, input_tokens: 3000, output_tokens: 1800, saved_tokens: 1200, savings_pct: 40 },
  { date: isoDay(40), commands: 40, input_tokens: 4000, output_tokens: 2400, saved_tokens: 1600, savings_pct: 40 },
  { date: isoDay(100), commands: 50, input_tokens: 5000, output_tokens: 3000, saved_tokens: 2000, savings_pct: 40 },
];
const SQZ_DAILY = [
  { date: isoDay(0), saved_tokens: 300, used_tokens: 1000, compressions: 10 },
  { date: isoDay(50), saved_tokens: 700, used_tokens: 2000, compressions: 20 },
];
// rtk summary 保持与日和聚合一致（口径：sum(daily)）
const RTK_SUMMARY = {
  total_commands: 150,
  total_input: 15000,
  total_output: 9000,
  total_saved: 6000,
  avg_savings_pct: 40,
};

beforeEach(() => {
  vi.clearAllMocks();
  api.status.mockResolvedValue(STATUS);
  api.setRtk.mockResolvedValue(RTK_RESULT);
  api.setRtkClient.mockResolvedValue(RTK_RESULT);
  api.setSqz.mockResolvedValue({ ...STATUS, sqz_enabled: true, sqz_missing: [] });
  api.install.mockResolvedValue(STATUS);
  api.statsCached.mockResolvedValue(null);
  api.contextModeSessions.mockResolvedValue([
    { session_id: "session-a", reduction_pct: 50, tokens_saved: 1200, total_calls: 4 },
    { session_id: "session-b", reduction_pct: 75, tokens_saved: 2400, total_calls: 8 },
  ]);
  api.stats.mockResolvedValue({
    rtk: RTK_SUMMARY,
    sqz: { totalCompressions: 50, tokensIn: 2000, tokensOut: 1400, tokensSaved: 600, avgReduction: 30 },
    rtk_daily: RTK_DAILY,
    sqz_daily: SQZ_DAILY,
  });
});

async function openDetail() {
  fireEvent.keyDown(await screen.findByTestId("cc-more"), { key: "Enter" });
  fireEvent.click(await screen.findByTestId("cc-more-detail"));
  await screen.findByTestId("cc-detail-dialog");
}

async function openSqz() {
  const trigger = await screen.findByTestId("cc-tab-sqz");
  fireEvent.mouseDown(trigger, { button: 0 });
  fireEvent.click(trigger);
  return screen.findByTestId("cc-stats-sqz");
}

const sum = (rows: { saved_tokens: number }[]) => rows.reduce((a, r) => a + r.saved_tokens, 0);
const fmt = (n: number) => n.toLocaleString("en-US");

describe("ContextCompress", () => {
  it("shows rtk version and per-client switches", async () => {
    render(<ContextCompress />);
    await waitFor(() => expect(screen.getByTestId("rtk-version").getAttribute("data-version")).toBe("1.2.0"));
    // 按客户端：Claude Code 列 = rtk_claude，Codex 列 = rtk_codex
    expect(screen.getByTestId("rtk-toggle").getAttribute("data-state")).toBe("checked");
    expect(screen.getByTestId("rtk-toggle-codex").getAttribute("data-state")).toBe("unchecked");
    // 两侧状态照实分行显示
    expect(screen.getByTestId("rtk-side-claude-code").textContent).toContain("plugins.enabled");
    expect(screen.getByTestId("rtk-side-codex").textContent).toContain("plugins.disabled");
    expect(screen.queryByTestId("rtk-install")).toBeNull();
  });

  it("per-client toggles call setRtkClient for their own side only", async () => {
    render(<ContextCompress />);
    await waitFor(() => expect(screen.getByTestId("rtk-version").getAttribute("data-version")).toBe("1.2.0"));
    fireEvent.click(screen.getByTestId("rtk-toggle"));
    await waitFor(() => expect(api.setRtkClient).toHaveBeenCalledWith("claude_code", false));
    fireEvent.click(screen.getByTestId("rtk-toggle-codex"));
    await waitFor(() => expect(api.setRtkClient).toHaveBeenCalledWith("codex", true));
    expect(api.setRtk).not.toHaveBeenCalled();
  });

  it("sqz 按客户端只显示状态；context-mode 行显示版本与安装入口", async () => {
    render(<ContextCompress />);
    await waitFor(() => expect(screen.getByTestId("sqz-side-codex").getAttribute("data-state")).toBe("on"));
    expect(screen.getByTestId("sqz-side-claude").getAttribute("data-state")).toBe("off");
    await waitFor(() => expect(screen.getByTestId("ctxmode-version").getAttribute("data-state")).toBe("missing"));
    fireEvent.click(screen.getByTestId("ctxmode-install"));
    await waitFor(() => expect(api.install).toHaveBeenCalledWith("context-mode"));
  });

  it("context-mode 已安装显示版本且无安装按钮", async () => {
    api.status.mockResolvedValue({ ...STATUS, context_mode_version: "1.0.162" });
    render(<ContextCompress />);
    await waitFor(() => expect(screen.getByTestId("ctxmode-version").getAttribute("data-version")).toBe("1.0.162"));
    expect(screen.queryByTestId("ctxmode-install")).toBeNull();
  });

  it("reports a per-side error without hiding the other side", async () => {
    api.setRtkClient.mockResolvedValue({
      status: STATUS,
      claude_error: null,
      codex_error: "codex init failed",
    });
    render(<ContextCompress />);
    fireEvent.click(await screen.findByTestId("rtk-toggle"));
    expect((await screen.findByTestId("rtk-error-codex")).textContent).toContain("codex init failed");
    expect(screen.queryByTestId("rtk-error-claude-code")).toBeNull();
    expect(screen.getByTestId("rtk-side-claude-code").textContent).toContain("plugins.enabled");
  });

  it("offers install when rtk is missing", async () => {
    api.status.mockResolvedValue({ ...STATUS, rtk_version: null, rtk_claude: false });
    render(<ContextCompress />);
    fireEvent.click(await screen.findByTestId("rtk-install"));
    await waitFor(() => expect(api.install).toHaveBeenCalledWith("rtk"));
  });

  it("sqz switch reads off with missing items and enables via setSqz", async () => {
    render(<ContextCompress />);
    const toggle = await screen.findByTestId("sqz-toggle");
    await waitFor(() => expect(toggle.getAttribute("data-state")).toBe("unchecked"));
    expect(screen.getByTestId("sqz-missing").textContent).toContain("wrap:claude:octo");
    fireEvent.click(toggle);
    await waitFor(() => expect(api.setSqz).toHaveBeenCalledWith(true));
    await waitFor(() => expect(screen.getByTestId("sqz-toggle").getAttribute("data-state")).toBe("checked"));
    expect(screen.queryByTestId("sqz-missing")).toBeNull();
  });

  it("offers sqz install when sqz-mcp is missing", async () => {
    api.status.mockResolvedValue({ ...STATUS, sqz_mcp_version: null });
    render(<ContextCompress />);
    fireEvent.click(await screen.findByTestId("sqz-install"));
    await waitFor(() => expect(api.install).toHaveBeenCalledWith("sqz"));
  });

  it("stats live in their own tab: rtk visible by default, sqz after switching", async () => {
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stats-rtk")).toBeTruthy());
    expect(screen.queryByTestId("cc-stats-sqz")).toBeNull();
    await openSqz();
    expect(await screen.findByTestId("cc-stats-sqz")).toBeTruthy();
    expect(screen.queryByTestId("cc-stats-rtk")).toBeNull();
  });

  it("rtk tiles default to 30-day range and match the daily sums", async () => {
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stat-rtk-saved").textContent).toBe(fmt(2400)));
    const in30 = RTK_DAILY.slice(0, 3);
    expect(screen.getByTestId("cc-stat-rtk-pct").textContent).toBe("40.0%");
    expect(screen.getByTestId("cc-stat-rtk-count").textContent).toBe("60");
    expect(screen.getByTestId("cc-stat-rtk-in").textContent).toBe(fmt(6000));
    expect(screen.getByTestId("cc-stat-rtk-out").textContent).toBe(fmt(3600));
    expect(in30.length).toBe(3);
  });

  it("rtk chart: used + compressed bars per day with a ratio line; range selector 90/all widens it", async () => {
    const { container } = render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-chart-rtk")).toBeTruthy());
    const bars = () => document.body.querySelectorAll('[data-testid="cc-chart-rtk"] .recharts-bar-rectangle').length;
    // 每天两根柱（已使用 / 已压缩）
    await waitFor(() => expect(bars()).toBe(6));
    expect(document.body.querySelector('[data-testid="cc-chart-rtk"] .recharts-line')).toBeTruthy();
    const legend = screen.getByTestId("cc-legend-rtk");
    expect(legend.textContent).toContain("contextCompress.statsColUsed");
    expect(legend.textContent).toContain("contextCompress.statsColCompressed");
    expect(legend.textContent).toContain("contextCompress.statsColRatio");
    fireEvent.click(screen.getByTestId("cc-range-90"));
    await waitFor(() => expect(bars()).toBe(8));
    expect(screen.getByTestId("cc-stat-rtk-saved").textContent).toBe(fmt(4000));
    fireEvent.click(screen.getByTestId("cc-range-all"));
    await waitFor(() => expect(bars()).toBe(10));
    expect(screen.getByTestId("cc-stat-rtk-saved").textContent).toBe(fmt(6000));
  });

  it("daily tooltip shows date, used, compressed and ratio", () => {
    render(<DailyTooltip active label="2026-11-18" payload={[{ payload: { used: 1000, compressed: 400, pct: 40 } }]} />);
    expect(screen.getByTestId("cc-tip").textContent).toContain("2026-11-18");
    expect(screen.getByTestId("cc-tip-used").textContent).toContain(fmt(1000));
    expect(screen.getByTestId("cc-tip-compressed").textContent).toContain(fmt(400));
    expect(screen.getByTestId("cc-tip-ratio").textContent).toContain("40.0%");
  });

  it("daily tooltip ratio falls back to em-dash when the day has no input; sqz shows compressed only", () => {
    const { unmount } = render(<DailyTooltip active label="d" payload={[{ payload: { used: 0, compressed: 0, pct: 0 } }]} />);
    expect(screen.getByTestId("cc-tip-ratio").textContent).toContain("—");
    unmount();
    render(<DailyTooltip active label="d" payload={[{ payload: { compressed: 300 } }]} />);
    expect(screen.getByTestId("cc-tip-compressed").textContent).toContain(fmt(300));
    expect(screen.queryByTestId("cc-tip-used")).toBeNull();
    expect(screen.queryByTestId("cc-tip-ratio")).toBeNull();
  });

  it("rtk range pct is the weighted rate over the selected range", async () => {
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stat-rtk-saved")).toBeTruthy());
    fireEvent.click(screen.getByTestId("cc-range-90"));
    // 90 天：saved 4000 / input 10000 → 40.0%
    await waitFor(() => expect(screen.getByTestId("cc-stat-rtk-pct").textContent).toBe("40.0%"));
  });

  it("sqz tiles from compression_log are range-scoped like rtk, without the aggregate note", async () => {
    render(<ContextCompress />);
    await openDetail();
    await openSqz();
    // 30 天：仅 day0 → used 1000 / saved 300 / 10 次
    await waitFor(() => expect(screen.getByTestId("cc-stat-sqz-saved").textContent).toBe(fmt(300)));
    expect(screen.getByTestId("cc-stat-sqz-pct").textContent).toBe("30.0%");
    expect(screen.getByTestId("cc-stat-sqz-count").textContent).toBe("10");
    expect(screen.getByTestId("cc-stat-sqz-in").textContent).toBe(fmt(1000));
    expect(screen.getByTestId("cc-stat-sqz-out").textContent).toBe(fmt(700));
    expect(screen.queryByTestId("cc-sqz-rate-note")).toBeNull();
    fireEvent.click(screen.getByTestId("cc-range-all"));
    // 全部：used 3000 / saved 1000 → 33.3%
    await waitFor(() => expect(screen.getByTestId("cc-stat-sqz-saved").textContent).toBe(fmt(1000)));
    expect(screen.getByTestId("cc-stat-sqz-pct").textContent).toBe("33.3%");
    expect(screen.getByTestId("cc-stat-sqz-count").textContent).toBe("30");
    expect(screen.getByTestId("cc-stat-sqz-in").textContent).toBe(fmt(3000));
    expect(screen.getByTestId("cc-stat-sqz-out").textContent).toBe(fmt(2000));
  });

  it("sqz chart matches rtk: used + compressed bars with a ratio line", async () => {
    const { container } = render(<ContextCompress />);
    await openDetail();
    await openSqz();
    await waitFor(() => expect(document.body.querySelectorAll('[data-testid="cc-chart-sqz"] .recharts-bar-rectangle').length).toBe(2));
    expect(document.body.querySelector('[data-testid="cc-chart-sqz"] .recharts-line')).toBeTruthy();
    const legend = screen.getByTestId("cc-legend-sqz");
    expect(legend.textContent).toContain("contextCompress.statsColUsed");
    expect(legend.textContent).toContain("contextCompress.statsColCompressed");
    expect(legend.textContent).toContain("contextCompress.statsColRatio");
  });

  it("sqz fallback (gain text, no used): compressed bars only and aggregate tiles", async () => {
    api.stats.mockResolvedValue({
      rtk: RTK_SUMMARY,
      sqz: { totalCompressions: 50, tokensIn: 2000, tokensOut: 1400, tokensSaved: 600, avgReduction: 30 },
      rtk_daily: RTK_DAILY,
      sqz_daily: SQZ_DAILY.map(r => ({ ...r, used_tokens: null, compressions: null })),
    });
    const { container } = render(<ContextCompress />);
    await openDetail();
    await openSqz();
    await waitFor(() => expect(document.body.querySelectorAll('[data-testid="cc-chart-sqz"] .recharts-bar-rectangle').length).toBe(1));
    expect(document.body.querySelector('[data-testid="cc-chart-sqz"] .recharts-line')).toBeNull();
    expect(screen.getByTestId("cc-legend-sqz").textContent).not.toContain("contextCompress.statsColUsed");
    expect(screen.getByTestId("cc-stat-sqz-saved").textContent).toBe(fmt(300));
    expect(screen.getByTestId("cc-stat-sqz-pct").textContent).toBe("30.0%");
    expect(screen.getByTestId("cc-stat-sqz-count").textContent).toBe("50");
    expect(screen.getByTestId("cc-stat-sqz-in").textContent).toBe(fmt(2000));
  });

  it("slow stats do not hold back status; stats show a loading state", async () => {
    api.stats.mockReturnValue(new Promise(() => {}));
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("rtk-version").getAttribute("data-version")).toBe("1.2.0"));
    expect(screen.getByTestId("cc-stats-rtk").getAttribute("data-state")).toBe("loading");
  });

  it("does not claim 'not installed' while status is still loading", async () => {
    api.status.mockReturnValue(new Promise(() => {}));
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stats-rtk").getAttribute("data-state")).toBe("ok"));
    expect(screen.getByTestId("rtk-version").getAttribute("data-state")).toBe("loading");
    expect(screen.queryByTestId("rtk-install")).toBeNull();
  });

  it("explains missing stats: installed but no data vs not installed", async () => {
    api.status.mockResolvedValue({ ...STATUS, sqz_version: null, sqz_mcp_version: null });
    api.stats.mockResolvedValue({ rtk: null, sqz: null, rtk_daily: [], sqz_daily: [] });
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stats-rtk").getAttribute("data-state")).toBe("empty"));
    expect(screen.getByTestId("cc-stats-rtk-msg").textContent).toBe("contextCompress.statsEmpty");
    const trigger = screen.getByTestId("cc-tab-sqz");
    fireEvent.mouseDown(trigger, { button: 0 });
    fireEvent.click(trigger);
    await waitFor(() => expect(screen.getByTestId("cc-stats-sqz").getAttribute("data-state")).toBe("not-installed"));
    expect(screen.getByTestId("cc-stats-sqz-msg").textContent).toBe("contextCompress.statsNotInstalled");
  });

  it("shows the error text when the stats call fails, and refresh retries", async () => {
    api.stats.mockRejectedValueOnce("boom");
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stats-rtk").getAttribute("data-state")).toBe("error"));
    expect(screen.getByTestId("cc-stats-rtk-msg").textContent).toContain("boom");
    fireEvent.click(screen.getByTestId("cc-stats-refresh"));
    await waitFor(() => expect(screen.getByTestId("cc-stat-rtk-saved").textContent).toBe(fmt(2400)));
    expect(api.stats).toHaveBeenCalledTimes(2);
  });

  const CACHED = {
    stats: { rtk: RTK_SUMMARY, sqz: null, rtk_daily: [{ ...RTK_DAILY[0], saved_tokens: 111 }], sqz_daily: [] },
    fetched_at: 1_795_000_000_000,
  };

  it("renders cached stats before the live call resolves, then swaps in live data", async () => {
    const live = await api.stats();
    let resolveLive!: (v: unknown) => void;
    api.stats.mockReset().mockReturnValue(new Promise(r => { resolveLive = r; }));
    api.statsCached.mockResolvedValue(CACHED);
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.queryByTestId("cc-stat-rtk-saved")?.textContent).toBe(fmt(111)));
    const updated = screen.getByTestId("cc-stats-updated");
    expect(updated.getAttribute("data-refreshing")).toBe("true");
    expect(updated.getAttribute("data-fetched-at")).toBe(String(CACHED.fetched_at));
    resolveLive(live);
    await waitFor(() => expect(screen.getByTestId("cc-stat-rtk-saved").textContent).toBe(fmt(2400)));
    expect(screen.getByTestId("cc-stats-updated").getAttribute("data-refreshing")).toBe("false");
    expect(Number(screen.getByTestId("cc-stats-updated").getAttribute("data-fetched-at"))).toBeGreaterThan(CACHED.fetched_at);
  });

  it("keeps cached stats visible when the live refresh fails", async () => {
    api.statsCached.mockResolvedValue(CACHED);
    api.stats.mockRejectedValueOnce("boom");
    render(<ContextCompress />);
    await openDetail();
    await waitFor(() => expect(screen.getByTestId("cc-stats-updated").getAttribute("data-refreshing")).toBe("false"));
    expect(screen.getByTestId("cc-stats-rtk").getAttribute("data-state")).toBe("ok");
    expect(screen.queryByTestId("cc-stat-rtk-saved")?.textContent).toBe(fmt(111));
    expect(screen.getByTestId("cc-stats-updated").textContent).toContain("boom");
  });

  it("shows the context-mode card with aggregate tiles, and an empty state without data", async () => {
    api.stats.mockResolvedValue({
      rtk: null, sqz: null, rtk_daily: [], sqz_daily: [],
      context_mode: { total_calls: 77, kept_out: 540204, total_processed: 1072399, tokens_saved: 135051, dollars_saved: 0.68, tokens_saved_lifetime: 12560640, dollars_saved_lifetime: 62.8, sessions: 32 },
    });
    const { container } = render(<ContextCompress />);
    await openDetail();
    const trigger = await screen.findByTestId("cc-tab-ctxmode");
    fireEvent.mouseDown(trigger, { button: 0 });
    fireEvent.click(trigger);
    await waitFor(() => expect(screen.getByTestId("cc-stats-ctxmode").getAttribute("data-state")).toBe("ok"));
    // 压缩比 = kept_out / total_processed = 50.374% → 一位小数
    expect(screen.getByTestId("cc-stat-ctxmode-pct").textContent).toBe("50.4%");
    expect(screen.getByTestId("cc-stat-ctxmode-savedTotal").textContent).toBe(fmt(12560640));
    expect(screen.getByTestId("cc-stat-ctxmode-dollarsTotal").textContent).toContain("62.8");
    expect(screen.getByTestId("cc-stat-ctxmode-calls").textContent).toBe(fmt(77));
    // 每会话压缩比图：与 rtk / sqz 每日图同款卡片结构（ChartCard + Bar）
    await waitFor(() => expect(document.body.querySelectorAll('[data-testid="cc-chart-ctxmode"] .recharts-bar-rectangle').length).toBe(2));
    expect(screen.getByTestId("cc-legend-ctxmode").textContent).toContain("contextCompress.statsColRatio");

    api.stats.mockResolvedValue({ rtk: null, sqz: null, rtk_daily: [], sqz_daily: [], context_mode: null });
    fireEvent.click(screen.getByTestId("cc-stats-refresh"));
    await waitFor(() => expect(screen.getByTestId("cc-stats-ctxmode").getAttribute("data-state")).toBe("empty"));
    expect(screen.getByTestId("cc-stats-ctxmode-msg").textContent).toBe("contextCompress.statsEmpty");
  });
});
