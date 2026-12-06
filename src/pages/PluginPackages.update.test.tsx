// 插件页：启动检查记录的可更新插件显示「有更新」标记。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, testI18n, waitFor } from "../test/render";

const api = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn(), uninstallPreview: vi.fn(), uninstall: vi.fn(), setEnabled: vi.fn() }));
vi.mock("../services/api/pluginPackages", () => ({ pluginPackagesApi: api }));
const market = vi.hoisted(() => ({ list: vi.fn(), catalogAll: vi.fn(), updatesAvailable: vi.fn() }));
vi.mock("../services/api/pluginMarket", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/pluginMarket")>()),
  pluginMarketApi: market,
}));

import { PluginPackages } from "./PluginPackages";

const pkg = (id: string) => ({
  id, version: "1.0.0", official: false, trusted: false, enabled: true, install_source: "market",
  installed_at: 1764500000, platforms: [`${id}/a`], pending: [],
});

beforeEach(() => {
  // 测试用 i18n 没有译文表：补一条带插值的，才能断言版本号被带出来。
  testI18n.addResourceBundle("zh-Hans", "translation", { plugins: { pkgUpdateAvailable: "UPDATE {{version}}" } }, true, true);
  vi.clearAllMocks();
  api.list.mockResolvedValue([pkg("acme"), pkg("other")]);
});

describe("PluginPackages 有更新标记", () => {
  it("只给可更新的包显示标记和最新版本号", async () => {
    market.updatesAvailable.mockResolvedValue([
      { package_id: "acme", installed_version: "1.0.0", latest_version: "2.3.0", market_id: "official" },
    ]);
    render(<PluginPackages />);
    const badge = await screen.findByTestId("pkg-update-acme");
    expect(badge.textContent).toBe("UPDATE 2.3.0");
    expect(screen.queryByTestId("pkg-update-other")).toBeNull();
  });

  it("读取可更新列表失败时照常显示列表，不显示标记", async () => {
    market.updatesAvailable.mockRejectedValue("boom");
    render(<PluginPackages />);
    await screen.findByTestId("pkg-row-acme");
    await waitFor(() => expect(market.updatesAvailable).toHaveBeenCalled());
    expect(screen.queryByTestId("pkg-update-acme")).toBeNull();
  });
});
