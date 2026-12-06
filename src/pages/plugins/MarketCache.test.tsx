// 市场清单缓存的界面：离线提示与强制刷新（市场页、清单页）。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";

const market = vi.hoisted(() => ({
  list: vi.fn(),
  plugins: vi.fn(),
  catalogAll: vi.fn(),
  refresh: vi.fn(),
}));
vi.mock("../../services/api/pluginMarket", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../services/api/pluginMarket")>()),
  pluginMarketApi: market,
}));
const pkgs = vi.hoisted(() => ({ list: vi.fn() }));
vi.mock("../../services/api/pluginPackages", () => ({ pluginPackagesApi: pkgs }));

import { CatalogTab } from "./CatalogTab";
import { MarketsTab } from "./MarketsTab";

const MARKET = (over: Record<string, unknown> = {}) => ({
  id: "official", index_url: "https://example.test/index.json", builtin: true, name: null, description: null,
  key_source: "official", plugin_count: 1, error: null, offline: false, ...over,
});

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  market.refresh.mockResolvedValue(1);
  market.plugins.mockResolvedValue([]);
  market.catalogAll.mockResolvedValue({ rows: [], errors: [], offline_markets: [] });
  pkgs.list.mockResolvedValue([]);
});

describe("MarketsTab 缓存提示", () => {
  it("清单取自旧缓存的市场显示离线标记，新鲜的不显示", async () => {
    market.list.mockResolvedValue([MARKET({ offline: true }), MARKET({ id: "m2", builtin: false, index_url: "https://b.test/i.json" })]);
    render(<MarketsTab detailId={undefined} reloadKey={0} onOpen={() => {}} onBack={() => {}} onChanged={() => {}} />);
    expect(await screen.findByTestId("market-offline-official")).toBeTruthy();
    expect(screen.queryByTestId("market-offline-m2")).toBeNull();
  });

  it("详情页离线时给出说明", async () => {
    market.list.mockResolvedValue([MARKET({ offline: true })]);
    render(<MarketsTab detailId="official" reloadKey={0} onOpen={() => {}} onBack={() => {}} onChanged={() => {}} />);
    expect(await screen.findByTestId("market-detail-offline")).toBeTruthy();
  });

  it("刷新按钮先让缓存过期，再重读市场列表", async () => {
    market.list.mockResolvedValue([MARKET()]);
    render(<MarketsTab detailId={undefined} reloadKey={0} onOpen={() => {}} onBack={() => {}} onChanged={() => {}} />);
    await screen.findByTestId("market-card-official");
    expect(market.list).toHaveBeenCalledTimes(1);
    market.list.mockResolvedValue([MARKET({ offline: true })]);
    fireEvent.click(screen.getByTestId("markets-refresh"));
    await waitFor(() => expect(market.refresh).toHaveBeenCalledTimes(1));
    expect(await screen.findByTestId("market-offline-official")).toBeTruthy();
    expect(market.list).toHaveBeenCalledTimes(2);
  });
});

describe("CatalogTab 缓存提示", () => {
  it("有市场取自旧缓存时顶部提示非最新", async () => {
    market.list.mockResolvedValue([MARKET({ offline: true })]);
    market.catalogAll.mockResolvedValue({ rows: [], errors: [], offline_markets: ["official"] });
    render(<CatalogTab reloadKey={0} onInstalled={() => {}} />);
    expect(await screen.findByTestId("catalog-offline")).toBeTruthy();
  });

  it("全部新鲜时不提示", async () => {
    market.list.mockResolvedValue([MARKET()]);
    render(<CatalogTab reloadKey={0} onInstalled={() => {}} />);
    await screen.findByTestId("catalog-tab");
    await waitFor(() => expect(market.catalogAll).toHaveBeenCalled());
    expect(screen.queryByTestId("catalog-offline")).toBeNull();
  });

  it("刷新按钮绕过有效期重读清单", async () => {
    market.list.mockResolvedValue([MARKET()]);
    render(<CatalogTab reloadKey={0} onInstalled={() => {}} />);
    await waitFor(() => expect(market.catalogAll).toHaveBeenCalledTimes(1));
    fireEvent.click(screen.getByTestId("catalog-refresh"));
    await waitFor(() => expect(market.refresh).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(market.catalogAll).toHaveBeenCalledTimes(2));
  });
});
