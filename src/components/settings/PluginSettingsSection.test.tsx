import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, testI18n, waitFor } from "../../test/render";

const api = vi.hoisted(() => ({ autoUpdateGet: vi.fn(), autoUpdateSet: vi.fn(), cacheClear: vi.fn() }));
vi.mock("../../services/api/pluginMarket", () => ({ pluginMarketApi: api }));

import { PluginSettingsSection } from "./PluginSettingsSection";

beforeEach(() => {
  // 测试用 i18n 没有译文表：补带插值的几条，才能断言数字和原因被带出来。
  testI18n.addResourceBundle(
    "zh-Hans",
    "translation",
    { plugins: { cache: { saveFailed: "SAVE {{message}}", cleared: "CLEARED {{index}}/{{versions}}/{{size}}", clearFailed: "CLEAR {{message}}" } } },
    true,
    true,
  );
  vi.clearAllMocks();
  api.autoUpdateGet.mockResolvedValue(false);
  api.autoUpdateSet.mockResolvedValue(undefined);
});

describe("PluginSettingsSection", () => {
  it("自动更新开关缺省关，读到开则显示开", async () => {
    api.autoUpdateGet.mockResolvedValue(true);
    render(<PluginSettingsSection />);
    await waitFor(() => expect(screen.getByTestId("plugin-auto-update").getAttribute("data-state")).toBe("checked"));
  });

  it("切换开关写入后端；写入失败回滚并提示", async () => {
    render(<PluginSettingsSection />);
    const sw = await screen.findByTestId("plugin-auto-update");
    await waitFor(() => expect((sw as HTMLButtonElement).disabled).toBe(false));
    fireEvent.click(sw);
    await waitFor(() => expect(api.autoUpdateSet).toHaveBeenCalledWith(true));
    expect(sw.getAttribute("data-state")).toBe("checked");
    api.autoUpdateSet.mockRejectedValueOnce("boom");
    fireEvent.click(sw);
    await waitFor(() => expect(sw.getAttribute("data-state")).toBe("checked"));
    expect((await screen.findByTestId("plugin-cache-message")).textContent).toContain("boom");
  });

  it("清理按钮显示清掉的清单数、旧版本数和体积", async () => {
    api.cacheClear.mockResolvedValue({ index_entries: 2, retired_versions: 3, bytes: 2048 });
    render(<PluginSettingsSection />);
    fireEvent.click(await screen.findByTestId("plugin-cache-clear"));
    const message = await screen.findByTestId("plugin-cache-message");
    expect(message.textContent).toBe("CLEARED 2/3/2.0 KB");
    expect(message.getAttribute("role")).toBe("status");
    expect(api.cacheClear).toHaveBeenCalledTimes(1);
  });

  it("清理失败时提示原因", async () => {
    api.cacheClear.mockRejectedValue("disk busy");
    render(<PluginSettingsSection />);
    fireEvent.click(await screen.findByTestId("plugin-cache-clear"));
    expect((await screen.findByTestId("plugin-cache-message")).textContent).toContain("disk busy");
  });
});
