// updater service 契约：downloadUpdate() 走 desktop_update_download 并按 update-progress 事件回调进度，installUpdate() 走 desktop_update_install；
// 排空与重启走内核命令 update_begin_drain / update_relaunch_when_drained。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { abortDrain, beginDrain, checkForUpdateManual, downloadUpdate, installUpdate, relaunchWhenDrained } from "./updater";
import { mockDesktop, emitDesktop } from "../test/desktopMock";

const invokeMock = vi.fn();

beforeEach(() => {
  invokeMock.mockReset();
  mockDesktop((cmd) => invokeMock(cmd));
});

describe("updater service", () => {
  it("checkForUpdateManual 返回外壳给的版本信息", async () => {
    const update = { version: "9.9.9", current_version: "1.0.0", date: null, body: "notes" };
    invokeMock.mockResolvedValue(update);
    await expect(checkForUpdateManual()).resolves.toEqual(update);
    expect(invokeMock).toHaveBeenLastCalledWith("desktop_update_check");
  });

  it("下载期间回调进度，不安装不排空不重启；结束后不再收进度", async () => {
    invokeMock.mockImplementation(() => {
      emitDesktop("update-progress", { event: "Started", data: { contentLength: 10 } });
      emitDesktop("update-progress", { event: "Progress", data: { chunkLength: 3 } });
      emitDesktop("update-progress", { event: "Progress", data: { chunkLength: 4 } });
      emitDesktop("update-progress", { event: "Finished" });
    });
    const progress = vi.fn();

    await downloadUpdate(progress);
    emitDesktop("update-progress", { event: "Progress", data: { chunkLength: 1 } });
    expect(progress.mock.calls).toEqual([[0, 10], [3, 10], [7, 10], [7, 10]]);
    expect(invokeMock.mock.calls).toEqual([["desktop_update_download"]]);
  });

  it("installUpdate 走 desktop_update_install", async () => {
    invokeMock.mockResolvedValue(null);
    await installUpdate();
    expect(invokeMock.mock.calls).toEqual([["desktop_update_install"]]);
  });

  it("beginDrain / relaunchWhenDrained 走内核排空命令", async () => {
    invokeMock.mockResolvedValue(true);
    await expect(beginDrain()).resolves.toBe(true);
    expect(invokeMock).toHaveBeenLastCalledWith("update_begin_drain");
    invokeMock.mockResolvedValue(undefined);
    await relaunchWhenDrained();
    expect(invokeMock).toHaveBeenLastCalledWith("update_relaunch_when_drained");
    invokeMock.mockResolvedValue(false);
    await expect(abortDrain()).resolves.toBe(false);
    expect(invokeMock).toHaveBeenLastCalledWith("update_abort_drain");
  });

  it("下载或验签失败时抛出原因，不排空", async () => {
    invokeMock.mockRejectedValue("signature invalid");

    await expect(downloadUpdate()).rejects.toBe("signature invalid");
    expect(invokeMock.mock.calls).toEqual([["desktop_update_download"]]);
  });
});
