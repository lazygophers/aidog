import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, testI18n, waitFor } from "../../test/render";

const api = vi.hoisted(() => ({ cacheClear: vi.fn() }));
vi.mock("../../services/api/pluginMarket", () => ({ pluginMarketApi: api }));

import { PluginSettingsSection } from "./PluginSettingsSection";

beforeEach(() => {
  // 测试用 i18n 没有译文表：补带插值的几条，才能断言数字和原因被带出来。
  testI18n.addResourceBundle(
    "zh-Hans",
    "translation",
    { plugins: { cache: { cleared: "CLEARED {{index}}/{{versions}}/{{size}}", clearFailed: "CLEAR {{message}}" } } },
    true,
    true,
  );
  vi.clearAllMocks();
});

describe("PluginSettingsSection", () => {
  it("清理按钮显示清掉的清单数、旧版本数和体积", async () => {
    api.cacheClear.mockResolvedValue({ index_entries: 2, retired_versions: 3, bytes: 2048 });
    render(<PluginSettingsSection />);
    fireEvent.click(await screen.findByTestId("plugin-cache-clear"));
    fireEvent.click(await screen.findByTestId("plugin-cache-confirm"));
    const message = await screen.findByTestId("plugin-cache-message");
    expect(message.textContent).toBe("CLEARED 2/3/2.0 KB");
    expect(message.getAttribute("role")).toBe("status");
    expect(api.cacheClear).toHaveBeenCalledTimes(1);
  });

  it("清理失败时提示原因", async () => {
    api.cacheClear.mockRejectedValue("disk busy");
    render(<PluginSettingsSection />);
    fireEvent.click(await screen.findByTestId("plugin-cache-clear"));
    fireEvent.click(await screen.findByTestId("plugin-cache-confirm"));
    expect((await screen.findByTestId("plugin-cache-message")).textContent).toContain("disk busy");
  });

  it("点「清理」先弹确认：取消不调接口，确认才清理", async () => {
    api.cacheClear.mockResolvedValue({ index_entries: 1, retired_versions: 0, bytes: 0 });
    render(<PluginSettingsSection />);
    fireEvent.click(await screen.findByTestId("plugin-cache-clear"));
    expect(await screen.findByTestId("plugin-cache-confirm-dialog")).toBeTruthy();
    expect(api.cacheClear).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("plugin-cache-confirm-cancel"));
    await waitFor(() => expect(screen.queryByTestId("plugin-cache-confirm-dialog")).toBeNull());
    expect(api.cacheClear).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("plugin-cache-clear"));
    fireEvent.click(await screen.findByTestId("plugin-cache-confirm"));
    await waitFor(() => expect(api.cacheClear).toHaveBeenCalledTimes(1));
  });
});
