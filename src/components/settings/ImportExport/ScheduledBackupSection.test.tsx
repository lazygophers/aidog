// 定时备份状态的事件驱动刷新：backup-completed → 重拉设置；隐藏期间跳过，恢复可见补拉。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "../../../test/render";

const api = vi.hoisted(() => ({ get: vi.fn(), set: vi.fn(), runNow: vi.fn(), listen: vi.fn() }));
vi.mock("../../../services/api", () => ({ backupApi: api }));
vi.mock("../../../services/platform", () => ({ revealItemInDir: vi.fn(async () => {}), canRevealItemInDir: () => false }));
vi.mock("../../../services/transport", () => ({ listen: api.listen }));

let onBackupCompleted: (() => void) | undefined;

import { ScheduledBackupSection } from "./ScheduledBackupSection";

const SETTINGS = { enabled: true, interval_hours: 6, retention_days: 7, last_backup_at: 1700000000000, last_backup_error: "" };

function setHidden(v: boolean) {
  Object.defineProperty(document, "hidden", { value: v, configurable: true });
  Object.defineProperty(document, "visibilityState", { value: v ? "hidden" : "visible", configurable: true });
}

beforeEach(() => {
  vi.clearAllMocks();
  api.get.mockResolvedValue(SETTINGS);
  api.set.mockResolvedValue(SETTINGS);
  api.runNow.mockResolvedValue({ ok: true, path: "/tmp/x.aidogx" });
  onBackupCompleted = undefined;
  api.listen.mockImplementation((_event: string, handler: () => void) => {
    onBackupCompleted = handler;
    return Promise.resolve(() => {});
  });
  setHidden(false);
});

describe("ScheduledBackupSection", () => {
  it("backup-completed 后重拉设置", async () => {
    render(<ScheduledBackupSection />);
    await screen.findByText(/settings.backup.lastBackup/);
    await waitFor(() => expect(onBackupCompleted).toBeDefined());
    await act(async () => onBackupCompleted?.());
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
  });

  it("隐藏期间事件不重拉，恢复可见补拉一次", async () => {
    render(<ScheduledBackupSection />);
    await screen.findByText(/settings.backup.lastBackup/);
    await waitFor(() => expect(onBackupCompleted).toBeDefined());
    setHidden(true);
    await act(async () => onBackupCompleted?.());
    expect(api.get).toHaveBeenCalledTimes(1);
    setHidden(false);
    await act(async () => { document.dispatchEvent(new Event("visibilitychange")); });
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    setHidden(false);
  });

  it("立即备份成功后刷新 last_backup_at", async () => {
    render(<ScheduledBackupSection />);
    fireEvent.click(await screen.findByText(/settings.backup.runNow/));
    await waitFor(() => expect(api.runNow).toHaveBeenCalled());
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    // 备份成功后出现「复制路径」按钮（canReveal=false 分支），点击触发 reveal
    fireEvent.click(await screen.findByText(/settings.backup.copyPath/));
    const { revealItemInDir } = await import("../../../services/platform");
    expect(vi.mocked(revealItemInDir)).toHaveBeenCalledWith("/tmp/x.aidogx");
  });

  it("开关关闭走 patch：set 保存成功 / 失败写入错误提示", async () => {
    render(<ScheduledBackupSection />);
    const sw = await screen.findByRole("switch");
    fireEvent.click(sw);
    await waitFor(() => expect(api.set).toHaveBeenCalledWith(expect.objectContaining({ enabled: false })));
    // 失败分支：set reject → msg 提示
    api.set.mockRejectedValueOnce(new Error("save-boom"));
    fireEvent.click(screen.getByRole("switch"));
    await waitFor(() => expect(screen.getByText(/save-boom/)).toBeInTheDocument());
  });

  it("间隔输入与快捷预设都触发 patch", async () => {
    render(<ScheduledBackupSection />);
    const interval = await screen.findByDisplayValue("6");
    fireEvent.change(interval, { target: { value: "12" } });
    await waitFor(() => expect(api.set).toHaveBeenCalledWith(expect.objectContaining({ interval_hours: 12 })));
    fireEvent.click(screen.getByRole("button", { name: "settings.backup.presetWeekly" }));
    await waitFor(() => expect(api.set).toHaveBeenCalledWith(expect.objectContaining({ interval_hours: 168 })));
  });

  it("保留天数输入夹取 1-90 并 patch", async () => {
    render(<ScheduledBackupSection />);
    const retention = await screen.findByDisplayValue("7");
    fireEvent.change(retention, { target: { value: "999" } });
    await waitFor(() => expect(api.set).toHaveBeenCalledWith(expect.objectContaining({ retention_days: 90 })));
    fireEvent.change(retention, { target: { value: "abc" } });
    await waitFor(() => expect(api.set).toHaveBeenCalledWith(expect.objectContaining({ retention_days: 7 })));
  });

  it("立即备份失败（ok=false / 抛错）都显示失败提示", async () => {
    api.runNow.mockResolvedValueOnce({ ok: false, error: "disk-full" });
    render(<ScheduledBackupSection />);
    fireEvent.click(await screen.findByText(/settings.backup.runNow/));
    await waitFor(() => expect(screen.getByText("disk-full")).toBeInTheDocument());
    api.runNow.mockRejectedValueOnce(new Error("invoke-boom"));
    fireEvent.click(screen.getByText(/settings.backup.runNow/));
    await waitFor(() => expect(screen.getByText(/invoke-boom/)).toBeInTheDocument());
    // 无 error 字段的 ok=false 用默认文案
    api.runNow.mockResolvedValueOnce({ ok: false });
    fireEvent.click(screen.getByText(/settings.backup.runNow/));
    await waitFor(() => expect(screen.getByText("settings.backup.failed")).toBeInTheDocument());
  });
});
