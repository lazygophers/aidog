import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen, testI18n, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  list: vi.fn(),
  detail: vi.fn(),
  uninstallPreview: vi.fn(),
  uninstall: vi.fn(),
  setEnabled: vi.fn(),
}));
vi.mock("../services/api/pluginPackages", () => ({ pluginPackagesApi: api }));
const market = vi.hoisted(() => ({ list: vi.fn(), catalogAll: vi.fn() }));
vi.mock("../services/api/pluginMarket", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/pluginMarket")>()),
  pluginMarketApi: market,
}));

import { PluginPackages } from "./PluginPackages";

// 详情由网址驱动：测试里用本地 state 充当网址。
function Host({ initial, onOpenMarket }: { initial?: string; onOpenMarket?: (id: string) => void }) {
  const [id, setId] = useState<string | undefined>(initial);
  return <PluginPackages detailId={id} onOpen={setId} onBack={() => setId(undefined)} onOpenMarket={onOpenMarket} />;
}

const MANIFEST = JSON.stringify({
  id: "aidog.glm-family",
  name: "glm-family",
  version: "1.4.0",
  author: "AiDog",
  description: "official bundle",
  permissions: ["network", "settings"],
  entries: [{ id: "glm", preset: { endpoints: { default: [{ protocol: "openai" }, { protocol: "glm" }, { protocol: "custom-wire" }, { protocol: "custom-wire" }, { protocol: "unknown" }, { protocol: "" }, {}] } } }],
});

const SUMMARY = [
  { id: "aidog.glm-family", kind: "platform", version: "1.4.0", official: true, trusted: false, enabled: true, installed_at: 1764500000, platforms: ["glm", "glm_coding"], pending: [] },
  {
    id: "com.example.weather",
    kind: "middleware",
    version: "0.3.1",
    official: false,
    trusted: true,
    enabled: false,
    installed_at: 1764600000,
    platforms: [],
    middleware: ["logger", "sanitizer"],
    pending: [{ entry_id: "logger", kind: "middleware", type: "example.http-logger" }],
  },
];

const DETAIL = {
  package: {
    id: "aidog.glm-family",
    version: "1.4.0",
    official: true,
    manifest_json: MANIFEST,
    installed_at: 1764500000,
    updated_at: 1764500000,
  },
  entries: [
    { package_id: "aidog.glm-family", entry_id: "glm", kind: "platform", status: "active", code: "glm", type: "", config_json: "{}" },
    { package_id: "aidog.glm-family", entry_id: "logger", kind: "middleware", status: "registered", code: "", type: "example.http-logger", config_json: "{}" },
  ],
  known_protocols: ["openai", "glm"],
  sources: [
    { code: "glm", source: "bundled" },
    { code: "glm_coding", source: "official_catalog" },
  ],
};

beforeEach(() => {
  vi.clearAllMocks();
  api.list.mockResolvedValue(SUMMARY);
  api.detail.mockResolvedValue(DETAIL);
  api.uninstallPreview.mockResolvedValue([["glm", ["default-group"]]]);
  api.uninstall.mockResolvedValue(undefined);
  api.setEnabled.mockResolvedValue(undefined);
  market.list.mockResolvedValue([]);
  market.catalogAll.mockResolvedValue({ rows: [], errors: [] });
});

describe("PluginPackages", () => {
  it("lists installed packages with version and origin", async () => {
    render(<Host />);
    const row = await screen.findByTestId("pkg-row-aidog.glm-family");
    expect(row.textContent).toContain("1.4.0");
    // 包类型（2026-12-11）：平台包 / 中间件包互斥，列表展示类型与中间件包携带的条目类型。
    expect(screen.getByTestId("pkg-kind-aidog.glm-family").textContent).toContain("plugins.kindPlatform");
    expect(screen.getByTestId("pkg-kind-com.example.weather").textContent).toContain("plugins.kindMiddleware");
    expect(screen.getByTestId("pkg-mw-entry-com.example.weather-logger").textContent).toContain("logger");
    expect(screen.getByTestId("pkg-mw-entry-com.example.weather-sanitizer")).toBeTruthy();
    expect(screen.getByTestId("pkg-sig-aidog.glm-family").textContent).toContain("plugins.sideload.sig.official");
    expect(screen.getByTestId("pkg-sig-com.example.weather").textContent).toContain("plugins.sideload.sig.trusted");
    expect(screen.getByTestId("pkg-row-com.example.weather").textContent).toContain("0.3.1");
    expect(api.list).toHaveBeenCalledTimes(1);
  });

  it("shows the nine built-in features without installed packages", async () => {
    api.list.mockResolvedValue([]);
    render(<Host />);
    expect(await screen.findByTestId("pkg-row-builtin:sessions")).toBeTruthy();
    expect(screen.findByTestId("pkg-row-builtin:client_usage")).toBeTruthy();
    expect(screen.findByTestId("pkg-row-builtin:context_compress")).toBeTruthy();
    expect(screen.queryAllByTestId(/^pkg-row-builtin:/)).toHaveLength(9);
  });

  it("opens detail with manifest name, permissions and entries", async () => {
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    await waitFor(() => expect(api.detail).toHaveBeenCalledWith("aidog.glm-family"));
    const detail = await screen.findByTestId("pkg-detail");
    expect(detail.textContent).toContain("glm-family");
    expect(screen.getByTestId("pkg-permissions").textContent).toContain("network");
    expect(screen.getByTestId("pkg-permissions").textContent).toContain("settings");
    const platform = screen.getByTestId("pkg-entry-glm");
    expect(platform.textContent).toContain("OpenAI Chat");
    expect(platform.textContent).toContain("plugins.pluginProtocol");
    expect(platform.textContent).not.toContain("custom-wire");
    expect(platform.textContent).not.toContain("unknown");
    expect(screen.getByRole("cell", { name: "OpenAI Chat, glm, plugins.pluginProtocol" })).toBeTruthy();
    expect(screen.getByTestId("pkg-entry-logger").textContent).toContain("example.http-logger");
    expect(screen.getByTestId("pkg-source-glm").textContent).toContain("plugins.sourceBundled");
  });

  it("omits unknown and missing protocol values in installed entries", async () => {
    api.detail.mockResolvedValue({ ...DETAIL, package: { ...DETAIL.package, manifest_json: JSON.stringify({ entries: [{ id: "glm", preset: { endpoints: { default: [{ protocol: "unknown" }, { protocol: "" }, {}] } } }] }) } });
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    const platform = await screen.findByTestId("pkg-entry-glm");
    expect(platform.textContent).not.toContain("plugins.pluginProtocol");
    expect(platform.textContent).not.toContain("unknown");
  });

  it("uninstalls after impact preview confirm and refreshes the list", async () => {
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall"));
    await waitFor(() => expect(api.uninstallPreview).toHaveBeenCalledWith("aidog.glm-family"));
    const dialog = await screen.findByTestId("pkg-uninstall-dialog");
    expect(screen.getByTestId("pkg-impact-glm").textContent).toContain("default-group");
    fireEvent.click(screen.getByTestId("pkg-uninstall-confirm"));
    await waitFor(() => expect(api.uninstall).toHaveBeenCalledWith("aidog.glm-family"));
    // 成功后关弹窗、回列表、刷新列表（list 调第二次）。
    await waitFor(() => expect(screen.queryByTestId("pkg-uninstall-dialog")).toBeNull());
    expect(screen.queryByTestId("pkg-detail")).toBeNull();
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2));
    expect(dialog).toBeTruthy();
  });

  it("shows a preview error and blocks confirm", async () => {
    api.uninstallPreview.mockRejectedValue("boom");
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall"));
    expect((await screen.findByTestId("pkg-uninstall-error")).textContent).toContain("boom");
    expect((screen.getByTestId("pkg-uninstall-confirm") as HTMLButtonElement).disabled).toBe(true);
    expect(api.uninstall).not.toHaveBeenCalled();
  });

  it("keeps the dialog and shows the error when uninstall fails", async () => {
    api.uninstall.mockRejectedValue("denied");
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall-confirm"));
    expect((await screen.findByTestId("pkg-uninstall-error")).textContent).toContain("denied");
    expect(screen.getByTestId("pkg-uninstall-dialog")).toBeTruthy();
  });
});

describe("PluginPackages toggle (#363)", () => {
  it("calls setEnabled when the row switch is clicked", async () => {
    render(<Host />);
    const sw = await screen.findByTestId("pkg-enabled-com.example.weather");
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    fireEvent.click(sw);
    await waitFor(() => expect(api.setEnabled).toHaveBeenCalledWith("com.example.weather", true));
    // 成功后刷新列表，开关态跟随持久化结果。
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2));
  });

  it("reverts the switch and shows feedback when the toggle fails", async () => {
    api.setEnabled.mockRejectedValueOnce("db unavailable");
    render(<Host />);
    const sw = await screen.findByTestId("pkg-enabled-aidog.glm-family");
    expect(sw.getAttribute("data-state")).toBe("checked");
    fireEvent.click(sw);
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    expect(await screen.findByTestId("pkg-toggle-error")).toBeTruthy();
    // 失败回滚：开关回到 checked（乐观更新撤销）。
    await waitFor(() => expect(sw.getAttribute("data-state")).toBe("checked"));
    expect(api.setEnabled).toHaveBeenCalledWith("aidog.glm-family", false);
  });
});

describe("PluginPackages manifest locale text", () => {
  it("shows localized names, hover descriptions, and middleware capabilities in the installed list", async () => {
    await testI18n.changeLanguage("zh-Hans");
    api.list.mockResolvedValue([{
      ...SUMMARY[0],
      name: { "zh-Hans": "本地规则包", "en-US": "Local rules" },
      description: { "zh-Hans": "用于脱敏", "en-US": "Masks sensitive text" },
      kind: "middleware",
      platforms: [],
      features: ["middleware"],
    }]);
    render(<Host />);
    const name = await screen.findByTestId("pkg-name-aidog.glm-family");
    expect(name.textContent).toContain("本地规则包");
    expect(name.getAttribute("title")).toBe("用于脱敏");
    expect(screen.getByTestId("pkg-features-aidog.glm-family").textContent).toContain("plugins.kindMiddleware");
    expect(screen.queryByTestId("pkg-noplatform-aidog.glm-family")).toBeNull();
  });

  const LOCALIZED = JSON.stringify({
    name: { "zh-Hans": "zh name", "en-US": "Zhipu", "ja-JP": "ja name" },
    author: { "en-US": "Zhipu AI", "zh-Hans": "zh author" },
    description: { "en-US": "en desc", "zh-Hans": "zh desc" },
    entries: [],
  });

  async function openDetail(manifest: string) {
    api.list.mockResolvedValue(SUMMARY);
    api.detail.mockResolvedValue({ ...DETAIL, package: { ...DETAIL.package, manifest_json: manifest } });
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    await screen.findByTestId("pkg-detail");
  }

  const texts = () => ["name", "author", "description"].map((f) => screen.getByTestId(`pkg-detail-${f}`).textContent);

  afterEach(async () => {
    await testI18n.changeLanguage("zh-Hans");
  });

  it("shows the text of the current UI language", async () => {
    await testI18n.changeLanguage("zh-Hans");
    await openDetail(LOCALIZED);
    expect(texts()).toEqual(["zh name", "zh author", "zh desc"]);
  });

  it("switching language switches the text; missing language falls back to en-US", async () => {
    await testI18n.changeLanguage("ja-JP");
    await openDetail(LOCALIZED);
    expect(texts()).toEqual(["ja name", "Zhipu AI", "en desc"]);
  });

  it("falls back to any present locale when neither current language nor en-US exists", async () => {
    await testI18n.changeLanguage("fr-FR");
    await openDetail(JSON.stringify({ name: { "de-DE": "nur de" }, entries: [] }));
    expect(screen.getByTestId("pkg-detail-name").textContent).toBe("nur de");
  });

  it("keeps plain string manifests working", async () => {
    await testI18n.changeLanguage("ar-SA");
    await openDetail(MANIFEST);
    expect(screen.getByTestId("pkg-detail-name").textContent).toBe("glm-family");
  });
});

describe("PluginPackages builtin", () => {
  const BUILTIN = { ...SUMMARY[0], id: "aidog.zhipu-demo", install_source: "builtin" };
  const BUILTIN_DETAIL = { ...DETAIL, package: { ...DETAIL.package, id: "aidog.zhipu-demo", install_source: "builtin" } };

  it("shows the built-in badge only on builtin rows and keeps the enable switch", async () => {
    api.list.mockResolvedValue([BUILTIN, { ...SUMMARY[1], install_source: "sideload" }]);
    render(<Host />);
    const badge = await screen.findByTestId("pkg-builtin-badge-aidog.zhipu-demo");
    expect(badge.textContent).toBe("plugins.sourceBuiltin");
    expect(screen.queryByTestId("pkg-builtin-badge-com.example.weather")).toBeNull();
    expect(screen.getByTestId("pkg-enabled-aidog.zhipu-demo")).toBeTruthy();
    // 内置包有自动更新开关，侧载没有。
    expect(screen.getByTestId("pkg-auto-update-aidog.zhipu-demo")).toBeTruthy();
    expect(screen.queryByTestId("pkg-auto-update-com.example.weather")).toBeNull();
  });

  it("hides uninstall in detail for a builtin package", async () => {
    api.list.mockResolvedValue([BUILTIN]);
    api.detail.mockResolvedValue(BUILTIN_DETAIL);
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.zhipu-demo"));
    await screen.findByTestId("pkg-detail");
    expect(screen.queryByTestId("pkg-uninstall")).toBeNull();
  });

  it("keeps uninstall in detail for a non-builtin package", async () => {
    api.detail.mockResolvedValue({ ...DETAIL, package: { ...DETAIL.package, install_source: "official_catalog" } });
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    await screen.findByTestId("pkg-detail");
    expect(screen.getByTestId("pkg-uninstall")).toBeTruthy();
  });
});

describe("PluginPackages 评审修复（乙）", () => {
  it("F9 无平台与待执行项给出警示说明", async () => {
    api.list.mockResolvedValue([{ ...SUMMARY[0], platforms: [] }, SUMMARY[1]]);
    render(<Host />);
    expect((await screen.findByTestId("pkg-noplatform-aidog.glm-family")).textContent).toContain("plugins.pkgNoPlatformHint");
    expect(screen.getByTestId("pkg-pending-com.example.weather").textContent).toContain("plugins.pkgPendingHint");
  });

  it("F10 开关旁写已启用 / 已停用", async () => {
    render(<Host />);
    expect((await screen.findByTestId("pkg-state-aidog.glm-family")).textContent).toBe("plugins.pkgStateOn");
    expect(screen.getByTestId("pkg-state-com.example.weather").textContent).toBe("plugins.pkgStateOff");
  });

  it("F19 开关 aria-label 带包 id；切换中只禁用本行", async () => {
    testI18n.addResourceBundle("zh-Hans", "translation", { "plugins.pkgToggleLabel": "toggle {{id}}" }, true, true);
    api.setEnabled.mockReturnValue(new Promise(() => {}));
    render(<Host />);
    const a = await screen.findByTestId("pkg-enabled-aidog.glm-family");
    const b = screen.getByTestId("pkg-enabled-com.example.weather");
    expect(a.getAttribute("aria-label")).toBe("toggle aidog.glm-family");
    expect(b.getAttribute("aria-label")).toBe("toggle com.example.weather");
    fireEvent.click(a);
    expect((a as HTMLButtonElement).disabled).toBe(true);
    expect((b as HTMLButtonElement).disabled).toBe(false);
  });

  it("F11 详情随 detailId：深链直达；无效包 id 给未找到并可返回", async () => {
    const { unmount } = render(<PluginPackages detailId="aidog.glm-family" />);
    expect(await screen.findByTestId("pkg-detail")).toBeTruthy();
    expect(api.detail).toHaveBeenCalledWith("aidog.glm-family");
    unmount();
    const onBack = vi.fn();
    render(<PluginPackages detailId="no.such.pkg" onBack={onBack} />);
    expect(await screen.findByTestId("pkg-detail-missing")).toBeTruthy();
    expect(api.detail).not.toHaveBeenCalledWith("no.such.pkg");
    fireEvent.click(screen.getByTestId("pkg-back"));
    expect(onBack).toHaveBeenCalled();
  });

  it("F30 reloadKey 变化只刷新数据，不重挂载已打开的详情", async () => {
    const { rerender } = render(<PluginPackages detailId="aidog.glm-family" reloadKey={0} />);
    const detail = await screen.findByTestId("pkg-detail");
    rerender(<PluginPackages detailId="aidog.glm-family" reloadKey={1} />);
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2));
    expect(screen.getByTestId("pkg-detail")).toBe(detail);
  });

  it("F23 勾选后批量启用，失败项汇总提示并保持勾选", async () => {
    api.setEnabled.mockImplementation(async (id: string) => { if (id === "com.example.weather") throw new Error("denied"); });
    api.list.mockResolvedValue([{ ...SUMMARY[0], enabled: false }, SUMMARY[1]]);
    render(<Host />);
    fireEvent.click(await screen.findByTestId("pkg-select-all"));
    expect(screen.getByTestId("pkg-batch-bar")).toBeTruthy();
    fireEvent.click(screen.getByTestId("pkg-batch-enable"));
    await waitFor(() => expect(api.setEnabled).toHaveBeenCalledWith("aidog.glm-family", true));
    expect(api.setEnabled).toHaveBeenCalledWith("com.example.weather", true);
    expect((await screen.findByTestId("pkg-batch-error")).textContent).toContain("plugins.pkgBatchFailed");
    expect((screen.getByTestId("pkg-check-com.example.weather") as HTMLInputElement).checked).toBe(true);
    expect((screen.getByTestId("pkg-check-aidog.glm-family") as HTMLInputElement).checked).toBe(false);
  });

  it("F25 未知错误给通用文案 + 可展开原文；已知错误码映射", async () => {
    api.list.mockRejectedValue("weird failure 0x1");
    const { unmount } = render(<Host />);
    const err = await screen.findByTestId("pkg-list-error");
    expect(err.getAttribute("role")).toBe("alert");
    expect(err.textContent).toContain("plugins.error.generic");
    expect(screen.getByTestId("pkg-list-error-raw").textContent).toContain("weird failure 0x1");
    unmount();
    api.list.mockRejectedValue("market_not_found");
    render(<Host />);
    expect((await screen.findByTestId("pkg-list-error")).textContent).toContain("plugins.market.error.market_not_found");
  });

  it("F29 详情里来源为官方目录时可点回官方市场详情", async () => {
    api.list.mockResolvedValue([{ ...SUMMARY[0], install_source: "official_catalog" }]);
    market.list.mockResolvedValue([{ id: "official", index_url: "https://e.test/i.json", builtin: true, name: null, description: null, key_source: "official", plugin_count: 1, error: null }]);
    const onOpenMarket = vi.fn();
    render(<Host initial="aidog.glm-family" onOpenMarket={onOpenMarket} />);
    fireEvent.click(await screen.findByTestId("pkg-source-market"));
    expect(onOpenMarket).toHaveBeenCalledWith("official");
  });
});
