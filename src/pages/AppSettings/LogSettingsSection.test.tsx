// LogSettingsSection 保存失败回滚（issue #56 T05）测试：
// 真 hook（renderHook 同款 spy 环境）+ 真组件，proxyLogApi.setSettings reject 后
// 断言开关 / 数值 / 单位回到保存前的值且错误提示出现；resolve 时状态保持新值
// 且调用参数含完整 ProxyLogSettings。渲染真组件，data-testid 取元素断言。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, fireEvent, waitFor } from "../../test/render";
import {
  proxyApi, proxyLogApi, proxyTimeoutApi, builtinToolCompatGlobalApi, appLogApi,
  statsSettingsApi, autoUpdateApi,
} from "../../services/api";
import { useSystemSettings } from "./useSystemSettings";
import { LogSettingsSection } from "./LogSettingsSection";

vi.mock("../../services/platform", () => ({ getAppVersion: () => Promise.resolve("") }));

// Radix Select 在 jsdom 无法开面板：换原生 select 壳（DisplayCurrencySection.test 同款），
// testid 取自 SelectTrigger 子元素上的 data-testid。
vi.mock("@/components/ui/select", () => ({
  Select: ({ value, onValueChange, children }: { value: string; onValueChange: (v: string) => void; children: unknown }) => {
    let tid: string | undefined;
    for (const c of (Array.isArray(children) ? children : [children]) as { props?: Record<string, unknown> }[]) {
      if (c && typeof c === "object" && c.props && typeof c.props["data-testid"] === "string") {
        tid = c.props["data-testid"] as string;
      }
    }
    return (
      <select data-testid={tid} value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
    );
  },
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

const fullDefaults = {
  log_user_request: true,
  log_upstream_request: true,
  user_request_retention_days: 7,
  user_request_retention_unit: "day",
  upstream_request_retention_days: 7,
  upstream_request_retention_unit: "day",
  retention_days: 90,
  retention_unit: "day",
};

function spyAll() {
  vi.spyOn(proxyApi, "getSettings").mockResolvedValue({} as never);
  vi.spyOn(proxyApi, "status").mockResolvedValue(false);
  vi.spyOn(proxyApi, "getAutolaunch").mockResolvedValue(false);
  vi.spyOn(proxyApi, "getProxyClientSettings").mockResolvedValue({
    others_enabled: false, proxy_type: "socks5", host: "127.0.0.1", port: 7890,
    username: "", password: "", dns_over_proxy: true, no_proxy: "",
  });
  vi.spyOn(proxyApi, "setProxyClientSettings").mockResolvedValue(undefined as never);
  vi.spyOn(proxyApi, "setSilentLaunch").mockResolvedValue(undefined as never);
  vi.spyOn(proxyLogApi, "getSettings").mockRejectedValue(new Error("skip"));
  vi.spyOn(proxyLogApi, "cleanupEstimate").mockResolvedValue({ overdue_rows: 0, overdue_body_bytes: 0, db_size_bytes: 0 } as never);
  vi.spyOn(proxyTimeoutApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(builtinToolCompatGlobalApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(appLogApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(statsSettingsApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(autoUpdateApi, "get").mockRejectedValue(new Error("skip"));
}

// 真 hook + 真组件的桥接：state 与回滚逻辑都在 useSystemSettings 里，必须走真实现。
function Harness() {
  const s = useSystemSettings();
  return <LogSettingsSection s={s} />;
}

describe("LogSettingsSection 保存失败回滚（issue #56 T05）", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    spyAll();
  });

  it("开关保存失败：状态回滚到原值且错误提示出现", async () => {
    // 默认 state：logUserReq=true（getSettings reject 走默认）。保存恒败。
    vi.spyOn(proxyLogApi, "setSettings").mockRejectedValue(new Error("boom"));
    render(<Harness />);
    const sw = screen.getByTestId("log-user-req-switch");
    await waitFor(() => expect(sw).toHaveAttribute("data-state", "checked"));
    fireEvent.click(sw);
    // 失败后回滚：开关回到原值 checked（未实现回滚时停在 unchecked，此断言先红）
    await waitFor(() => expect(screen.getByTestId("log-user-req-switch")).toHaveAttribute("data-state", "checked"));
    expect(await screen.findByTestId("log-settings-message")).toHaveTextContent("boom");
  });

  it("开关保存成功：状态保持新值，调用参数含完整 ProxyLogSettings", async () => {
    const setSettings = vi.spyOn(proxyLogApi, "setSettings").mockResolvedValue(undefined as never);
    render(<Harness />);
    const sw = screen.getByTestId("log-user-req-switch");
    await waitFor(() => expect(sw).toHaveAttribute("data-state", "checked"));
    fireEvent.click(sw);
    await waitFor(() => expect(setSettings).toHaveBeenCalledTimes(1));
    expect(setSettings).toHaveBeenCalledWith({
      log_user_request: false,
      log_upstream_request: true,
      user_request_retention_days: 7,
      user_request_retention_unit: "day",
      upstream_request_retention_days: 7,
      upstream_request_retention_unit: "day",
      retention_days: 90,
      retention_unit: "day",
    });
    // 成功不回滚：开关停在新值
    expect(screen.getByTestId("log-user-req-switch")).toHaveAttribute("data-state", "unchecked");
    expect(screen.queryByTestId("log-settings-message")).toBeNull();
  });
  it("数值+单位成对控件失败：两者一并回滚", async () => {
    vi.spyOn(proxyLogApi, "setSettings").mockRejectedValue(new Error("boom"));
    render(<Harness />);
    const num = screen.getByTestId("user-req-retention") as HTMLInputElement;
    await screen.findByTestId("user-req-retention-unit");
    fireEvent.change(num, { target: { value: "3" } });
    await waitFor(() => expect(num.value).toBe("7")); // 数值回滚
    // UnitSelect 是组件内定义的函数组件，每次渲染都会重挂载：每次交互 / 断言前重新取挂载节点。
    const unitEl = () => screen.getByTestId("user-req-retention-unit") as HTMLSelectElement;
    fireEvent.change(unitEl(), { target: { value: "week" } });
    await waitFor(() => expect(unitEl().value).toBe("day")); // 单位回滚
    expect(num.value).toBe("7");
    expect(screen.getByTestId("log-settings-message")).toHaveTextContent("boom");
  });

  it("数值保存成功：状态保持新值", async () => {
    const setSettings = vi.spyOn(proxyLogApi, "setSettings").mockResolvedValue(undefined as never);
    render(<Harness />);
    const num = screen.getByTestId("log-retention") as HTMLInputElement;
    fireEvent.change(num, { target: { value: "30" } });
    await waitFor(() => expect(setSettings).toHaveBeenCalledTimes(1));
    expect(num.value).toBe("30");
    expect(screen.queryByTestId("log-settings-message")).toBeNull();
  });
});

// ── 清理 / 清空确认、upstream 保留期、应用日志（批次 11 覆盖补齐）──
import { within } from "../../test/render";

describe("LogSettingsSection 清理与清空 / 应用日志", () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    spyAll();
    vi.spyOn(proxyLogApi, "setSettings").mockResolvedValue(undefined as never);
    vi.spyOn(appLogApi, "set").mockResolvedValue(undefined as never);
  });

  const dialogEl = (title: string) =>
    screen.getByText(title).closest('[role="dialog"]') as HTMLElement;

  it("cleanupEstimate 失败：预估行保持加载中文案，不崩", async () => {
    vi.spyOn(proxyLogApi, "cleanupEstimate").mockRejectedValue(new Error("est boom"));
    render(<Harness />);
    await screen.findByText("logs.cleanupEstimateLoading");
    // 稳定一会儿仍无预估数字
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByText("logs.cleanupEstimateLoading")).toBeTruthy();
  });

  it("清理过期：确认弹框带预估数字，确认后成功闪提示并重取预估", async () => {
    const estimate = vi.spyOn(proxyLogApi, "cleanupEstimate").mockResolvedValue({
      overdue_rows: 12, overdue_body_bytes: 1024, db_size_bytes: 4096,
    } as never);
    vi.spyOn(proxyLogApi, "cleanupExpired").mockResolvedValue(undefined as never);
    render(<Harness />);
    await screen.findByText("logs.cleanupEstimate", { exact: false });
    const before = estimate.mock.calls.length;
    fireEvent.click(screen.getByText("logs.cleanupExpired"));
    const dlg = dialogEl("logs.cleanupConfirmTitle");
    expect(within(dlg).getByText("logs.cleanupConfirm")).toBeTruthy();
    fireEvent.click(within(dlg).getByText("logs.cleanupExpired"));
    await screen.findByText("logs.cleanupExpiredDone");
    expect(proxyLogApi.cleanupExpired).toHaveBeenCalledTimes(1);
    await waitFor(() => expect(estimate.mock.calls.length).toBeGreaterThan(before));
    // 弹框已关
    expect(screen.queryByText("logs.cleanupConfirmTitle")).toBeNull();
  });

  it("清理过期失败：闪错误文案", async () => {
    vi.spyOn(proxyLogApi, "cleanupExpired").mockRejectedValue(new Error("boom"));
    render(<Harness />);
    await screen.findByText("logs.cleanupExpired");
    fireEvent.click(screen.getByText("logs.cleanupExpired"));
    fireEvent.click(within(dialogEl("logs.cleanupConfirmTitle")).getByText("logs.cleanupExpired"));
    await screen.findByText(/boom/);
    expect(screen.getByTestId("log-settings-message")).toHaveTextContent("boom");
  });

  it("清空全部：确认后 clear 调用并闪成功", async () => {
    vi.spyOn(proxyLogApi, "clear").mockResolvedValue(undefined as never);
    render(<Harness />);
    await screen.findByText("logs.clear");
    fireEvent.click(screen.getByText("logs.clear"));
    const dlg = dialogEl("logs.clearConfirmTitle");
    fireEvent.click(within(dlg).getByText("logs.clear"));
    await screen.findByText("logs.clearDone");
    expect(proxyLogApi.clear).toHaveBeenCalledTimes(1);
  });

  it("清空失败：闪错误文案", async () => {
    vi.spyOn(proxyLogApi, "clear").mockRejectedValue(new Error("clear boom"));
    render(<Harness />);
    await screen.findByText("logs.clear");
    fireEvent.click(screen.getByText("logs.clear"));
    fireEvent.click(within(dialogEl("logs.clearConfirmTitle")).getByText("logs.clear"));
    await screen.findByText(/clear boom/);
  });

  it("Escape 关闭两个确认弹框（onOpenChange false）", async () => {
    vi.spyOn(proxyLogApi, "cleanupExpired").mockResolvedValue(undefined as never);
    vi.spyOn(proxyLogApi, "clear").mockResolvedValue(undefined as never);
    render(<Harness />);
    await screen.findByText("logs.cleanupExpired");
    fireEvent.click(screen.getByText("logs.cleanupExpired"));
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByText("logs.cleanupConfirmTitle")).toBeNull();
    fireEvent.click(screen.getByText("logs.clear"));
    fireEvent.keyDown(document.body, { key: "Escape" });
    expect(screen.queryByText("logs.clearConfirmTitle")).toBeNull();
  });

  it("两个确认框的取消按钮都关闭弹框", async () => {
    vi.spyOn(proxyLogApi, "cleanupExpired").mockResolvedValue(undefined as never);
    vi.spyOn(proxyLogApi, "clear").mockResolvedValue(undefined as never);
    render(<Harness />);
    await screen.findByText("logs.cleanupExpired");
    fireEvent.click(screen.getByText("logs.cleanupExpired"));
    fireEvent.click(within(dialogEl("logs.cleanupConfirmTitle")).getByText("logs.cancel"));
    expect(screen.queryByText("logs.cleanupConfirmTitle")).toBeNull();
    fireEvent.click(screen.getByText("logs.clear"));
    fireEvent.click(within(dialogEl("logs.clearConfirmTitle")).getByText("logs.cancel"));
    expect(screen.queryByText("logs.clearConfirmTitle")).toBeNull();
    expect(proxyLogApi.cleanupExpired).not.toHaveBeenCalled();
    expect(proxyLogApi.clear).not.toHaveBeenCalled();
  });

  it("upstream 开关 + 保留期数值 + 单位联动保存", async () => {
    render(<Harness />);
    const sw = screen.getByTestId("log-upstream-req-switch");
    await waitFor(() => expect(sw).toHaveAttribute("data-state", "checked"));
    // 关开关 → upstream 保留期行消失
    fireEvent.click(sw);
    await waitFor(() => expect(screen.getByTestId("log-upstream-req-switch")).toHaveAttribute("data-state", "unchecked"));
    // 再开回来，改数值与单位
    fireEvent.click(screen.getByTestId("log-upstream-req-switch"));
    const num = await screen.findByTestId("upstream-req-retention") as HTMLInputElement;
    fireEvent.change(num, { target: { value: "14" } });
    const unit = () => screen.getByTestId("upstream-req-retention-unit") as HTMLSelectElement;
    await screen.findByTestId("upstream-req-retention-unit");
    fireEvent.change(unit(), { target: { value: "week" } });
    await waitFor(() => expect(unit().value).toBe("week"));
  });

  it("log 保留期单位切换：week 持久化", async () => {
    render(<Harness />);
    const unit = () => screen.getByTestId("log-retention-unit") as HTMLSelectElement;
    await screen.findByTestId("log-retention-unit");
    fireEvent.change(unit(), { target: { value: "week" } });
    await waitFor(() => expect(unit().value).toBe("week"));
  });

  it("保留期 0：Keep forever 文案出现且清理按钮禁用", async () => {
    render(<Harness />);
    const num = screen.getByTestId("log-retention") as HTMLInputElement;
    fireEvent.change(num, { target: { value: "0" } });
    await screen.findAllByText("proxy.logRetentionForever");
    expect(screen.getByText("logs.cleanupExpired").closest("button")).toHaveProperty("disabled", true);
  });

  it("应用日志：开关切换与级别、保留小时保存", async () => {
    render(<Harness />);
    // appLogApi.get reject → 默认 file_enabled=true / level=info / hours=3
    const levelSel = () =>
      Array.from(document.querySelectorAll("select")).find((s) => ["info", "debug"].includes((s as HTMLSelectElement).value)) as HTMLSelectElement;
    await waitFor(() => expect(levelSel()).toBeTruthy());
    expect(screen.getByDisplayValue("3")).toBeTruthy();
    // 级别切 debug
    fireEvent.change(levelSel(), { target: { value: "debug" } });
    await waitFor(() => expect(appLogApi.set).toHaveBeenCalled());
    expect((appLogApi.set as ReturnType<typeof vi.fn>).mock.calls.at(-1)?.[0]).toMatchObject({ level: "debug", file_enabled: true });
    // 保留小时改 0
    fireEvent.change(screen.getByDisplayValue("3"), { target: { value: "0" } });
    await waitFor(() => expect(screen.getByText("appLog.retentionForever")).toBeTruthy());
    // 总开关关掉 → 明细区收起
    const fileSwitch = screen.getByText("appLog.title").closest(".st-sr")!.querySelector('[role="switch"]') as HTMLElement;
    fireEvent.click(fileSwitch);
    await waitFor(() => expect(levelSel()).toBeUndefined());
  });
});
