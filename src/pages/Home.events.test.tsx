// 首页事件刷新范围：proxy-log-updated 只重拉日志相关数据（今日 / 统计 / 平台余额 / 流向 / 最近请求），
// （代理状态已移到侧栏，首页不再拉取。）
import { describe, it, expect, vi } from "vitest";
import { render, waitFor } from "@testing-library/react";

const fire = { cb: null as null | (() => void) };

vi.mock("../services/api", async () => {
  const actual = await vi.importActual<typeof import("../services/api")>("../services/api");
  const result = { overview: {}, buckets: [], dimension_data: [], available_models: [], series: [] };
  return {
    ...actual,
    trayConfigApi: { ...actual.trayConfigApi, todayStats: vi.fn(async () => null) },
    platformApi: { ...actual.platformApi, list: vi.fn(async () => []), errorStatus: vi.fn(async () => []) },
    statsApi: { ...actual.statsApi, query: vi.fn(async () => result) },
    proxyLogApi: { ...actual.proxyLogApi, listFiltered: vi.fn(async () => ({ items: [], has_more: false })) },
    groupFlowApi: { ...actual.groupFlowApi, flow: vi.fn(async () => []) },
    onProxyLogUpdated: vi.fn((cb: () => void) => { fire.cb = cb; return () => {}; }),
  };
});

import { Home } from "./Home";
import { trayConfigApi, platformApi, statsApi, groupFlowApi, proxyLogApi } from "../services/api";

describe("Home · proxy-log-updated 刷新范围", () => {
  it("事件后重拉日志相关数据；节律只在挂载时拉一次", async () => {
    render(<Home onNavigate={() => {}} />);
    await waitFor(() => expect(groupFlowApi.flow).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(proxyLogApi.listFiltered).toHaveBeenCalledTimes(1));

    fire.cb!();

    await waitFor(() => expect(groupFlowApi.flow).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(proxyLogApi.listFiltered).toHaveBeenCalledTimes(2));
    expect(trayConfigApi.todayStats).toHaveBeenCalledTimes(2);
    // 今日 + 昨日同时段 + RPM/TPM 分钟桶随事件重拉（3×2），28 天节律只在挂载时拉一次（+1）
    expect(statsApi.query).toHaveBeenCalledTimes(7);
    // 平台余额（est_balance_remaining）靠此事件刷新，保留
    expect(platformApi.list).toHaveBeenCalledTimes(2);
  });
});
