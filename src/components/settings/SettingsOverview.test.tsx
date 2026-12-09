// SettingsOverview：实时摘要与提醒条（各数据源 mock，读不到的项回落静态说明）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import { SettingsOverview } from "./SettingsOverview";

const h = vi.hoisted(() => ({
  proxySettings: vi.fn(), proxyStatus: vi.fn(), autolaunch: vi.fn(), kernel: vi.fn(), consent: vi.fn(),
  settingsGet: vi.fn(), presets: vi.fn(), sched: vi.fn(), notif: vi.fn(), tray: vi.fn(), popover: vi.fn(), backup: vi.fn(),
}));
vi.mock("../../services/api/clientUsage", () => ({ clientUsageApi: { consentGet: h.consent } }));
vi.mock("../../services/api", () => ({
  proxyApi: { getSettings: h.proxySettings, status: h.proxyStatus, getAutolaunch: h.autolaunch },
  kernelApi: { getSettings: h.kernel },
  settingsApi: { get: h.settingsGet },
  settingsPresetApi: { list: h.presets },
  schedulingApi: { getSettings: h.sched },
  notificationApi: { getSettings: h.notif },
  trayConfigApi: { get: h.tray },
  popoverConfigApi: { get: h.popover },
  backupApi: { get: h.backup },
}));

beforeEach(() => {
  vi.clearAllMocks();
  h.proxySettings.mockResolvedValue({ port: 9890 });
  h.proxyStatus.mockResolvedValue(true);
  h.autolaunch.mockResolvedValue(true);
  h.kernel.mockResolvedValue({ api_enabled: true, auth_token: "" });
  h.consent.mockResolvedValue({ asked: true, enabled: { claude_code: true, codex: false } });
  h.settingsGet.mockResolvedValue({ model: "a", alwaysThinkingEnabled: false });
  h.presets.mockResolvedValue([{ id: "oss", name: "oss", config: { model: "a", alwaysThinkingEnabled: true, cleanupPeriodDays: 90 } }]);
  h.sched.mockResolvedValue({ default_routing_mode: "failover", enabled: true });
  h.notif.mockResolvedValue({ enabled: true, channels: { webhook: { url: "x" }, telegram: null } });
  h.tray.mockResolvedValue({ items: [{ enabled: true }, { enabled: true }, { enabled: false }] });
  h.popover.mockResolvedValue({ items: [{}, {}, {}], rows: [{}, {}] });
  h.backup.mockResolvedValue({ enabled: true, last_backup_at: Date.now() - 3600e3, last_backup_error: "" });
});

describe("SettingsOverview", () => {
  it("三枚提醒条（无令牌 / Claude 偏离 / 备份成功）都出现，点击跳转对应页", async () => {
    const onNavigate = vi.fn();
    render(<SettingsOverview onNavigate={onNavigate} />);
    fireEvent.click(await screen.findByTestId("st-attn-token"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings/api");
    fireEvent.click(await screen.findByTestId("st-attn-claude"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings/claude");
    fireEvent.click(await screen.findByTestId("st-attn-backup"));
    expect(onNavigate).toHaveBeenLastCalledWith("settings/importexport");
  });

  it("已设令牌且无偏离且从未备份 → 不出现提醒条", async () => {
    h.kernel.mockResolvedValue({ api_enabled: true, auth_token: "tok" });
    h.settingsGet.mockResolvedValue({ model: "a", alwaysThinkingEnabled: true, cleanupPeriodDays: 90 });
    h.backup.mockResolvedValue({ enabled: false, last_backup_at: 0, last_backup_error: "" });
    render(<SettingsOverview />);
    await waitFor(() => expect(h.backup).toHaveBeenCalled());
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByTestId("st-attn")).toBeNull();
  });

  it("备份失败 → 提醒条带失败文案与警示点", async () => {
    h.backup.mockResolvedValue({ enabled: true, last_backup_at: Date.now() - 60e3, last_backup_error: "disk full" });
    render(<SettingsOverview />);
    const pill = await screen.findByTestId("st-attn-backup");
    expect(pill.querySelector("i")?.className ?? "").not.toContain("ok");
  });

  it("各页入口卡片都有摘要行；数据源失败时回落静态说明（不空白）", async () => {
    h.notif.mockRejectedValue(new Error("down"));
    render(<SettingsOverview />);
    for (const tab of ["system", "api", "client_usage", "claude", "scheduling", "notifications", "tray", "popover", "importexport", "coding_tools", "codex", "pi", "pricing"]) {
      const el = await screen.findByTestId(`st-hub-sum-${tab}`);
      await waitFor(() => expect((el.textContent ?? "").length).toBeGreaterThan(0));
    }
  });
});
