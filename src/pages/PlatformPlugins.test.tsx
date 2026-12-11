import { beforeEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter, useLocation } from "react-router";
import { act, fireEvent, render, screen, waitFor } from "../test/render";

const market = vi.hoisted(() => ({
  list: vi.fn(),
  add: vi.fn(),
  remove: vi.fn(),
  plugins: vi.fn(),
  catalogAll: vi.fn(),
  install: vi.fn(),
  preview: vi.fn(),
  refresh: vi.fn(),
}));
vi.mock("../services/api/pluginMarket", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/pluginMarket")>()),
  pluginMarketApi: market,
}));
const pkgs = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn(), setEnabled: vi.fn(), uninstallPreview: vi.fn(), uninstall: vi.fn() }));
vi.mock("../services/api/pluginPackages", () => ({ pluginPackagesApi: pkgs }));
const side = vi.hoisted(() => ({ inspect: vi.fn(), installPath: vi.fn(), installUrl: vi.fn(), addAuthor: vi.fn(), listAuthors: vi.fn(), removeAuthor: vi.fn() }));
vi.mock("../services/api/sideload", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/sideload")>()),
  sideloadApi: side,
}));

import { PlatformPlugins } from "./PlatformPlugins";

// 内置工作台开关测试：截获 workbench_enabled_set / _get。
const workbench = vi.hoisted(() => ({ get: vi.fn(), set: vi.fn() }));
vi.mock("../services/transport", () => ({
  invoke: vi.fn((cmd: string, args?: Record<string, unknown>) => {
    if (cmd === "workbench_enabled_get") return workbench.get();
    if (cmd === "workbench_enabled_set") return workbench.set(args?.enabled);
    return Promise.reject(new Error(`unexpected invoke ${cmd}`));
  }),
  listen: vi.fn(async () => () => {}),
}));

const MARKETS = [
  { id: "official", index_url: "https://example.test/official.json", builtin: true, name: null, description: null, key_source: "official", plugin_count: 2, error: null },
  { id: "m1abc", index_url: "https://third.test/index.json", builtin: false, name: { "zh-Hans": "第三方", "en-US": "Third" }, description: null, key_source: "none", plugin_count: 1, error: null },
];
const row = (over: Record<string, unknown>) => ({
  market_id: "official", id: "alpha", version: "1.0.0", name: null, description: null, author: null, verify: "official",
  installed_version: null, installed_source: null, installed_market_id: null, ...over,
});
const ROWS = [
  row({ id: "alpha", name: "Alpha Tool", description: "does alpha" }),
  row({ market_id: "m1abc", id: "beta", verify: "sha256_only", name: { "zh-Hans": "贝塔", "en-US": "Beta" } }),
  row({ id: "gamma", installed_version: "0.9.0", installed_source: "sideload" }),
];

function Probe() {
  return <div data-testid="loc">{useLocation().pathname}</div>;
}
const renderAt = (path: string) =>
  render(<MemoryRouter initialEntries={[path]}><Probe /><PlatformPlugins /></MemoryRouter>);

beforeEach(() => {
  vi.clearAllMocks();
  localStorage.clear();
  workbench.get.mockResolvedValue(true);
  workbench.set.mockResolvedValue(undefined);
  market.list.mockResolvedValue(MARKETS);
  market.catalogAll.mockResolvedValue({ rows: ROWS, errors: [{ market_id: "m1abc", message: "boom" }] });
  market.plugins.mockImplementation(async (id: string) => ROWS.filter((r) => r.market_id === id));
  market.install.mockResolvedValue({ package_id: "alpha", version: "1.0.0" });
  market.preview.mockResolvedValue({
    id: "alpha", version: "1.0.0", name: "Alpha Tool", description: "d", author: "me", verify: "official",
    permissions: ["network", "fs.read"], platforms: ["alpha/one", "alpha/two"], installed_relation: "not_installed", installed_version: null,
  });
  side.listAuthors.mockResolvedValue([]);
  pkgs.list.mockResolvedValue([]);
});

const loc = () => screen.getByTestId("loc").textContent;
const tabTrigger = async (id: string) => {
  const t = await screen.findByTestId(`plugins-tab-${id}`);
  fireEvent.mouseDown(t, { button: 0 });
  fireEvent.click(t);
};

describe("PlatformPlugins 路由", () => {
  it("内置工作台行：只有开关无卸载，切换调 workbench_enabled_set 并回读对齐", async () => {
    workbench.get.mockResolvedValue(true);
    workbench.set.mockResolvedValue(undefined);
    const pkg = (id: string, install_source: string) => ({
      id, version: "1.0.0", official: false, install_source, trusted: false, enabled: true,
      installed_at: 0n, platforms: [], pending: [],
    });
    pkgs.list.mockResolvedValue([pkg("zhipu", "builtin")]);
    render(
      <MemoryRouter initialEntries={["/platform-plugins"]}>
        <Probe />
        <PlatformPlugins workbenchEnabled={true} onWorkbenchChanged={() => {}} />
      </MemoryRouter>,
    );
    const row = await screen.findByTestId("pkg-row-workbench");
    // 本文件不初始化 i18n，断言文案键而非译文。
    expect(row).toHaveTextContent("nav.section.workbench");
    expect(row).toHaveTextContent("plugins.sourceBuiltin");
    const sw = screen.getByTestId("workbench-plugin-enabled");
    expect(sw.getAttribute("data-state")).toBe("checked");
    // 行内只有开关与「详情」两个按钮，无卸载。
    expect(row.querySelectorAll("button")).toHaveLength(2);
    expect(screen.getByTestId("pkg-open-workbench")).toBeTruthy();
    fireEvent.click(sw);
    await waitFor(() => expect(workbench.set).toHaveBeenCalledWith(false));
    // set 成功后回读一次对齐（SSE 丢事件兜底）；初始态由 prop 传入，不再另发 get。
    await waitFor(() => expect(workbench.get).toHaveBeenCalledTimes(1));
  });

  it("内置工作台详情：列出七个模块，无卸载按钮", async () => {
    const pkg = (id: string, install_source: string) => ({
      id, version: "1.0.0", official: false, install_source, trusted: false, enabled: true,
      installed_at: 0n, platforms: [], pending: [],
    });
    pkgs.list.mockResolvedValue([pkg("zhipu", "builtin")]);
    renderAt("/platform-plugins/installed/workbench");
    await screen.findByTestId("pkg-detail-workbench");
    for (const m of ["sessions", "skills", "mcp", "subagents", "variables", "plugins", "tools"]) {
      expect(screen.getByTestId(`wb-module-${m}`)).toBeTruthy();
    }
    expect(screen.queryByTestId("pkg-uninstall")).toBeNull();
    expect(screen.getByTestId("pkg-detail-origin").textContent).toBe("plugins.sourceBuiltin");
  });

  it("无 tab 段 replace 到 installed", async () => {
    renderAt("/platform-plugins");
    await waitFor(() => expect(loc()).toBe("/platform-plugins/installed"));
    expect(screen.getByTestId("plugins-tab-installed").getAttribute("aria-selected")).toBe("true");
  });

  it("旧 catalog 深链并入插件市场 tab：来源市场与可用插件同页", async () => {
    renderAt("/platform-plugins/catalog");
    await screen.findByTestId("catalog-tab");
    await screen.findByTestId("markets-tab");
    expect(screen.getByTestId("plugins-tab-markets").getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByTestId("plugins-tab-catalog")).toBeNull();
  });

  it("点 tab 切换写进网址", async () => {
    renderAt("/platform-plugins/installed");
    await tabTrigger("markets");
    await waitFor(() => expect(loc()).toBe("/platform-plugins/markets"));
    await screen.findByTestId("markets-tab");
  });
});

describe("PlatformPlugins 插件清单", () => {
  it("按名称 / id / 说明搜索，标市场与验真，禁用已从别处安装的行", async () => {
    renderAt("/platform-plugins/catalog");
    await screen.findByTestId("market-row-official:alpha");
    expect(screen.getByTestId("market-row-market-m1abc:beta").textContent).toBe("第三方");
    expect(screen.getByTestId("market-row-verify-m1abc:beta").textContent).toBe("plugins.market.verify.sha256_only");
    expect(screen.getByTestId("catalog-market-error-m1abc").textContent).toContain("plugins.market.fetchFailed");
    expect(screen.getByTestId("market-install-official:gamma")).toBeDisabled();
    expect(screen.getByTestId("market-row-blocked-official:gamma").textContent).toContain("plugins.market.installedFrom");

    fireEvent.change(screen.getByTestId("catalog-search"), { target: { value: "does alpha" } });
    expect(screen.queryByTestId("market-row-m1abc:beta")).toBeNull();
    expect(screen.getByTestId("market-row-official:alpha")).toBeTruthy();
    fireEvent.change(screen.getByTestId("catalog-search"), { target: { value: "beta" } });
    expect(screen.getByTestId("market-row-m1abc:beta")).toBeTruthy();
    expect(screen.queryByTestId("market-row-official:alpha")).toBeNull();
  });

  it("分已安装 / 未安装两段：已安装含不在任何市场的包，未安装不重复列已装 id，搜索两段同时生效", async () => {
    const pkg = (id: string, install_source: string) => ({
      id, version: "1.0.0", official: false, install_source, trusted: false, enabled: true,
      installed_at: 0n, platforms: [], pending: [],
    });
    pkgs.list.mockResolvedValue([pkg("zhipu", "builtin"), pkg("alpha", "official_catalog")]);
    market.catalogAll.mockResolvedValue({
      rows: [row({ id: "alpha", name: "Alpha Tool", installed_version: "1.0.0", installed_source: "official_catalog", installed_market_id: "official" }),
        row({ market_id: "m1abc", id: "alpha", verify: "sha256_only", installed_version: "1.0.0", installed_source: "official_catalog", installed_market_id: "official" }),
        row({ market_id: "m1abc", id: "beta" })],
      errors: [],
    });
    renderAt("/platform-plugins/catalog");
    const installed = await screen.findByTestId("catalog-section-installed");
    const available = screen.getByTestId("catalog-section-available");
    await waitFor(() => expect(installed.querySelector('[data-testid="catalog-installed-only-zhipu"]')).toBeTruthy());
    expect(installed.querySelector('[data-testid="market-row-official:alpha"]')).toBeTruthy();
    expect(screen.queryByTestId("market-install-official:alpha")).toBeNull();
    expect(screen.queryByTestId("market-row-m1abc:alpha")).toBeNull();
    expect(available.querySelector('[data-testid="market-row-m1abc:beta"]')).toBeTruthy();
    expect(installed.querySelector('[data-testid="market-row-m1abc:beta"]')).toBeNull();

    fireEvent.change(screen.getByTestId("catalog-search"), { target: { value: "zhipu" } });
    expect(screen.getByTestId("catalog-installed-only-zhipu")).toBeTruthy();
    expect(screen.queryByTestId("market-row-official:alpha")).toBeNull();
    expect(screen.queryByTestId("market-row-m1abc:beta")).toBeNull();
  });

  it("安装调用 plugin_market_install", async () => {
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-official:alpha"));
    await screen.findByTestId("market-preview-permissions");
    fireEvent.click(await screen.findByTestId("market-install-confirm"));
    await waitFor(() => expect(market.install).toHaveBeenCalledWith("official", "alpha"));
  });

  it("确认框读出权限与将新增的平台，且预览用同一市场与插件 id", async () => {
    let finish!: (v: unknown) => void;
    market.preview.mockReturnValue(new Promise((r) => { finish = r; }));
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-official:alpha"));
    expect(await screen.findByTestId("market-preview-loading")).not.toBeNull();
    expect(screen.getByTestId("market-install-confirm")).toBeDisabled();
    finish({
      id: "alpha", version: "1.0.0", name: "Alpha Tool", description: "d", author: "me", verify: "official",
      permissions: ["network", "fs.read"], platforms: ["alpha/one", "alpha/two"], installed_relation: "not_installed", installed_version: null,
    });
    const perms = await screen.findByTestId("market-preview-permissions");
    expect(Array.from(perms.querySelectorAll("li")).map((li) => li.textContent)).toEqual(["network", "fs.read"]);
    const plats = screen.getByTestId("market-preview-platforms");
    expect(Array.from(plats.querySelectorAll("li")).map((li) => li.textContent)).toEqual(["alpha/one", "alpha/two"]);
    expect(screen.queryByTestId("market-preview-loading")).toBeNull();
    expect(market.preview).toHaveBeenCalledWith("official", "alpha");
    expect(screen.getByTestId("market-install-confirm")).not.toBeDisabled();
  });

  it("预览失败：显示错误并禁用确认安装", async () => {
    market.preview.mockRejectedValue("validation: SHA-256 mismatch");
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-official:alpha"));
    await screen.findByTestId("market-preview-error");
    expect(screen.queryByTestId("market-preview-permissions")).toBeNull();
    expect(screen.getByTestId("market-install-confirm")).toBeDisabled();
    fireEvent.click(screen.getByTestId("market-install-confirm"));
    expect(market.install).not.toHaveBeenCalled();
  });

  it("预览无权限无平台时显示空说明", async () => {
    market.preview.mockResolvedValue({
      id: "alpha", version: "1.0.0", name: "A", description: "d", author: "me", verify: "official",
      permissions: [], platforms: [], installed_relation: "not_installed", installed_version: null,
    });
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-official:alpha"));
    await screen.findByTestId("market-preview-permissions-empty");
    expect(screen.getByTestId("market-preview-platforms-empty")).not.toBeNull();
  });
});

describe("PlatformPlugins 插件市场", () => {
  it("官方带内置且无删除，第三方可删", async () => {
    renderAt("/platform-plugins/markets");
    await screen.findByTestId("market-card-official");
    expect(screen.getByTestId("market-builtin-official")).toBeTruthy();
    expect(screen.queryByTestId("market-remove-official")).toBeNull();
    expect(screen.getByTestId("market-remove-m1abc")).toBeTruthy();
    expect(screen.getByTestId("market-count-m1abc").textContent).toBe(String(MARKETS[1].plugin_count));
  });

  it("进详情写网址，详情列出该市场插件，返回回到列表", async () => {
    renderAt("/platform-plugins/markets");
    fireEvent.click(await screen.findByTestId("market-open-m1abc"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/markets/m1abc"));
    await screen.findByTestId("market-row-m1abc:beta");
    expect(screen.queryByTestId("market-row-official:alpha")).toBeNull();
    fireEvent.click(screen.getByTestId("market-detail-back"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/markets"));
  });

  it("详情深链直达", async () => {
    renderAt("/platform-plugins/markets/m1abc");
    await screen.findByTestId("market-row-m1abc:beta");
    expect(market.plugins).toHaveBeenCalledWith("m1abc");
  });
});

describe("PlatformPlugins 页头刷新", () => {
  it("刷新先让清单缓存过期，再让市场区块重读", async () => {
    market.refresh.mockResolvedValue(1);
    renderAt("/platform-plugins/markets");
    await screen.findByTestId("market-card-official");
    const before = market.list.mock.calls.length;
    fireEvent.click(screen.getByTestId("plugins-refresh"));
    await waitFor(() => expect(market.refresh).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(market.list.mock.calls.length).toBeGreaterThan(before));
    expect(market.catalogAll).toHaveBeenCalled();
  });
});

describe("PlatformPlugins 添加按钮", () => {
  const openMenu = async (itemId: string) => {
    fireEvent.click(await screen.findByTestId(itemId));
  };

  it("添加插件市场：提交地址与公钥", async () => {
    market.add.mockResolvedValue({ ...MARKETS[1], id: "new1" });
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-market");
    fireEvent.change(await screen.findByTestId("market-url"), { target: { value: " https://x.test/i.json " } });
    fireEvent.change(screen.getByTestId("market-pubkey"), { target: { value: "KEYB64" } });
    fireEvent.click(screen.getByTestId("market-add-submit"));
    await waitFor(() => expect(market.add).toHaveBeenCalledWith("https://x.test/i.json", "KEYB64"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/markets/new1"));
  });

  it("导入本地插件包：弹窗内检查 + 未受信禁用安装", async () => {
    side.inspect.mockResolvedValue({
      source: "/tmp/pkg", name: "acme", version: "1.0.0", author: "acme", description: "demo", permissions: [],
      protocols: [], known_protocols: [], official: false, trusted: false, author_fingerprint: "", sig_state: "unsigned", sha256: "ab".repeat(32),
    });
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-sideload");
    fireEvent.change(await screen.findByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    expect(screen.getByTestId("sideload-install")).toBeDisabled();
    expect(side.inspect).toHaveBeenCalledWith("/tmp/pkg");
  });
});

const pkgOf = (id: string, version = "1.0.0") => ({
  id, version, official: true, install_source: "official_catalog", trusted: false, enabled: true,
  installed_at: 0n, platforms: [], pending: [],
});
const BAD_MARKET = { id: "bad1", index_url: "https://broken.test/x.json", builtin: false, name: null, description: null, key_source: "none", plugin_count: null, error: "HTTP 404" };

describe("平台插件页评审修复", () => {
  it("F1/F17 页根带 dir，页内无重复的 h2 标题", async () => {
    renderAt("/platform-plugins/installed");
    const page = await screen.findByTestId("plugins-page");
    expect(page.getAttribute("dir")).toBe("ltr");
    expect(page.querySelector("h2")).toBeNull();
  });

  it("F2 页头直接放「添加插件市场」「从本地导入」两个按钮，不再是下拉菜单", async () => {
    renderAt("/platform-plugins/installed");
    expect((await screen.findByTestId("plugins-add-market")).tagName).toBe("BUTTON");
    expect(screen.getByTestId("plugins-add-sideload").tagName).toBe("BUTTON");
    expect(screen.queryByTestId("plugins-add")).toBeNull();
  });

  it("F3 验真等级是行首信任标识，带 data-verify", async () => {
    renderAt("/platform-plugins/catalog");
    await screen.findByTestId("market-row-official:alpha");
    expect(screen.getByTestId("market-row-verify-m1abc:beta").getAttribute("data-verify")).toBe("sha256_only");
    expect(screen.getByTestId("market-row-verify-official:alpha").className).toContain("ins-tag");
  });

  it("F4/F12 安装先弹确认；确认后本行显示安装中且只禁本行；成功后提示并可跳到 AI 平台", async () => {
    let done!: (v: unknown) => void;
    market.install.mockReturnValue(new Promise((r) => { done = r; }));
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-official:alpha"));
    await waitFor(() => expect(screen.queryByTestId("market-install-dialog")).not.toBeNull());
    expect(market.install).not.toHaveBeenCalled();
    await screen.findByTestId("market-preview-permissions");
    fireEvent.click(screen.getByTestId("market-install-confirm"));
    await waitFor(() => expect(screen.getByTestId("market-install-official:alpha").textContent).toBe("plugins.market.installing"));
    expect(screen.getByTestId("market-install-m1abc:beta")).not.toBeDisabled();
    done({ package_id: "alpha", version: "1.0.0" });
    await waitFor(() => expect(screen.queryByTestId("market-install-notice")).not.toBeNull());
    fireEvent.click(screen.getByTestId("market-install-goto-platforms"));
    await waitFor(() => expect(loc()).toBe("/platforms"));
  });

  it("F12 未签名插件必须勾选确认才能安装", async () => {
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-install-m1abc:beta"));
    await waitFor(() => expect(screen.queryByTestId("market-install-dialog")).not.toBeNull());
    expect(screen.getByTestId("market-install-confirm")).toBeDisabled();
    fireEvent.click(screen.getByTestId("market-install-ack"));
    await waitFor(() => expect(screen.getByTestId("market-install-confirm")).not.toBeDisabled());
    fireEvent.click(screen.getByTestId("market-install-confirm"));
    await waitFor(() => expect(market.install).toHaveBeenCalledWith("m1abc", "beta"));
  });

  it("F5 市场失败：写后果、可重试、数量未知不显示、无名称用域名", async () => {
    market.list.mockResolvedValue([...MARKETS, BAD_MARKET]);
    renderAt("/platform-plugins/markets");
    await screen.findByTestId("market-card-bad1");
    expect(screen.queryByTestId("market-error-impact-bad1")).not.toBeNull();
    expect(screen.queryByTestId("market-count-bad1")).toBeNull();
    expect(screen.getByTestId("market-name-bad1").textContent).toBe("broken.test");
    const before = market.list.mock.calls.length;
    fireEvent.click(screen.getByTestId("market-retry-bad1"));
    await waitFor(() => expect(market.list.mock.calls.length).toBeGreaterThan(before));
  });

  it("F14 移除市场先弹确认，确认后才调用", async () => {
    market.remove.mockResolvedValue(undefined);
    renderAt("/platform-plugins/markets");
    fireEvent.click(await screen.findByTestId("market-remove-m1abc"));
    await waitFor(() => expect(screen.queryByTestId("market-remove-dialog")).not.toBeNull());
    expect(market.remove).not.toHaveBeenCalled();
    fireEvent.click(screen.getByTestId("market-remove-confirm"));
    await waitFor(() => expect(market.remove).toHaveBeenCalledWith("m1abc"));
  });

  it("F13 加载态：清单与市场 tab 请求未返回时显示加载指示", async () => {
    market.catalogAll.mockReturnValue(new Promise(() => {}));
    renderAt("/platform-plugins/catalog");
    await waitFor(() => expect(screen.queryByTestId("catalog-loading")).not.toBeNull());
  });

  it("F13 市场 tab 加载态", async () => {
    market.list.mockReturnValue(new Promise(() => {}));
    renderAt("/platform-plugins/markets");
    await waitFor(() => expect(screen.queryByTestId("markets-loading")).not.toBeNull());
  });

  it("F13 搜索无结果显示专用文案并可清除", async () => {
    renderAt("/platform-plugins/catalog");
    await screen.findByTestId("market-row-official:alpha");
    fireEvent.change(screen.getByTestId("catalog-search"), { target: { value: "zzzz" } });
    expect(screen.queryByTestId("catalog-no-match")).not.toBeNull();
    fireEvent.click(screen.getByTestId("catalog-clear-search"));
    expect((screen.getByTestId("catalog-search") as HTMLInputElement).value).toBe("");
  });

  it("F13 清单为空 / 全部市场失败文案不同", async () => {
    market.catalogAll.mockResolvedValue({ rows: [], errors: [] });
    const a = renderAt("/platform-plugins/catalog");
    await waitFor(() => expect(screen.queryByTestId("catalog-empty-none")).not.toBeNull());
    expect(screen.queryByTestId("catalog-empty-failed")).toBeNull();
    a.unmount();
    market.catalogAll.mockResolvedValue({ rows: [], errors: [{ market_id: "official", message: "x" }] });
    renderAt("/platform-plugins/catalog");
    await waitFor(() => expect(screen.queryByTestId("catalog-empty-failed")).not.toBeNull());
    expect(screen.queryByTestId("catalog-empty-none")).toBeNull();
  });

  it("F21 有更新的行按钮写更新到哪个版本", async () => {
    pkgs.list.mockResolvedValue([pkgOf("alpha")]);
    market.catalogAll.mockResolvedValue({
      rows: [row({ id: "alpha", version: "2.0.0", installed_version: "1.0.0", installed_source: "official_catalog", installed_market_id: "official" })],
      errors: [],
    });
    renderAt("/platform-plugins/catalog");
    expect((await screen.findByTestId("market-install-official:alpha")).textContent).toBe("plugins.market.updateTo");
  });

  it("F22 已安装段有更新的置顶；可按验真等级与市场过滤", async () => {
    pkgs.list.mockResolvedValue([pkgOf("alpha"), pkgOf("delta")]);
    market.catalogAll.mockResolvedValue({
      rows: [
        row({ id: "alpha", installed_version: "1.0.0", installed_source: "official_catalog", installed_market_id: "official" }),
        row({ id: "delta", version: "2.0.0", installed_version: "1.0.0", installed_source: "official_catalog", installed_market_id: "official" }),
        row({ market_id: "m1abc", id: "beta", verify: "sha256_only" }),
        row({ id: "eps" }),
      ],
      errors: [],
    });
    renderAt("/platform-plugins/catalog");
    const installed = await screen.findByTestId("catalog-section-installed");
    await waitFor(() => expect(installed.querySelectorAll('[data-testid^="market-row-official:"]').length).toBe(2));
    expect(installed.querySelector('[data-testid^="market-row-official:"]')?.getAttribute("data-testid")).toBe("market-row-official:delta");
    const available = screen.getByTestId("catalog-section-available");
    fireEvent.click(screen.getByTestId("catalog-filter-verify-sha256_only"));
    expect(available.querySelector('[data-testid="market-row-official:eps"]')).toBeNull();
    expect(available.querySelector('[data-testid="market-row-m1abc:beta"]')).not.toBeNull();
    fireEvent.click(screen.getByTestId("catalog-filter-verify-all"));
    fireEvent.keyDown(screen.getByTestId("catalog-more"), { key: "Enter" });
    fireEvent.click(await screen.findByTestId("catalog-more-filter-market-official"));
    await act(async () => { await new Promise((r) => setTimeout(r, 10)); });
    expect(available.querySelector('[data-testid="market-row-m1abc:beta"]')).toBeNull();
    expect(available.querySelector('[data-testid="market-row-official:eps"]')).not.toBeNull();
  });

  it("F26 市场 tab 说明条可关闭且记住", async () => {
    const a = renderAt("/platform-plugins/markets");
    await screen.findByTestId("market-card-official");
    expect(screen.queryByTestId("market-intro")).not.toBeNull();
    fireEvent.click(screen.getByTestId("market-intro-dismiss"));
    expect(screen.queryByTestId("market-intro")).toBeNull();
    a.unmount();
    renderAt("/platform-plugins/markets");
    await screen.findByTestId("market-card-official");
    expect(screen.queryByTestId("market-intro")).toBeNull();
  });

  it("F6 添加市场：http 要勾选确认、地址无效禁提交、无公钥警示", async () => {
    renderAt("/platform-plugins/installed");
    fireEvent.click(await screen.findByTestId("plugins-add-market"));
    const url = await screen.findByTestId("market-url");
    expect(screen.queryByTestId("market-pubkey-warn")).not.toBeNull();
    fireEvent.change(url, { target: { value: "abc" } });
    expect(screen.queryByTestId("market-url-invalid")).not.toBeNull();
    expect(screen.getByTestId("market-add-submit")).toBeDisabled();
    fireEvent.change(url, { target: { value: "http://x.test/i.json" } });
    expect(screen.queryByTestId("market-url-http-warn")).not.toBeNull();
    expect(screen.getByTestId("market-add-submit")).toBeDisabled();
    fireEvent.click(screen.getByTestId("market-http-confirm"));
    await waitFor(() => expect(screen.getByTestId("market-add-submit")).not.toBeDisabled());
    fireEvent.change(screen.getByTestId("market-pubkey"), { target: { value: "KEY" } });
    expect(screen.queryByTestId("market-pubkey-warn")).toBeNull();
  });
});

describe("平台插件页评审修复（乙）", () => {
  const openMenu = async (itemId: string) => {
    fireEvent.click(await screen.findByTestId(itemId));
  };
  const preview = (over: Record<string, unknown> = {}) => ({
    source: "/tmp/pkg", name: "acme", version: "1.0.0", author: "acme", description: "demo", permissions: [],
    protocols: [], known_protocols: [], official: false, trusted: false, author_fingerprint: "", sig_state: "unsigned", sha256: "ab".repeat(32), ...over,
  });
  const detailOf = (id: string) => ({
    package: { id, version: "1.0.0", official: true, manifest_json: "{}", installed_at: 0n, updated_at: 0n, install_source: "official_catalog" },
    entries: [], sources: [], known_protocols: [],
  });

  it("F7 公钥来源徽标可聚焦并给出 tooltip 解释", async () => {
    renderAt("/platform-plugins/markets");
    const badge = await screen.findByTestId("market-key-m1abc");
    expect(badge.getAttribute("tabindex")).toBe("0");
    fireEvent.focus(badge);
    expect((await screen.findAllByText("plugins.market.keySourceTip.none")).length).toBeGreaterThan(0);
  });

  it("F11 已安装详情进网址：打开写 installed/<id>，深链直达，返回回列表", async () => {
    pkgs.list.mockResolvedValue([pkgOf("alpha")]);
    pkgs.detail.mockResolvedValue(detailOf("alpha"));
    renderAt("/platform-plugins/installed");
    fireEvent.click(await screen.findByTestId("pkg-open-alpha"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/installed/alpha"));
    await screen.findByTestId("pkg-detail");
    fireEvent.click(screen.getByTestId("pkg-back"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/installed"));
    expect(screen.queryByTestId("pkg-detail")).toBeNull();
  });

  it("F11 已安装详情深链直达；无效包 id 显示未找到", async () => {
    pkgs.list.mockResolvedValue([pkgOf("alpha")]);
    pkgs.detail.mockResolvedValue(detailOf("alpha"));
    const { unmount } = renderAt("/platform-plugins/installed/alpha");
    await screen.findByTestId("pkg-detail");
    unmount();
    renderAt("/platform-plugins/installed/ghost");
    expect(await screen.findByTestId("pkg-detail-missing")).toBeTruthy();
  });

  it("F29 清单里「已安装 vX」可点进已安装详情", async () => {
    renderAt("/platform-plugins/catalog");
    fireEvent.click(await screen.findByTestId("market-row-installed-official:gamma"));
    await waitFor(() => expect(loc()).toBe("/platform-plugins/installed/gamma"));
  });

  it("F15 添加市场弹窗：关闭即重置输入", async () => {
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-market");
    fireEvent.change(await screen.findByTestId("market-url"), { target: { value: "https://x.test/i.json" } });
    fireEvent.keyDown(screen.getByTestId("add-market-dialog"), { key: "Escape" });
    await waitFor(() => expect(screen.queryByTestId("add-market-dialog")).toBeNull());
    await openMenu("plugins-add-market");
    expect((await screen.findByTestId("market-url") as HTMLInputElement).value).toBe("");
  });

  it("F15 本地导入弹窗：关闭即重置输入与检查结果", async () => {
    side.inspect.mockResolvedValue(preview());
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-sideload");
    fireEvent.change(await screen.findByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    fireEvent.keyDown(screen.getByTestId("sideload-dialog"), { key: "Escape" });
    await waitFor(() => expect(screen.queryByTestId("sideload-dialog")).toBeNull());
    await openMenu("plugins-add-sideload");
    expect((await screen.findByTestId("sideload-source") as HTMLInputElement).value).toBe("");
    expect(screen.queryByTestId("sideload-preview")).toBeNull();
  });

  it("F24 本地导入分两步：作者未受信才展开导入公钥，受信作者折叠", async () => {
    side.inspect.mockResolvedValueOnce(preview());
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-sideload");
    expect(await screen.findByTestId("sideload-dialog")).toBeTruthy();
    expect(screen.queryByTestId("sideload-author-import")).toBeNull();
    expect(screen.queryByTestId("sideload-authors-panel")).toBeNull();
    const inspect = screen.getByTestId("sideload-inspect");
    expect(inspect.className).not.toContain("bg-primary");
    fireEvent.change(screen.getByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    expect(screen.getByTestId("sideload-inspect").className).toContain("bg-primary");
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    expect(screen.getByTestId("sideload-author-import")).toBeTruthy();
    expect(screen.getByTestId("sideload-author-key").className).toContain("border-input");
    expect(screen.getByTestId("sideload-inspect").className).not.toContain("bg-primary");
    fireEvent.click(screen.getByTestId("sideload-authors-toggle"));
    expect(screen.getByTestId("sideload-authors-panel")).toBeTruthy();
  });

  it("F24 作者已受信时不展开导入公钥", async () => {
    side.inspect.mockResolvedValue(preview({ trusted: true, sig_state: "trusted", author_fingerprint: "fp1" }));
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-sideload");
    fireEvent.change(await screen.findByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    expect(screen.queryByTestId("sideload-author-import")).toBeNull();
  });

  it("F25 本地导入错误：role=alert，未知错误通用文案 + 原文可展开", async () => {
    side.inspect.mockRejectedValue("kaboom 0xdead");
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-sideload");
    fireEvent.change(await screen.findByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    const err = await screen.findByTestId("sideload-error");
    expect(err.getAttribute("role")).toBe("alert");
    expect(err.textContent).toContain("plugins.error.generic");
    expect(screen.getByTestId("sideload-error-raw").textContent).toContain("kaboom 0xdead");
  });

  it("F27 添加市场公钥框使用统一 Textarea", async () => {
    renderAt("/platform-plugins/installed");
    await openMenu("plugins-add-market");
    expect((await screen.findByTestId("market-pubkey")).className).toContain("border-input");
  });
});
