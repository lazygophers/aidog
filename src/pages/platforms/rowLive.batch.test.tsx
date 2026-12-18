// 平台行实时数据批量取数：300 行挂载只发 1 次批量 RPC，proxy-log 事件突发合并为 1 次，行内不再逐平台调命令。
// 选择器锚 data-testid；RPC 计数在 transport.invoke 层统计（改前改后同一口径）。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { act, waitFor } from "@testing-library/react";
import { render, screen } from "../../test/render";

const rpc = vi.hoisted(() => ({ n: {} as Record<string, number>, ids: [] as number[], logCbs: [] as Array<() => void> }));
vi.mock("../../services/transport", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/transport")>()),
  invoke: vi.fn(async (cmd: string, args?: { platformId?: number }) => {
    rpc.n[cmd] = (rpc.n[cmd] ?? 0) + 1;
    const health = (id: number) => ({ platform_id: id, breaker_open: id === 3, breaker_fails: 0, breaker_until_ms: 0, quota_cooldown_secs: 0, quota_verdict_secs: 0, auth_cooldown_secs: 0, balance_cooldown_secs: 0, last_connect_fail_ms: 0, peak_disabled: false, updated_at: 0 });
    if (cmd === "platform_live_all") return rpc.ids.map((id) => ({ platform_id: id, health: health(id), windows: [], occupancy: [] }));
    if (cmd === "platform_health_detail") return health(args?.platformId ?? 0);
    return [];
  }),
}));
vi.mock("../../services/api/proxy", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/api/proxy")>()),
  onProxyLogUpdated: (cb: () => void) => { rpc.logCbs.push(cb); return () => { rpc.logCbs = rpc.logCbs.filter((c) => c !== cb); }; },
}));

import { useRowLive, __resetRowLiveForTest } from "./rowLive";

function Row({ id }: { id: number }) {
  const live = useRowLive(id);
  return <i data-testid={"live-" + id} data-open={live.health?.breaker_open ? "1" : "0"} data-loaded={live.health ? "1" : "0"} />;
}
const total = () => Object.values(rpc.n).reduce((a, b) => a + b, 0);

describe("useRowLive 批量取数", () => {
  beforeEach(() => { rpc.n = {}; rpc.logCbs = []; __resetRowLiveForTest(); });

  it("300 行挂载只发 1 次 platform_live_all；proxy-log 事件突发 10 次只多 1 次；不再逐行调单平台命令", async () => {
    rpc.ids = Array.from({ length: 300 }, (_, i) => i + 1);
    render(<>{rpc.ids.map((id) => <Row key={id} id={id} />)}</>);
    await waitFor(() => expect(screen.getByTestId("live-300").getAttribute("data-loaded")).toBe("1"));
    expect(screen.getByTestId("live-3").getAttribute("data-open")).toBe("1");
    const afterMount = total();
    // 事件突发：同一 tick 触发 10 次
    expect(rpc.logCbs.length).toBe(1);
    await act(async () => { for (let i = 0; i < 10; i++) rpc.logCbs.forEach((cb) => cb()); await new Promise((r) => setTimeout(r, 30)); });
    console.log("RPC_COUNT mount=" + afterMount + " afterBurst=" + total() + " detail=" + JSON.stringify(rpc.n));
    expect(rpc.n["platform_live_all"]).toBe(2);
    expect(afterMount).toBe(1);
    expect(total()).toBe(2);
    for (const legacy of ["platform_health_detail", "platform_quota_window_levels", "platform_rate_occupancy"]) expect(rpc.n[legacy] ?? 0).toBe(0);
  });
});
