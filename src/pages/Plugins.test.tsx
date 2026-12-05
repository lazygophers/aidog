import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "../test/render";

const api = vi.hoisted(() => ({
  claudeList: vi.fn(),
  claudeSet: vi.fn(),
  listen: vi.fn(),
  claudeProbe: vi.fn(),
  claudeInstall: vi.fn(),
  claudeSetAgents: vi.fn(),
  claudeRemove: vi.fn(),
  claudeUpdate: vi.fn(),
  codexList: vi.fn(),
  codexAdd: vi.fn(),
  codexRemove: vi.fn(),
  codexMarketplaceAdd: vi.fn(),
  codexMarketplaceRemove: vi.fn(),
}));
vi.mock("../services/api/plugins", () => ({ pluginsApi: api }));
const sideApi = vi.hoisted(() => ({
  inspect: vi.fn(),
  installPath: vi.fn(),
  installUrl: vi.fn(),
  addAuthor: vi.fn(),
  listAuthors: vi.fn(),
  removeAuthor: vi.fn(),
}));
vi.mock("../services/api/sideload", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../services/api/sideload")>()),
  sideloadApi: sideApi,
}));
vi.mock("../services/transport", () => ({ listen: api.listen, invoke: vi.fn(async () => []) }));

let onPluginsUpdated: ((event: { payload: unknown }) => void) | undefined;

import { Plugins } from "./Plugins";

const CLAUDE_LIST = [
  { name: "code-review", source: "/plugins/code-review", scope: null, projectPath: null, canOperate: true, operationError: null, pick: null, agents: ["claude-code", "codex"], on: true, skills: ["review"], subagents: ["reviewer"], hooks: [], servers: [], left: [], external: false },
  { name: "z-docs", source: "/plugins/z", scope: null, projectPath: null, canOperate: true, operationError: null, pick: null, agents: ["claude-code"], on: false, skills: [], subagents: [], hooks: [], servers: [], left: [{ code: "commands", args: {} }], external: false },
];
const CLAUDE_VIEW = { plugins: CLAUDE_LIST, warnings: [] };
const CODEX_VIEW = {
  installed: [{ pluginId: "hello@testmkt", name: "hello", marketplaceName: "testmkt", version: "0.1.0", installed: true, enabled: true }],
  marketplaces: [{ name: "testmkt", source: "/mkt", root: "/mkt" }],
};

beforeEach(() => {
  vi.clearAllMocks();
  api.claudeList.mockResolvedValue(CLAUDE_VIEW);
  api.claudeSet.mockImplementation((name: string, on: boolean) =>
    Promise.resolve({ plugins: CLAUDE_LIST.map((p) => (p.name === name ? { ...p, on } : p)), warnings: [] }));
  onPluginsUpdated = undefined;
  api.listen.mockImplementation((_event: string, handler: (event: { payload: unknown }) => void) => {
    onPluginsUpdated = handler;
    return Promise.resolve(() => {});
  });
  api.claudeProbe.mockResolvedValue([{ name: "demo", description: "demo", version: "1.0", rel: "", installed: false }]);
  api.claudeInstall.mockResolvedValue(CLAUDE_VIEW);
  api.claudeSetAgents.mockResolvedValue(CLAUDE_VIEW);
  api.claudeRemove.mockResolvedValue(CLAUDE_VIEW);
  api.claudeUpdate.mockResolvedValue(CLAUDE_VIEW);
  api.codexList.mockResolvedValue(CODEX_VIEW);
  api.codexAdd.mockResolvedValue(CODEX_VIEW);
  api.codexRemove.mockResolvedValue(CODEX_VIEW);
  api.codexMarketplaceAdd.mockResolvedValue(CODEX_VIEW);
  api.codexMarketplaceRemove.mockResolvedValue(CODEX_VIEW);
  sideApi.listAuthors.mockResolvedValue([]);
  sideApi.inspect.mockResolvedValue({
    source: "/tmp/pkg", name: "acme", version: "1.0.0", author: "acme", description: "demo",
    permissions: [], official: false, trusted: false, author_fingerprint: "", sig_state: "unsigned",
    sha256: "ab".repeat(32),
  });
  sideApi.addAuthor.mockResolvedValue({ fingerprint: "fp123", alias: "作者甲", added_at: 1 });
});

const switchTab = async (testid: string) => {
  const trigger = await screen.findByTestId(testid);
  fireEvent.mouseDown(trigger, { button: 0 });
  fireEvent.click(trigger);
};

describe("Plugins", () => {
  it("lists Claude bundles and toggles distribution", async () => {
    render(<Plugins />);
    await screen.findByTestId("plugin-row-code-review");
    expect(screen.getByTestId("plugin-toggle-code-review").getAttribute("data-state")).toBe("checked");
    expect(screen.getByTestId("plugin-toggle-z-docs").getAttribute("data-state")).not.toBe("checked");

    fireEvent.click(screen.getByTestId("plugin-toggle-z-docs"));
    await waitFor(() => expect(api.claudeSet).toHaveBeenCalledWith("z-docs", true));
  });

  it("refreshes the Claude list on demand", async () => {
    const external = { name: "new@m", source: "/x/new", scope: "user" as const, projectPath: null, canOperate: true, operationError: null, pick: null, agents: ["claude-code"], on: true, skills: [], subagents: [], hooks: [], servers: [], left: [], external: true };
    api.claudeList
      .mockResolvedValueOnce(CLAUDE_VIEW)
      .mockResolvedValueOnce({ plugins: [...CLAUDE_LIST, external], warnings: [] });
    render(<Plugins />);
    await screen.findByTestId("plugin-row-code-review");
    fireEvent.click(screen.getByTestId("plugins-refresh"));
    await screen.findByTestId("plugin-row-new@m-user");
    expect(api.claudeList).toHaveBeenCalledTimes(2);
  });

  it("automatically refreshes when Claude config files change", async () => {
    const external = { name: "external@m", source: "/x/external", scope: "user" as const, projectPath: null, canOperate: true, operationError: null, pick: null, agents: ["claude-code"], on: true, skills: [], subagents: [], hooks: [], servers: [], left: [], external: true };
    api.claudeList
      .mockResolvedValueOnce(CLAUDE_VIEW)
      .mockResolvedValueOnce({ plugins: [...CLAUDE_LIST, external], warnings: [] });
    render(<Plugins />);
    await screen.findByTestId("plugin-row-code-review");
    await waitFor(() => expect(onPluginsUpdated).toBeDefined());
    await act(async () => onPluginsUpdated?.({ payload: null }));
    await screen.findByTestId("plugin-row-external@m-user");
    expect(api.claudeList).toHaveBeenCalledTimes(2);
  });

  it("skips refresh while hidden and refetches on visible", async () => {
    render(<Plugins />);
    await screen.findByTestId("plugin-row-code-review");
    await waitFor(() => expect(onPluginsUpdated).toBeDefined());
    expect(api.claudeList).toHaveBeenCalledTimes(1);
    const setHidden = (v: boolean) => {
      Object.defineProperty(document, "hidden", { value: v, configurable: true });
      Object.defineProperty(document, "visibilityState", { value: v ? "hidden" : "visible", configurable: true });
    };
    setHidden(true);
    await act(async () => onPluginsUpdated?.({ payload: null }));
    expect(api.claudeList).toHaveBeenCalledTimes(1);
    setHidden(false);
    await act(async () => { document.dispatchEvent(new Event("visibilitychange")); });
    await waitFor(() => expect(api.claudeList).toHaveBeenCalledTimes(2));
    setHidden(false);
  });

  it("translates backend warnings by code", async () => {
    api.claudeSet.mockResolvedValue({ plugins: CLAUDE_LIST, warnings: [{ code: "skill_modified", args: { name: "review", agent: "codex" } }] });
    render(<Plugins />);
    fireEvent.click(await screen.findByTestId("plugin-toggle-z-docs"));
    await waitFor(() => expect(screen.queryByTestId("plugins-warnings")?.textContent).toContain("plugins.note.skill_modified"));
  });

  it("probes and installs selected Claude bundle", async () => {
    render(<Plugins />);
    expect(await screen.findByLabelText("plugins.claudeSource")).toBeTruthy();
    fireEvent.change(screen.getByTestId("claude-plugin-source"), { target: { value: "/plugins/demo" } });
    fireEvent.click(screen.getByTestId("claude-plugin-probe"));
    await waitFor(() => expect(api.claudeProbe).toHaveBeenCalledWith("/plugins/demo"));
    expect(await screen.findByTestId("claude-plugin-candidate-demo")).toBeTruthy();
    fireEvent.click(screen.getByTestId("claude-plugin-install"));
    await waitFor(() => expect(api.claudeInstall).toHaveBeenCalledWith("/plugins/demo", ["claude-code", "codex"], ["demo"]));
  });

  it("shows left-out parts and removes or updates a bundle", async () => {
    render(<Plugins />);
    await screen.findByTestId("plugin-row-z-docs");
    expect(screen.getByTestId("plugin-left-z-docs").textContent).toContain("plugins.note.commands");
    fireEvent.click(screen.getByTestId("plugin-update-z-docs"));
    await waitFor(() => expect(api.claudeUpdate).toHaveBeenCalledWith("z-docs"));
    fireEvent.click(screen.getByTestId("plugin-remove-z-docs"));
    await waitFor(() => expect(api.claudeRemove).toHaveBeenCalledWith("z-docs"));
  });

  it("enables and updates native Claude plugins through the Claude CLI", async () => {
    const external = { name: "ponytail@ponytail", source: "/x/p", scope: "user" as const, projectPath: null, canOperate: true, operationError: null, pick: null, agents: ["claude-code"], on: true, skills: [], subagents: [], hooks: [], servers: [], left: [], external: true };
    api.claudeList.mockResolvedValue({ plugins: [...CLAUDE_LIST, external], warnings: [] });
    api.claudeSet.mockImplementation((name: string, on: boolean) =>
      Promise.resolve({ plugins: [...CLAUDE_LIST, external].map((p) => (p.name === name ? { ...p, on } : p)), warnings: [] }));
    render(<Plugins />);
    await screen.findByTestId("plugin-row-ponytail@ponytail-user");
    expect(screen.getByTestId("plugin-origin-ponytail@ponytail-user").textContent).toContain("plugins.originClaude");
    expect(screen.getByTestId("plugin-scope-ponytail@ponytail-user").textContent).toBe("user");
    expect((screen.getByTestId("plugin-toggle-ponytail@ponytail-user") as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByTestId("plugin-remove-ponytail@ponytail-user") as HTMLButtonElement).disabled).toBe(true);
    expect(screen.queryByTestId("plugin-agent-ponytail@ponytail-user-claude-code")).toBeNull();

    fireEvent.click(screen.getByTestId("plugin-toggle-ponytail@ponytail-user"));
    await waitFor(() => expect(api.claudeSet).toHaveBeenCalledWith("ponytail@ponytail", false));
    fireEvent.click(screen.getByTestId("plugin-update-ponytail@ponytail-user"));
    await waitFor(() => expect(api.claudeUpdate).toHaveBeenCalledWith("ponytail@ponytail"));
  });

  it("disables native plugin operations when the project is unavailable", async () => {
    const external = { name: "far@m", source: "/x/f", scope: "project" as const, projectPath: "/gone/repo", canOperate: false, operationError: "plugins.nativeProjectUnavailable", pick: null, agents: ["claude-code"], on: false, skills: [], subagents: [], hooks: [], servers: [], left: [], external: true };
    api.claudeList.mockResolvedValue({ plugins: [...CLAUDE_LIST, external], warnings: [] });
    render(<Plugins />);
    const row = await screen.findByTestId(`plugin-row-far@m-project-${encodeURIComponent("/gone/repo")}`);
    expect(row.textContent).toContain("plugins.nativeProjectUnavailable");
    expect((screen.getByTestId(`plugin-toggle-far@m-project-${encodeURIComponent("/gone/repo")}`) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByTestId(`plugin-update-far@m-project-${encodeURIComponent("/gone/repo")}`) as HTMLButtonElement).disabled).toBe(true);
  });

  it("adds and removes Codex plugins", async () => {
    render(<Plugins />);
    await switchTab("plugins-tab-codex");
    await screen.findByTestId("codex-plugin-row-hello@testmkt");

    fireEvent.click(screen.getByTestId("codex-plugin-remove-hello@testmkt"));
    await waitFor(() => expect(api.codexRemove).toHaveBeenCalledWith("hello@testmkt"));

    fireEvent.change(screen.getByTestId("codex-plugin-add-input"), { target: { value: "new@mk" } });
    fireEvent.click(screen.getByTestId("codex-plugin-add"));
    await waitFor(() => expect(api.codexAdd).toHaveBeenCalledWith("new@mk"));
    expect((screen.getByTestId("codex-plugin-add-input") as HTMLInputElement).value).toBe("");
  });

  it("adds and removes Codex marketplaces", async () => {
    render(<Plugins />);
    await switchTab("plugins-tab-codex");
    await screen.findByTestId("codex-mkt-row-testmkt");

    fireEvent.change(screen.getByTestId("codex-mkt-add-input"), { target: { value: "/tmp/mkt2" } });
    fireEvent.click(screen.getByTestId("codex-mkt-add"));
    await waitFor(() => expect(api.codexMarketplaceAdd).toHaveBeenCalledWith("/tmp/mkt2"));

    fireEvent.click(screen.getByTestId("codex-mkt-remove-testmkt"));
    await waitFor(() => expect(api.codexMarketplaceRemove).toHaveBeenCalledWith("testmkt"));
  });
});


describe("Plugins sideload (#273)", () => {
  const trustedPreview = {
    source: "/tmp/pkg", name: "acme", version: "1.0.0", author: "acme", description: "demo",
    permissions: ["net"], protocols: ["openai", "glm", "custom-wire", "custom-wire", "unknown", ""], known_protocols: ["openai", "glm"], official: false, trusted: true, author_fingerprint: "fp123",
    sig_state: "trusted", sha256: "cd".repeat(32),
  };

  it("install stays disabled until preview is official or trusted", async () => {
    render(<Plugins scope="platform" />);
    await screen.findByTestId("plugins-tab-official");
    await act(async () => { const t = await screen.findByTestId("plugins-tab-sideload"); fireEvent.mouseDown(t, { button: 0 }); fireEvent.click(t); });
    expect(screen.queryByTestId("sideload-install")).toBeNull();
    fireEvent.change(screen.getByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    // unsigned 预览：安装仍禁用，且显示未受信提示。
    expect(screen.getByTestId("sideload-install")).toBeDisabled();
    expect(screen.getByTestId("sideload-untrusted-note")).toBeTruthy();
    expect(sideApi.inspect).toHaveBeenCalledWith("/tmp/pkg");
  });

  it("omits unknown and empty protocol values", async () => {
    sideApi.inspect.mockResolvedValue({ ...trustedPreview, protocols: ["unknown", '"unknown"', "  "] });
    render(<Plugins scope="platform" />);
    await switchTab("plugins-tab-sideload");
    fireEvent.change(screen.getByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-preview");
    expect(screen.queryByTestId("sideload-protocols")).toBeNull();
  });

  it("enables install for trusted preview and installs via path", async () => {
    sideApi.inspect.mockResolvedValue(trustedPreview);
    sideApi.installPath.mockResolvedValue({ package_id: "acme", version: "1.0.0", official: false, trusted: true, platforms: ["acme/glm"], middleware: [] });
    render(<Plugins scope="platform" />);
    await screen.findByTestId("plugins-tab-official");
    await act(async () => { const t = await screen.findByTestId("plugins-tab-sideload"); fireEvent.mouseDown(t, { button: 0 }); fireEvent.click(t); });
    fireEvent.change(await screen.findByTestId("sideload-source"), { target: { value: "/tmp/pkg" } });
    fireEvent.click(screen.getByTestId("sideload-inspect"));
    await screen.findByTestId("sideload-author-fp");
    expect(screen.getByTestId("sideload-protocols").textContent).toContain("OpenAI Chat");
    expect(screen.getByTestId("sideload-protocols").textContent).toContain("plugins.pluginProtocol");
    expect(screen.getByTestId("sideload-protocols").textContent).not.toContain("custom-wire");
    expect(screen.getByTestId("sideload-protocols").textContent).not.toContain("unknown");
    expect(screen.getByText("plugins.entryColProtocol: OpenAI Chat, glm, plugins.pluginProtocol")).toBeTruthy();
    const installBtn = screen.getByTestId("sideload-install");
    expect(installBtn).not.toBeDisabled();
    fireEvent.click(installBtn);
    await screen.findByTestId("sideload-report");
    expect(sideApi.installPath).toHaveBeenCalledWith("/tmp/pkg", "cd".repeat(32));
  });

  it("imports an author key and shows the fingerprint for verification", async () => {
    sideApi.listAuthors.mockResolvedValue([{ fingerprint: "fp123", alias: "作者甲", added_at: 1 }]);
    render(<Plugins scope="platform" />);
    await screen.findByTestId("plugins-tab-official");
    await act(async () => { const t = await screen.findByTestId("plugins-tab-sideload"); fireEvent.mouseDown(t, { button: 0 }); fireEvent.click(t); });
    fireEvent.change(await screen.findByTestId("sideload-author-key"), { target: { value: "AUTHORKEYB64" } });
    fireEvent.click(screen.getByTestId("sideload-author-add"));
    await screen.findByTestId("sideload-imported-fp");
    expect(screen.getByTestId("sideload-imported-fp").textContent).toContain("plugins.sideload.authorImported");
    await screen.findByTestId("sideload-author-fp123");
    expect(sideApi.addAuthor).toHaveBeenCalledWith("", "AUTHORKEYB64");
  });
});

describe("Plugins scope", () => {
  it("agent scope shows only Claude / Codex tabs and skips sideload authors", async () => {
    render(<Plugins />);
    await screen.findByTestId("plugins-tab-claude");
    expect(screen.queryByTestId("plugins-tab-sideload")).toBeNull();
    expect(screen.queryByTestId("plugins-tab-official")).toBeNull();
    expect(sideApi.listAuthors).not.toHaveBeenCalled();
  });

  it("platform scope shows only platform plugin tabs and skips agent lists", async () => {
    render(<Plugins scope="platform" />);
    await screen.findByTestId("plugins-tab-official");
    expect(screen.getByTestId("plugins-tab-sideload")).toBeTruthy();
    expect(screen.queryByTestId("plugins-tab-claude")).toBeNull();
    expect(api.claudeList).not.toHaveBeenCalled();
    expect(api.codexList).not.toHaveBeenCalled();
  });
});
