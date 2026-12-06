import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, testI18n, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  list: vi.fn(),
  detail: vi.fn(),
  uninstallPreview: vi.fn(),
  uninstall: vi.fn(),
  setEnabled: vi.fn(),
}));
vi.mock("../services/api/pluginPackages", () => ({ pluginPackagesApi: api }));

import { PluginPackages } from "./PluginPackages";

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
  { id: "aidog.glm-family", version: "1.4.0", official: true, trusted: false, enabled: true, installed_at: 1764500000, platforms: ["glm", "glm_coding"], pending: [] },
  {
    id: "com.example.weather",
    version: "0.3.1",
    official: false,
    trusted: true,
    enabled: false,
    installed_at: 1764600000,
    platforms: ["com.example.weather/main"],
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
});

describe("PluginPackages", () => {
  it("lists installed packages with version and origin", async () => {
    render(<PluginPackages />);
    const row = await screen.findByTestId("pkg-row-aidog.glm-family");
    expect(row.textContent).toContain("1.4.0");
    expect(screen.getByTestId("pkg-origin-aidog.glm-family").textContent).toContain("plugins.originOfficial");
    expect(screen.getByTestId("pkg-origin-com.example.weather").textContent).toContain("plugins.originSideload");
    expect(screen.getByTestId("pkg-row-com.example.weather").textContent).toContain("0.3.1");
    expect(api.list).toHaveBeenCalledTimes(1);
  });

  it("shows an empty state without packages", async () => {
    api.list.mockResolvedValue([]);
    render(<PluginPackages />);
    expect(await screen.findByTestId("pkg-empty")).toBeTruthy();
  });

  it("opens detail with manifest name, permissions and entries", async () => {
    render(<PluginPackages />);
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
    render(<PluginPackages />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    const platform = await screen.findByTestId("pkg-entry-glm");
    expect(platform.textContent).not.toContain("plugins.pluginProtocol");
    expect(platform.textContent).not.toContain("unknown");
  });

  it("uninstalls after impact preview confirm and refreshes the list", async () => {
    render(<PluginPackages />);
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
    render(<PluginPackages />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall"));
    expect((await screen.findByTestId("pkg-uninstall-error")).textContent).toContain("boom");
    expect((screen.getByTestId("pkg-uninstall-confirm") as HTMLButtonElement).disabled).toBe(true);
    expect(api.uninstall).not.toHaveBeenCalled();
  });

  it("keeps the dialog and shows the error when uninstall fails", async () => {
    api.uninstall.mockRejectedValue("denied");
    render(<PluginPackages />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall"));
    fireEvent.click(await screen.findByTestId("pkg-uninstall-confirm"));
    expect((await screen.findByTestId("pkg-uninstall-error")).textContent).toContain("denied");
    expect(screen.getByTestId("pkg-uninstall-dialog")).toBeTruthy();
  });
});

describe("PluginPackages toggle (#363)", () => {
  it("calls setEnabled when the row switch is clicked", async () => {
    render(<PluginPackages />);
    const sw = await screen.findByTestId("pkg-enabled-com.example.weather");
    expect(sw.getAttribute("data-state")).toBe("unchecked");
    fireEvent.click(sw);
    await waitFor(() => expect(api.setEnabled).toHaveBeenCalledWith("com.example.weather", true));
    // 成功后刷新列表，开关态跟随持久化结果。
    await waitFor(() => expect(api.list).toHaveBeenCalledTimes(2));
  });

  it("reverts the switch and shows feedback when the toggle fails", async () => {
    api.setEnabled.mockRejectedValueOnce("db unavailable");
    render(<PluginPackages />);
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
  const LOCALIZED = JSON.stringify({
    name: { "zh-Hans": "zh name", "en-US": "Zhipu", "ja-JP": "ja name" },
    author: { "en-US": "Zhipu AI", "zh-Hans": "zh author" },
    description: { "en-US": "en desc", "zh-Hans": "zh desc" },
    entries: [],
  });

  async function openDetail(manifest: string) {
    api.list.mockResolvedValue(SUMMARY);
    api.detail.mockResolvedValue({ ...DETAIL, package: { ...DETAIL.package, manifest_json: manifest } });
    render(<PluginPackages />);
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
    render(<PluginPackages />);
    const badge = await screen.findByTestId("pkg-builtin-badge-aidog.zhipu-demo");
    expect(badge.textContent).toBe("plugins.sourceBuiltin");
    expect(screen.queryByTestId("pkg-builtin-badge-com.example.weather")).toBeNull();
    expect(screen.getByTestId("pkg-enabled-aidog.zhipu-demo")).toBeTruthy();
  });

  it("hides uninstall in detail for a builtin package", async () => {
    api.list.mockResolvedValue([BUILTIN]);
    api.detail.mockResolvedValue(BUILTIN_DETAIL);
    render(<PluginPackages />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.zhipu-demo"));
    await screen.findByTestId("pkg-detail");
    expect(screen.queryByTestId("pkg-uninstall")).toBeNull();
  });

  it("keeps uninstall in detail for a non-builtin package", async () => {
    api.detail.mockResolvedValue({ ...DETAIL, package: { ...DETAIL.package, install_source: "official_catalog" } });
    render(<PluginPackages />);
    fireEvent.click(await screen.findByTestId("pkg-open-aidog.glm-family"));
    await screen.findByTestId("pkg-detail");
    expect(screen.getByTestId("pkg-uninstall")).toBeTruthy();
  });
});
