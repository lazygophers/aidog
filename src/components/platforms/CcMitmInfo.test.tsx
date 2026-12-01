// CcMitmInfo 就近测试（覆盖率批次 12）：buildUsageTrendRows / useCcMitmInfo 拉取与
// 失败兜底 / 警示 chip / 趋势段 / 余额位块。api 与 charts 全 mock。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, waitFor } from "@testing-library/react";
import { render, screen } from "../../test/render";

const mitm = vi.hoisted(() => ({
  refreshStats: vi.fn(),
  usageTrend: vi.fn(),
  planInfo: vi.fn(),
}));
vi.mock("../../services/api", () => ({ mitmStatsApi: mitm }));
vi.mock("../charts", () => ({
  LineChart: (p: { data: unknown[] }) => <div data-testid="line-chart" data-points={p.data.length} />,
}));

import {
  buildUsageTrendRows,
  useCcMitmInfo,
  CcMitmRefreshWarning,
  CcMitmTrendSection,
  CcPlanBalance,
} from "./CcMitmInfo";

const sample = (five: number, seven: number, at = 0) => ({
  sampled_at: at, five_hour_pct: five, seven_day_pct: seven,
});

function hookWrapper({ children }: { children: React.ReactNode }) {
  return <>{children}</>;
}

describe("buildUsageTrendRows", () => {
  it("采样点映射宽表行（x + 五小时/七天两条线）", () => {
    const rows = buildUsageTrendRows([sample(10, 20, 111), sample(30, 40, 222)]);
    expect(rows).toEqual([
      { x: 111, five: 10, seven: 20 },
      { x: 222, five: 30, seven: 40 },
    ]);
  });
});

describe("useCcMitmInfo", () => {
  beforeEach(() => vi.clearAllMocks());

  it("active=false：不拉数据返回 null", () => {
    const { result } = renderHook(() => useCcMitmInfo(false, "g"), { wrapper: hookWrapper });
    expect(result.current).toBeNull();
    expect(mitm.refreshStats).not.toHaveBeenCalled();
  });

  it("active 且无 groupName：只拉 refresh，samples 空", async () => {
    mitm.refreshStats.mockResolvedValue({ attempts: 5, failures: 1 });
    const { result } = renderHook(() => useCcMitmInfo(true), { wrapper: hookWrapper });
    await waitFor(() => expect(result.current?.refresh).toEqual({ attempts: 5, failures: 1 }));
    expect(mitm.usageTrend).not.toHaveBeenCalled();
    expect(mitm.planInfo).not.toHaveBeenCalled();
    expect(result.current?.samples).toEqual([]);
  });

  it("active 且带 groupName：refresh + trend + plan 三路合流", async () => {
    mitm.refreshStats.mockResolvedValue({ attempts: 2, failures: 0 });
    mitm.usageTrend.mockResolvedValue([sample(10, 20)]);
    mitm.planInfo.mockResolvedValue({ tier: "pro" });
    const { result } = renderHook(() => useCcMitmInfo(true, "g"), { wrapper: hookWrapper });
    await waitFor(() => expect(result.current?.plan).toEqual({ tier: "pro" }));
    expect(result.current?.samples).toEqual([expect.objectContaining({ five_hour_pct: 10 })]);
    expect(result.current?.refresh).toEqual({ attempts: 2, failures: 0 });
  });

  it("refresh 失败兜底空数据；trend / plan 失败静默", async () => {
    mitm.refreshStats.mockRejectedValue(new Error("x"));
    mitm.usageTrend.mockRejectedValue(new Error("y"));
    mitm.planInfo.mockRejectedValue(new Error("z"));
    const { result } = renderHook(() => useCcMitmInfo(true, "g"), { wrapper: hookWrapper });
    await waitFor(() => expect(result.current).toEqual({ samples: [], refresh: null, plan: null }));
  });
});

describe("CcMitmRefreshWarning", () => {
  it("失败数上屏 chip", () => {
    render(<CcMitmRefreshWarning refresh={{ attempts: 9, failures: 2 }} />);
    expect(screen.getByText("platform.mitmRefreshWarn")).toBeTruthy();
  });
});

describe("CcMitmTrendSection", () => {
  it("无采样：空态文案，不画图", () => {
    render(<CcMitmTrendSection samples={[]} />);
    expect(screen.getByText("platform.mitmWindowsEmpty")).toBeTruthy();
    expect(screen.queryByTestId("line-chart")).toBeNull();
  });

  it("单采样：显示最新 5h/7d 利用率，不足两点不画图", () => {
    render(<CcMitmTrendSection samples={[sample(12, 34)]} />);
    expect(screen.getByText("platform.mitmWindowsLabel")).toBeTruthy();
    expect(screen.getByText("12.0%")).toBeTruthy();
    expect(screen.getByText("34.0%")).toBeTruthy();
    expect(screen.queryByTestId("line-chart")).toBeNull();
  });

  it("≥2 采样：LineChart 出图，行数 = 采样数", () => {
    render(<CcMitmTrendSection samples={[sample(1, 2, 1), sample(3, 4, 2), sample(5, 6, 3)]} />);
    expect(screen.getByTestId("line-chart").getAttribute("data-points")).toBe("3");
  });
});

describe("CcPlanBalance", () => {
  it("plan 与采样皆无：不渲染", () => {
    const { container } = render(<CcPlanBalance plan={null} samples={[]} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("仅套餐档位 / 仅采样 / 两者都有 三态", () => {
    const { rerender, container } = render(<CcPlanBalance plan={{ tier: "pro" }} samples={[]} />);
    expect(container.textContent).toContain("platform.mitmPlanTier");
    expect(container.textContent).not.toContain("platform.mitmPlanRemain");
    rerender(<CcPlanBalance plan={null} samples={[sample(20, 60)]} />);
    expect(container.textContent).toContain("platform.mitmPlanRemain");
    expect(container.textContent).not.toContain("platform.mitmPlanTier");
    rerender(<CcPlanBalance plan={{ tier: "max" }} samples={[sample(25, 75)]} />);
    expect(container.textContent).toContain("platform.mitmPlanTier");
    expect(container.textContent).toContain("platform.mitmPlanRemain");
  });
});
