// SystemMiscSection / DbStatsSection / VersionToastSection 三段就近测试：
// 真 hook（spy API 环境，LogSettingsSection.test 同款）+ 真组件；交互断言走 handler 调用与状态文本。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import {
  proxyApi, proxyLogApi, proxyTimeoutApi, builtinToolCompatGlobalApi, appLogApi,
  statsApi, statsSettingsApi, autoUpdateApi, dbApi,
} from "../../services/api";
import { useSystemSettings } from "./useSystemSettings";
import { SystemMiscSection, DbStatsSection, VersionToastSection } from "./SystemMiscSection";
import { StartupSection } from "./StartupSection";

vi.mock("../../context/AppContext", () => ({ useApp: () => ({ locale: "zh-Hans", setLocale: vi.fn() }) }));
vi.mock("../../services/platform", () => ({ getAppVersion: () => Promise.resolve("1.2.3") }));

function spyAll() {
  vi.spyOn(proxyApi, "status").mockResolvedValue(false);
  vi.spyOn(proxyApi, "getAutolaunch").mockResolvedValue(false);
  vi.spyOn(proxyApi, "getProxyClientSettings").mockResolvedValue({
    others_enabled: false, proxy_type: "socks5", host: "127.0.0.1", port: 7890,
    username: "", password: "", dns_over_proxy: true, no_proxy: "",
  } as never);
  vi.spyOn(proxyLogApi, "getSettings").mockRejectedValue(new Error("skip"));
  vi.spyOn(proxyTimeoutApi, "get").mockResolvedValue({ request_timeout_secs: 300, connect_timeout_secs: 10 } as never);
  vi.spyOn(builtinToolCompatGlobalApi, "get").mockResolvedValue(false as never);
  vi.spyOn(appLogApi, "get").mockRejectedValue(new Error("skip"));
  vi.spyOn(statsSettingsApi, "get").mockResolvedValue({ retention_days: 30 } as never);
  vi.spyOn(autoUpdateApi, "get").mockResolvedValue(true as never);
}

beforeEach(() => {
  vi.clearAllMocks();
  spyAll();
});

function HookHost({ children }: { children: (s: ReturnType<typeof useSystemSettings>) => React.ReactNode }) {
  const s = useSystemSettings();
  return <>{children(s)}</>;
}

describe("SystemMiscSection", () => {
  it("renders timeouts and builtin-tool master switch; edits persist", async () => {
    const setTimeoutSpy = vi.spyOn(proxyTimeoutApi, "set").mockResolvedValue(undefined as never);
    const btcSet = vi.spyOn(builtinToolCompatGlobalApi, "set").mockResolvedValue(undefined as never);
    render(<HookHost>{(s) => <SystemMiscSection s={s} />}</HookHost>);
    const reqInput = await screen.findByDisplayValue("300");
    const connInput = screen.getByDisplayValue("10") as HTMLInputElement;
    fireEvent.change(reqInput, { target: { value: "120" } });
    await waitFor(() => expect(setTimeoutSpy).toHaveBeenCalledWith({ request_timeout_secs: 120, connect_timeout_secs: 10 }));
    fireEvent.change(connInput, { target: { value: "0" } });
    await waitFor(() => expect(setTimeoutSpy).toHaveBeenLastCalledWith({ request_timeout_secs: 120, connect_timeout_secs: 0 }));
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(btcSet).toHaveBeenCalledWith(true));
  });
});

describe("DbStatsSection", () => {
  it("compact confirm dialog: cancel skips VACUUM", async () => {
    const compact = vi.spyOn(dbApi, "compact").mockResolvedValue({
      before_bytes: 2 * 1024 * 1024, after_bytes: 1024 * 1024,
    } as never);
    render(<HookHost>{(s) => <DbStatsSection s={s} />}</HookHost>);
    const compactBtns = () => screen.getAllByRole("button", { name: "settings.dbCompact" });
    expect(compactBtns()).toHaveLength(1); // 弹窗未开
    fireEvent.click(compactBtns()[0]);
    // 弹窗打开：描述文案在 section 卡与弹窗各一份
    await waitFor(() => expect(screen.getAllByText("settings.dbCompactHint")).toHaveLength(2));
    fireEvent.click(screen.getByText("common.cancel"));
    await waitFor(() => expect(screen.getAllByText("settings.dbCompactHint")).toHaveLength(1));
    expect(compact).not.toHaveBeenCalled();
  });

  it("compact confirm dialog: Action runs VACUUM then closes", async () => {
    const compact = vi.spyOn(dbApi, "compact").mockResolvedValue({
      before_bytes: 2 * 1024 * 1024, after_bytes: 1024 * 1024,
    } as never);
    render(<HookHost>{(s) => <DbStatsSection s={s} />}</HookHost>);
    const compactBtns = () => screen.getAllByRole("button", { name: "settings.dbCompact" });
    fireEvent.click(compactBtns()[0]);
    const actionBtn = () =>
      [...document.querySelectorAll('[role="alertdialog"] button')].find(b => b.textContent === "settings.dbCompact")!;
    await waitFor(() => expect(actionBtn()).toBeTruthy());
    fireEvent.click(actionBtn());
    await waitFor(() => expect(compact).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(document.querySelector('[role="alertdialog"]')).toBeNull()); // 弹窗随完成关闭
  });

  it("stats retention input persists and rebuild button runs rebuild", async () => {
    const rebuild = vi.spyOn(statsApi, "rebuildFromLogs").mockResolvedValue(undefined as never);
    const retentionSet = vi.spyOn(statsSettingsApi, "set").mockResolvedValue(undefined as never);
    render(<HookHost>{(s) => <DbStatsSection s={s} />}</HookHost>);
    const input = await screen.findByDisplayValue("30");
    fireEvent.change(input, { target: { value: "7" } });
    await waitFor(() => expect(retentionSet).toHaveBeenCalledWith({ retention_days: 7 }));
    fireEvent.click(screen.getByText("stats.rebuild"));
    await waitFor(() => expect(rebuild).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.getByText("stats.rebuild")).toBeInTheDocument()); // busy 态复位
  });
});

describe("VersionToastSection", () => {
  it("renders the read-only app version", async () => {
    render(<HookHost>{(s) => <VersionToastSection s={s} />}</HookHost>);
    await waitFor(() => expect(screen.getByText("v1.2.3")).toBeInTheDocument());
    expect(screen.getByText("app.version")).toBeInTheDocument();
  });
});

describe("StartupSection — 自动检查更新", () => {
  it("toggle persists; failed toggle puts the error into hook message", async () => {
    const auSet = vi.spyOn(autoUpdateApi, "set").mockResolvedValue(undefined as never);
    const { unmount } = render(<HookHost>{(s) => <StartupSection s={s} />}</HookHost>);
    fireEvent.click(await screen.findByTestId("auto-update-switch"));
    await waitFor(() => expect(auSet).toHaveBeenCalledWith(false));
    unmount();

    vi.spyOn(autoUpdateApi, "set").mockRejectedValue(new Error("au-boom"));
    render(<HookHost>{(s) => <><StartupSection s={s} /><span data-testid="msg">{s.message}</span></>}</HookHost>);
    fireEvent.click(await screen.findByTestId("auto-update-switch"));
    await waitFor(() => expect(screen.getByTestId("msg")).toHaveTextContent("au-boom"));
  });
});
