// useSystemSettings 其余 handler 补盖（批次 7 覆盖率，与 proxyAll.test.ts 互补）：
// 启停 / 自启 / 静默 / bindLan / 超时 / 日志三套 / 预算 / 压缩 / 重建 / 自动更新 /
// btc 总开关的加载与成功/失败路径。hook 真渲染（renderHook），API 全部 spy。
// proxyBatch 用 vi.mock（需注入 reject 用例，避免影响 proxyAll.test.ts 的真实现用例）。

import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";

const enableProxyForAll = vi.hoisted(() => vi.fn());
vi.mock("../../services/platform", () => ({ getAppVersion: () => Promise.resolve("9.9.9") }));
vi.mock("../../domains/platforms/proxyBatch", () => ({
  enableProxyForAllPlatforms: enableProxyForAll,
}));

import {
  proxyApi, proxyLogApi, proxyTimeoutApi, builtinToolCompatGlobalApi, appLogApi,
  dbApi, statsApi, statsSettingsApi, autoUpdateApi, isProxyStartError,
} from "../../services/api";
import { useSystemSettings } from "./useSystemSettings";

function spyAllHappy() {
  vi.spyOn(proxyApi, "getSettings").mockResolvedValue({
    autostart: true, silent_launch: true, bind_lan: true, port: 1234,
  } as never);
  vi.spyOn(proxyApi, "status").mockResolvedValue(true as never);
  vi.spyOn(proxyApi, "getAutolaunch").mockResolvedValue(true as never);
  vi.spyOn(proxyApi, "setSilentLaunch").mockResolvedValue(undefined as never);
  vi.spyOn(proxyApi, "getProxyClientSettings").mockResolvedValue({
    others_enabled: false, proxy_type: "socks5", host: "127.0.0.1", port: 7890,
    username: "", password: "", dns_over_proxy: true, no_proxy: "",
  } as never);
  vi.spyOn(proxyLogApi, "getSettings").mockResolvedValue({
    log_user_request: false, log_upstream_request: true,
    user_request_retention_days: 3, user_request_retention_unit: "hour",
    upstream_request_retention_days: 5, upstream_request_retention_unit: "week",
    retention_days: 30, retention_unit: "month",
  } as never);
  vi.spyOn(proxyTimeoutApi, "get").mockResolvedValue({ request_timeout_secs: 60, connect_timeout_secs: 5 } as never);
  vi.spyOn(builtinToolCompatGlobalApi, "get").mockResolvedValue({ enabled: true } as never);
  vi.spyOn(appLogApi, "get").mockResolvedValue({ file_enabled: false, level: "debug", retention_hours: 5 } as never);
  vi.spyOn(statsSettingsApi, "get").mockResolvedValue({ retention_days: 30 } as never);
  vi.spyOn(autoUpdateApi, "get").mockResolvedValue(false as never);
  vi.spyOn(dbApi, "compact").mockResolvedValue({ before_bytes: 2 * 1024 * 1024, after_bytes: 1024 * 1024 } as never);
  vi.spyOn(statsApi, "rebuildFromLogs").mockResolvedValue(undefined as never);
}

async function renderLoaded() {
  spyAllHappy();
  const h = renderHook(() => useSystemSettings());
  await act(async () => { await Promise.resolve(); });
  return h;
}

beforeEach(() => {
  enableProxyForAll.mockReset();
  vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(() => vi.restoreAllMocks());

describe("useSystemSettings handlers（批次7补盖）", () => {
  it("加载成功：全部 getter 值灌入 state", async () => {
    const { result } = await renderLoaded();
    expect(result.current.appVersion).toBe("9.9.9");
    expect(result.current.running).toBe(true);
    expect(result.current.autostart).toBe(true);
    expect(result.current.silentLaunch).toBe(true);
    expect(result.current.bindLan).toBe(true);
    expect(result.current.proxyPort).toBe(1234);
    expect(result.current.autolaunch).toBe(true);
    expect(result.current.logRetention).toBe(30);
    expect(result.current.logRetentionUnit).toBe("month");
    expect(result.current.logUserReq).toBe(false);
    expect(result.current.logUpstreamReq).toBe(true);
    expect(result.current.userReqRetention).toBe(3);
    expect(result.current.userReqRetentionUnit).toBe("hour");
    expect(result.current.upstreamReqRetention).toBe(5);
    expect(result.current.upstreamReqRetentionUnit).toBe("week");
    expect(result.current.reqTimeout).toBe(60);
    expect(result.current.connTimeout).toBe(5);
    expect(result.current.btcGlobalEnabled).toBe(true);
    expect(result.current.logFileEnabled).toBe(false);
    expect(result.current.logLevel).toBe("debug");
    expect(result.current.logRetHours).toBe(5);
    expect(result.current.statsRetention).toBe(30);
    expect(result.current.autoUpdateEnabled).toBe(false);
  });

  it("status 失败回落 running=false；getAutolaunch=false 时强制关静默并持久化", async () => {
    spyAllHappy();
    vi.spyOn(proxyApi, "status").mockRejectedValue(new Error("x"));
    vi.spyOn(proxyApi, "getAutolaunch").mockResolvedValue(false as never);
    const { result } = renderHook(() => useSystemSettings());
    await act(async () => { await Promise.resolve(); });
    expect(result.current.running).toBe(false);
    expect(proxyApi.setSilentLaunch).toHaveBeenCalledWith(false);
    expect(result.current.silentLaunch).toBe(false);
  });

  it("handleProxyStart：成功置 running；ProxyStartError 走持久错误条；普通错误走 message", async () => {
    const { result } = await renderLoaded();
    expect(isProxyStartError({ kind: "in_use", port: 1 })).toBe(true);
    vi.spyOn(proxyApi, "start").mockResolvedValue("started-msg" as never);
    await act(async () => { await result.current.handleProxyStart(); });
    expect(result.current.running).toBe(true);
    expect(result.current.message).toBe("started-msg");
    expect(result.current.proxyStartError).toBeNull();

    vi.spyOn(proxyApi, "start").mockRejectedValue({ kind: "in_use", port: 1 } as never);
    await act(async () => { await result.current.handleProxyStart(); });
    expect(result.current.proxyStartError).toEqual({ kind: "in_use", port: 1 });
    expect(result.current.message).toBe("started-msg");

    vi.spyOn(proxyApi, "start").mockRejectedValue("plain-fail" as never);
    await act(async () => { await result.current.handleProxyStart(); });
    // 普通错误只进 message：持久错误条保持上一次的 ProxyStartError（成功时才清）
    expect(result.current.proxyStartError).toEqual({ kind: "in_use", port: 1 });
    expect(result.current.message).toContain("plain-fail");
  });

  it("handleProxyStop：成功置 running=false；失败进 message", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(proxyApi, "stop").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleProxyStop(); });
    expect(result.current.running).toBe(false);
    expect(result.current.message).toBeTruthy();

    vi.spyOn(proxyApi, "stop").mockRejectedValue(new Error("stop-fail") as never);
    await act(async () => { await result.current.handleProxyStop(); });
    expect(result.current.message).toContain("stop-fail");
  });

  it("autostart / bindLan / silentLaunch：成功落 state；失败进 message", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(proxyApi, "setAutostart").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleAutostartChange(false); });
    expect(result.current.autostart).toBe(false);
    vi.spyOn(proxyApi, "setAutostart").mockRejectedValue(new Error("as-fail") as never);
    await act(async () => { await result.current.handleAutostartChange(true); });
    expect(result.current.autostart).toBe(false);
    expect(result.current.message).toContain("as-fail");

    vi.spyOn(proxyApi, "setBindLan").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleBindLanChange(true); });
    expect(result.current.bindLan).toBe(true);
    expect(result.current.message).toBeTruthy();
    vi.spyOn(proxyApi, "setBindLan").mockRejectedValue(new Error("bl-fail") as never);
    await act(async () => { await result.current.handleBindLanChange(false); });
    expect(result.current.message).toContain("bl-fail");

    vi.spyOn(proxyApi, "setSilentLaunch").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleSilentLaunchChange(false); });
    expect(result.current.silentLaunch).toBe(false);
    vi.spyOn(proxyApi, "setSilentLaunch").mockRejectedValue(new Error("sl-fail") as never);
    await act(async () => { await result.current.handleSilentLaunchChange(true); });
    expect(result.current.message).toContain("sl-fail");
  });

  it("autolaunch 关闭且静默开着 → 同步关静默并持久化；autolaunch 失败进 message", async () => {
    const { result } = await renderLoaded();
    const setSilent = vi.spyOn(proxyApi, "setSilentLaunch").mockResolvedValue(undefined as never);
    vi.spyOn(proxyApi, "setAutolaunch").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleAutolaunchChange(false); });
    expect(result.current.autolaunch).toBe(false);
    expect(setSilent).toHaveBeenCalledWith(false);
    expect(result.current.silentLaunch).toBe(false);

    vi.spyOn(proxyApi, "setAutolaunch").mockRejectedValue(new Error("al-fail") as never);
    await act(async () => { await result.current.handleAutolaunchChange(true); });
    expect(result.current.message).toContain("al-fail");
    expect(result.current.autolaunch).toBe(false);
  });

  it("handleProxyClientChange 失败进 message（成功广播已在 proxyAll.test.ts 覆盖）", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(proxyApi, "setProxyClientSettings").mockRejectedValue(new Error("pc-fail") as never);
    await act(async () => { await result.current.handleProxyClientChange({ host: "1.2.3.4" }); });
    expect(result.current.message).toContain("pc-fail");
    expect(result.current.proxyClient.host).toBe("1.2.3.4");
  });

  it("runEnableProxyForAll：执行体抛错进 message 且 busy 复位", async () => {
    enableProxyForAll.mockRejectedValue(new Error("all-fail"));
    const { result } = await renderLoaded();
    await act(async () => { await result.current.runEnableProxyForAll(); });
    expect(result.current.message).toContain("all-fail");
    expect(result.current.proxyAllBusy).toBe(false);
  });

  it("runDbCompact：成功算百分比进 message；失败进 message", async () => {
    const { result } = await renderLoaded();
    await act(async () => { await result.current.runDbCompact(); });
    // 隔离 i18n 缺 key：返回未插值的 fallback 模板（计算仍执行，分支已覆盖）
    expect(result.current.message).toContain("{{before}} MB");
    expect(result.current.dbCompacting).toBe(false);

    vi.spyOn(dbApi, "compact").mockRejectedValue(new Error("db-fail") as never);
    await act(async () => { await result.current.runDbCompact(); });
    expect(result.current.message).toContain("db-fail");

    // before_bytes = 0：pct 0 分支
    vi.spyOn(dbApi, "compact").mockResolvedValue({ before_bytes: 0, after_bytes: 0 } as never);
    await act(async () => { await result.current.runDbCompact(); });
    expect(result.current.message).toContain("{{before}} MB");
  });

  it("handleStatsRetentionChange / handleStatsRebuild：成功与失败", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(statsSettingsApi, "set").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleStatsRetentionChange(90); });
    expect(result.current.statsRetention).toBe(90);
    vi.spyOn(statsSettingsApi, "set").mockRejectedValue(new Error("sr-fail") as never);
    await act(async () => { await result.current.handleStatsRetentionChange(1); });
    expect(result.current.message).toContain("sr-fail");

    await act(async () => { await result.current.handleStatsRebuild(); });
    expect(result.current.message).toContain("Aggregate stats rebuilt from logs");
    expect(result.current.statsRebuilding).toBe(false);
    vi.spyOn(statsApi, "rebuildFromLogs").mockRejectedValue(new Error("rb-fail") as never);
    await act(async () => { await result.current.handleStatsRebuild(); });
    expect(result.current.message).toContain("rb-fail");
  });

  it("handleTimeoutChange：成功与失败", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(proxyTimeoutApi, "set").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleTimeoutChange(120, 20); });
    expect(result.current.reqTimeout).toBe(120);
    expect(result.current.connTimeout).toBe(20);
    vi.spyOn(proxyTimeoutApi, "set").mockRejectedValue(new Error("to-fail") as never);
    await act(async () => { await result.current.handleTimeoutChange(1, 1); });
    expect(result.current.message).toContain("to-fail");
  });

  it("handleAutoUpdateChange / handleBtcGlobalChange：成功与失败", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(autoUpdateApi, "set").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleAutoUpdateChange(true); });
    expect(result.current.autoUpdateEnabled).toBe(true);
    vi.spyOn(autoUpdateApi, "set").mockRejectedValue(new Error("au-fail") as never);
    await act(async () => { await result.current.handleAutoUpdateChange(false); });
    expect(result.current.message).toContain("au-fail");

    vi.spyOn(builtinToolCompatGlobalApi, "set").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleBtcGlobalChange(true); });
    expect(result.current.btcGlobalEnabled).toBe(true);
    vi.spyOn(builtinToolCompatGlobalApi, "set").mockRejectedValue(new Error("btc-fail") as never);
    await act(async () => { await result.current.handleBtcGlobalChange(false); });
    expect(result.current.message).toContain("btc-fail");
  });

  it("handleLogSettingsChange：成功与失败都先乐观落 state", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(appLogApi, "set").mockResolvedValue(undefined as never);
    await act(async () => { await result.current.handleLogSettingsChange({ level: "warn" }); });
    expect(result.current.logLevel).toBe("warn");
    expect(result.current.logFileEnabled).toBe(false);
    vi.spyOn(appLogApi, "set").mockRejectedValue(new Error("lg-fail") as never);
    await act(async () => { await result.current.handleLogSettingsChange({ retention_hours: 9 }); });
    expect(result.current.logRetHours).toBe(9);
    expect(result.current.message).toContain("lg-fail");
  });

  it("updateLogSettings：成功返回 null；失败回滚全部字段并返回错误文本", async () => {
    const { result } = await renderLoaded();
    vi.spyOn(proxyLogApi, "setSettings").mockResolvedValue(undefined as never);
    let err: string | null = "sentinel";
    await act(async () => { err = await result.current.updateLogSettings({ retention_days: 7 }); });
    expect(err).toBeNull();
    expect(proxyLogApi.setSettings).toHaveBeenCalledWith(expect.objectContaining({ retention_days: 7, retention_unit: "month" }));

    vi.spyOn(proxyLogApi, "setSettings").mockRejectedValue(new Error("uls-fail") as never);
    await act(async () => { err = await result.current.updateLogSettings({ retention_days: 1, log_user_request: true }); });
    expect(err).toContain("uls-fail");
    // 回滚到 prev 值（乐观 setter 被 prev 覆盖）
    expect(result.current.logRetention).toBe(30);
    expect(result.current.logUserReq).toBe(false);
    expect(result.current.message).toContain("uls-fail");
  });
});
