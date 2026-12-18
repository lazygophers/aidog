// 插件页：市场、官方目录与内置来源的包各一个自动更新开关；侧载包没有开关。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, testI18n, waitFor } from "../test/render";

const api = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn(), uninstallPreview: vi.fn(), uninstall: vi.fn(), setEnabled: vi.fn() }));
vi.mock("../services/api/pluginPackages", () => ({ pluginPackagesApi: api }));
const market = vi.hoisted(() => ({
  list: vi.fn(), catalogAll: vi.fn(), updatesAvailable: vi.fn(), autoUpdateList: vi.fn(), autoUpdateSet: vi.fn(),
}));
vi.mock("../services/api/pluginMarket", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/pluginMarket")>()),
  pluginMarketApi: market,
}));

import { PluginPackages } from "./PluginPackages";

const pkg = (id: string, install_source: string) => ({
  id, version: "1.0.0", official: false, trusted: false, enabled: true, install_source,
  installed_at: 1764500000, platforms: [`${id}/a`], pending: [],
});

beforeEach(() => {
  testI18n.addResourceBundle("zh-Hans", "translation", { plugins: { pkgAutoUpdateError: "AUTO FAIL " } }, true, true);
  vi.clearAllMocks();
  api.list.mockResolvedValue([
    pkg("mkt", "market"), pkg("cat", "official_catalog"), pkg("bi", "builtin"), pkg("side", "sideload"),
  ]);
  market.updatesAvailable.mockResolvedValue([]);
  market.autoUpdateList.mockResolvedValue(["cat"]);
  market.autoUpdateSet.mockResolvedValue(undefined);
});

describe("PluginPackages 逐包自动更新开关", () => {
  it("市场、官方目录与内置包有开关，侧载包没有；开着的包显示开，其余显示关", async () => {
    render(<PluginPackages />);
    const cat = await screen.findByTestId("pkg-auto-update-cat");
    await waitFor(() => expect(cat.getAttribute("data-state")).toBe("checked"));
    expect(screen.getByTestId("pkg-auto-update-mkt").getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByTestId("pkg-auto-update-bi").getAttribute("data-state")).toBe("unchecked");
    expect(screen.queryByTestId("pkg-auto-update-side")).toBeNull();
  });

  it("点开关只写该包，不触发打开详情；写入失败回滚并提示", async () => {
    const onOpen = vi.fn();
    render(<PluginPackages onOpen={onOpen} />);
    const sw = await screen.findByTestId("pkg-auto-update-mkt");
    fireEvent.click(sw);
    await waitFor(() => expect(market.autoUpdateSet).toHaveBeenCalledWith("mkt", true));
    expect(sw.getAttribute("data-state")).toBe("checked");
    expect(onOpen).not.toHaveBeenCalled();
    market.autoUpdateSet.mockRejectedValueOnce("boom");
    fireEvent.click(sw);
    await waitFor(() => expect(sw.getAttribute("data-state")).toBe("checked"));
    expect((await screen.findByTestId("pkg-toggle-error")).textContent).toContain("AUTO FAIL");
  });

  it("读取开关列表失败时照常显示，开关按关", async () => {
    market.autoUpdateList.mockRejectedValue("boom");
    render(<PluginPackages />);
    const sw = await screen.findByTestId("pkg-auto-update-cat");
    await waitFor(() => expect(market.autoUpdateList).toHaveBeenCalled());
    expect(sw.getAttribute("data-state")).toBe("unchecked");
  });
});
