import { beforeEach, afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "../test/render";
import { Settings } from "./Settings";
import { requestNavigation } from "../utils/navGuard";

const api = vi.hoisted(() => ({ get: vi.fn(), set: vi.fn(), syncGroupSettings: vi.fn() }));
const presetList = vi.hoisted(() => vi.fn());
vi.mock("../services/api", () => ({
  settingsApi: api,
  configApi: api,
  settingsPresetApi: { list: presetList },
  claudeSettingsImportApi: { readDefault: vi.fn(), outputStyles: vi.fn().mockResolvedValue([]) },
}));
const schemaState = vi.hoisted(() => ({ sections: [] as any[] }));
vi.mock("../services/claude-settings-schema", () => ({ get SECTIONS() { return schemaState.sections; } }));
vi.mock("../components/settings/editors", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/settings/editors")>();
  return {
    ...orig,
    FieldRenderer: ({ field, value, onChange, defaultValue, onReset }: any) => (
      <div data-testid={`field-${field.key}`}>
        <input data-testid={`field-input-${field.key}`} value={value ?? ""} onChange={(e) => onChange(e.target.value)} />
        <span data-testid={`field-def-${field.key}`}>{defaultValue === undefined ? "nodef" : "hasdef"}</span>
        {onReset && <button data-testid={`field-reset-${field.key}`} onClick={onReset} />}
      </div>
    ),
    EnvEditor: ({ env, onChange }: any) => <div data-testid="inline-env" data-empty={Object.keys(env).length === 0 ? "1" : "0"}><button data-testid="env-set" onClick={() => onChange({ K: "v" })} /></div>,
    PermissionsSectionInline: ({ updateField }: any) => <div data-testid="inline-permissions"><button data-testid="perm-set" onClick={() => updateField("permissions", { allow: ["x"] })} /></div>,
    SandboxSectionInline: ({ sandboxValue }: any) => <div data-testid="inline-sandbox" data-set={sandboxValue ? "1" : "0"} />,
    PluginsSectionInline: ({ config }: any) => <div data-testid="inline-plugins" data-attrib={config.attribution ? "1" : "0"} />,
    HooksSectionInline: ({ hooksValue }: any) => <div data-testid="inline-hooks" data-set={hooksValue ? "1" : "0"} />,
    StatusLineSection: () => <div data-testid="inline-status" />,
    ImportDiffModal: ({ diff, onApply, onClose }: any) => (
      <div data-testid="import-diff-modal" id="import-diff-modal">
        <button data-testid="import-apply" onClick={() => onApply(new Set(diff.map((n: any) => n.path)))} />
        <button data-testid="import-close" onClick={onClose} />
        <span data-testid="import-title">{JSON.stringify(diff.map((n: any) => n.path))}</span>
      </div>
    ),
  };
});
vi.mock("../components/shared/JsonCodeEditor", () => ({
  JsonCodeEditor: ({ value, onChange, error }: { value: string; onChange: (value: string) => void; error?: string }) => (
    <><textarea aria-label="JSON" value={value} onChange={(e) => onChange(e.target.value)} />{error && <p role="alert">{error}</p>}</>
  ),
}));

beforeEach(() => {
  vi.clearAllMocks();
  presetList.mockResolvedValue([{ id: "oss", name: "oss", config: { model: "default", outputStyle: "default" } }]);
  api.get.mockResolvedValue({ model: "saved" });
  api.set.mockResolvedValue(undefined);
  api.syncGroupSettings.mockResolvedValue(undefined);
  const observer = class { observe() {} disconnect() {} unobserve() {} };
  vi.stubGlobal("ResizeObserver", observer);
  vi.stubGlobal("IntersectionObserver", observer);
});

// 页头「…」菜单在 jsdom 下难驱动：替身把各项平铺成按钮。
vi.mock("../components/settings/st", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/settings/st")>();
  return {
    ...orig,
    StDialogMenu: ({ items }: { items: { key: string; label: React.ReactNode; content?: React.ReactNode; onSelect?: () => void }[] }) => (
      <div>{items.map((i) => (i.content ? <div key={i.key} data-testid={`more-${i.key}`}>{i.content}</div> : <button key={i.key} type="button" onClick={i.onSelect}>{i.label}</button>))}</div>
    ),
  };
});

const clickMode = (mode: "gui" | "json") => fireEvent.click(screen.getByRole("button", { name: `settings.${mode}Mode` }));
const save = () => screen.getByRole("button", { name: "action.save" });
async function loadedJson() {
  render(<Settings />);
  await waitFor(() => expect(api.get).toHaveBeenCalled());
  await act(async () => {});
  clickMode("json");
  // JsonCodeEditor 是懒加载：首次挂载要等 chunk 解析
  expect(await screen.findByRole("textbox", { name: "JSON" })).toHaveValue(JSON.stringify({ model: "saved" }, null, 2));
}
function edit(value: string) {
  fireEvent.change(screen.getByRole("textbox", { name: "JSON" }), { target: { value } });
}

describe("Settings draft modes", () => {
  it("preserves JSON changes through GUI and back", async () => {
    await loadedJson();
    edit('{"model":"draft"}');
    clickMode("gui");
    expect(save()).toBeEnabled();
    clickMode("json");
    expect(JSON.parse((screen.getByRole("textbox", { name: "JSON" }) as HTMLTextAreaElement).value)).toEqual({ model: "draft" });
  });

  it("clicking the current JSON tab does not reset the draft", async () => {
    await loadedJson();
    edit('{"model":"draft"}');
    clickMode("json");
    expect(screen.getByRole("textbox", { name: "JSON" })).toHaveValue('{"model":"draft"}');
  });

  it.each(["", "{", '{"model":}', '{"model":"draft",}'])("keeps invalid JSON dirty and blocks GUI switch: %s", async (value) => {
    await loadedJson();
    edit(value);
    expect(save()).toBeEnabled();
    clickMode("gui");
    expect(screen.getByRole("textbox", { name: "JSON" })).toHaveValue(value);
    expect(save()).toBeEnabled();
    expect(api.set).not.toHaveBeenCalled();
  });

  it("formatting-only changes are clean; fixing invalid JSON restores clean state", async () => {
    await loadedJson();
    edit("{");
    expect(save()).toBeEnabled();
    edit(' { "model" : "saved" } ');
    expect(save()).toBeDisabled();
  });

  it("cannot edit or save before initialization; navigation can leave", async () => {
    let resolve!: (value: unknown) => void;
    api.get.mockReturnValue(new Promise((done) => { resolve = done; }));
    const { unmount } = render(<Settings />);
    expect(screen.getByRole("button", { name: "settings.jsonMode" })).toBeInTheDocument();
    expect(save()).toBeDisabled();
    fireEvent.keyDown(window, { key: "s", ctrlKey: true });
    expect(api.set).not.toHaveBeenCalled();
    const proceed = vi.fn();
    requestNavigation(proceed);
    expect(proceed).toHaveBeenCalledOnce();
    unmount();
    await act(async () => resolve({ model: "late" }));
    expect(api.set).not.toHaveBeenCalled();
  });
});

describe("load recommended presets", () => {
  const loadRecommended = async () => {
    render(<Settings />);
    await waitFor(() => expect(presetList).toHaveBeenCalled());
    await act(async () => {});
    fireEvent.click(screen.getByRole("button", { name: /settings\.loadRecommended/ }));
  };
  const two = [
    { id: "oss", name: "oss", config: { model: "default" } },
    { id: "pro", name: "Pro", config: { model: "pro" } },
  ];

  it("1 份：不弹选择框，直接进预览", async () => {
    await loadRecommended();
    expect(document.querySelector("#preset-picker")).toBeNull();
    expect(document.querySelector("#import-diff-modal")).not.toBeNull();
  });

  it("2 份：先弹选择框，选定后进预览", async () => {
    presetList.mockResolvedValue(two);
    await loadRecommended();
    expect(document.querySelector("#preset-picker")).not.toBeNull();
    expect(document.querySelector("#import-diff-modal")).toBeNull();
    fireEvent.click(document.querySelector("#preset-option-pro")!);
    expect(document.querySelector("#preset-picker")).toBeNull();
    expect(document.querySelector("#import-diff-modal")).not.toBeNull();
  });

  it("2 份：取消无副作用", async () => {
    presetList.mockResolvedValue(two);
    await loadRecommended();
    fireEvent.keyDown(document.querySelector("#preset-picker")!, { key: "Escape" });
    await waitFor(() => expect(document.querySelector("#preset-picker")).toBeNull());
    expect(document.querySelector("#import-diff-modal")).toBeNull();
    expect(save()).toBeDisabled();
  });
});

// ── 批次6：GUI 模式全链路（inline 区块 / 保存 / 搜索 / 导入 / 导航守卫 / 归因）──

const guiSections = () => {
  schemaState.sections = [
    { id: "core", labelKey: "settings.sectionCore", fields: [
      { key: "outputStyle", label: "Output", type: "string" },
      { key: "alphaKey", label: "Alpha", type: "string", description: "Alpha desc" },
    ] },
    { id: "permissions", labelKey: "settings.sectionPermissions", fields: [] },
    { id: "env", labelKey: "settings.sectionEnv", fields: [] },
    { id: "sandbox", labelKey: "settings.sectionSandbox", fields: [] },
    { id: "plugins", labelKey: "settings.sectionPlugins", fields: [] },
    { id: "hooks", labelKey: "settings.sectionHooks", fields: [] },
    { id: "status", labelKey: "settings.sectionStatus", fields: [] },
    { id: "advanced", labelKey: "settings.sectionAdvanced", fields: [] },
  ];
};

describe("Settings GUI mode", () => {
  let ioCbs: Array<(entries: Array<{ isIntersecting: boolean; intersectionRatio: number; target: HTMLElement }>) => void>;
  let scrollIntoViewSpy: ReturnType<typeof vi.fn>;

  beforeEach(() => {
    guiSections();
    ioCbs = [];
    scrollIntoViewSpy = vi.fn();
    Element.prototype.scrollIntoView = scrollIntoViewSpy as unknown as Element["scrollIntoView"];
    vi.stubGlobal("ResizeObserver", class { cb: () => void; constructor(cb: () => void) { this.cb = cb; } observe() { this.cb(); } disconnect() {} unobserve() {} });
    vi.stubGlobal("IntersectionObserver", class { cb: any; constructor(cb: any) { ioCbs.push(cb); } observe() {} disconnect() {} unobserve() {} });
  });
  afterEach(() => { schemaState.sections = []; });

  const renderGui = async () => {
    render(<Settings />);
    await waitFor(() => expect(api.get).toHaveBeenCalled());
    await act(async () => {});
  };
  const searchBox = () => {
    if (!screen.queryByPlaceholderText("settings.search")) fireEvent.click(screen.getByTestId("settings-search-toggle"));
    return screen.getByPlaceholderText("settings.search") as HTMLInputElement;
  };

  it("渲染全部 inline 区块与字段卡；字段键入 → config 变化 → dirty 可保存", async () => {
    await renderGui();
    for (const id of ["inline-permissions", "inline-env", "inline-sandbox", "inline-plugins", "inline-hooks", "inline-status"]) {
      expect(screen.getByTestId(id)).toBeInTheDocument();
    }
    expect(screen.getByTestId("field-outputStyle")).toBeInTheDocument();
    // 设计稿核心行（模型 / 努力级别 / 思考 / 记忆 / 署名 / 清理周期 / 通道）不经 FieldRenderer
    expect(screen.getByTestId("claude-row-model")).toBeInTheDocument();
    expect(screen.queryByTestId("field-model")).toBeNull();
    expect(screen.getByTestId("field-def-outputStyle")).toHaveTextContent("hasdef"); // oss 预设 model=default → 有推荐默认
    expect(screen.getByTestId("field-def-alphaKey")).toHaveTextContent("nodef");
    fireEvent.change(screen.getByTestId("field-input-outputStyle"), { target: { value: "draft-x" } });
    expect(screen.getByRole("button", { name: "action.save" })).toBeEnabled();
  });

  it("reset 按钮 → updateField 回推荐默认；env/permissions 回调接线", async () => {
    await renderGui();
    // env 先写（reset 会经配对链往 env 里补 ANTHROPIC_MODEL，顺序反了会把 model 删掉）
    fireEvent.click(screen.getByTestId("env-set"));
    fireEvent.click(screen.getByTestId("perm-set"));
    fireEvent.click(screen.getByTestId("field-reset-outputStyle"));
    fireEvent.click(screen.getByTestId("field-input-alphaKey"));
    expect(screen.getByTestId("field-input-alphaKey")).toHaveValue("");
    fireEvent.change(screen.getByTestId("field-input-alphaKey"), { target: { value: "a" } });
    expect(screen.getByTestId("field-input-alphaKey")).toHaveValue("a");
    fireEvent.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(api.set).toHaveBeenCalled());
    const saved = api.set.mock.calls.at(-1)![2] as Record<string, any>;
    expect(saved.outputStyle).toBe("default");
    expect(saved.env).toMatchObject({ K: "v" });
    expect(saved.permissions).toEqual({ allow: ["x"] });
    expect(saved.alphaKey).toBe("a");
    expect(await screen.findByText("settings.saved")).toBeInTheDocument();
  });

  it("保存失败 → 不改 baseline，无 toast", async () => {
    api.set.mockRejectedValueOnce(new Error("db locked"));
    await renderGui();
    fireEvent.change(screen.getByTestId("field-input-alphaKey"), { target: { value: "a" } });
    fireEvent.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(api.set).toHaveBeenCalled());
    expect(screen.queryByText("settings.saved")).toBeNull();
  });

  it("Cmd+S dirty 时保存；搜索命中 section / field / 无命中空态", async () => {
    await renderGui();
    fireEvent.change(screen.getByTestId("field-input-alphaKey"), { target: { value: "a" } });
    fireEvent.keyDown(window, { key: "s", metaKey: true });
    await waitFor(() => expect(api.set).toHaveBeenCalled());

    // section 标签命中 → 显示整节字段
    fireEvent.change(searchBox(), { target: { value: "sectionCore" } });
    expect(screen.getByTestId("field-input-outputStyle")).toBeInTheDocument();
    // 字段 key 命中 → 只显示命中字段（model 被过滤）
    fireEvent.change(searchBox(), { target: { value: "alphakey" } });
    expect(screen.queryByTestId("field-input-outputStyle")).toBeNull();
    expect(screen.getByTestId("field-input-alphaKey")).toBeInTheDocument();
    // 无命中 → 空态提示
    fireEvent.change(searchBox(), { target: { value: "no-such-thing" } });
    expect(screen.getByText("settings.searchNoMatch")).toBeInTheDocument();
  });

  it("loadRecommended：空 presets → toast；同配置 → noRecommendedDiff；有 diff → 弹窗应用", async () => {
    // 场景 A：无预设 → empty toast
    presetList.mockResolvedValue([]);
    const ra = render(<Settings />);
    await waitFor(() => expect(api.get).toHaveBeenCalled());
    await act(async () => {});
    fireEvent.click(screen.getAllByRole("button", { name: /settings\.loadRecommended/ })[0]);
    expect(await screen.findByText("settings.preset.empty")).toBeInTheDocument();
    ra.unmount();

    // 场景 B：与当前配置一致 → 无 diff toast（需新挂载读取新预设清单）
    presetList.mockResolvedValue([{ id: "oss", name: "oss", config: { model: "saved" } }]);
    const rb = render(<Settings />);
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(2));
    await act(async () => {});
    fireEvent.click(screen.getAllByRole("button", { name: /settings\.loadRecommended/ })[0]);
    expect(await screen.findByText("settings.noRecommendedDiff")).toBeInTheDocument();
    rb.unmount();

    // 场景 C：有 diff → 弹窗应用
    presetList.mockResolvedValue([{ id: "oss", name: "oss", config: { outputStyle: "pro", brand: "x" } }]);
    const rc = render(<Settings />);
    await waitFor(() => expect(api.get).toHaveBeenCalledTimes(3));
    await act(async () => {});
    fireEvent.click(screen.getAllByRole("button", { name: /settings\.loadRecommended/ })[0]);
    await waitFor(() => expect(screen.getByTestId("import-diff-modal")).toBeInTheDocument());
    expect(screen.getByTestId("import-title")).toHaveTextContent("outputStyle");
    fireEvent.click(screen.getByTestId("import-apply"));
    await waitFor(() => expect(screen.getByText("settings.loadedRecommended")).toBeInTheDocument());
    fireEvent.change(searchBox(), { target: { value: "sectionCore" } });
    expect((screen.getByTestId("field-input-outputStyle") as HTMLInputElement).value).toBe("pro");
    expect((screen.getByTestId("field-input-alphaKey") as HTMLInputElement).value).toBe("");
    rc.unmount();
  });

  it("从 Claude Code 导入：无 diff toast / 弹窗应用 / 失败 toast", async () => {
    const readDefault = (await import("../services/api")).claudeSettingsImportApi.readDefault as ReturnType<typeof vi.fn>;
    await renderGui();
    readDefault.mockResolvedValueOnce({ model: "saved" });
    fireEvent.click(screen.getByRole("button", { name: /settings\.importFromClaudeCode/ }));
    expect(await screen.findByText("settings.noDiff")).toBeInTheDocument();

    readDefault.mockResolvedValueOnce({ alphaKey: "z2" });
    fireEvent.click(screen.getByRole("button", { name: /settings\.importFromClaudeCode/ }));
    await waitFor(() => expect(screen.getByTestId("import-diff-modal")).toBeInTheDocument());
    expect(screen.getByTestId("import-title")).toHaveTextContent("alphaKey");
    fireEvent.click(screen.getByTestId("import-apply"));
    await waitFor(() => expect(screen.getByText("settings.imported")).toBeInTheDocument());
    fireEvent.change(searchBox(), { target: { value: "sectionCore" } });
    expect((screen.getByTestId("field-input-alphaKey") as HTMLInputElement).value).toBe("z2");

    readDefault.mockRejectedValueOnce(new Error("no file"));
    fireEvent.click(screen.getByRole("button", { name: /settings\.importFromClaudeCode/ }));
    expect(await screen.findByText(/settings\.importFailed/)).toBeInTheDocument();
  });

  it("导航守卫：Save and leave / Discard / Cancel", async () => {
    await renderGui();
    fireEvent.change(screen.getByTestId("field-input-alphaKey"), { target: { value: "a" } });
    expect(screen.getByRole("button", { name: "action.save" })).toBeEnabled();
    const proceed = vi.fn();
    const cancel = vi.fn();
    await act(async () => { requestNavigation(proceed, cancel); });
    expect(screen.getByTestId("unsaved-modal")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "settings.saveAndLeave" }));
    await waitFor(() => expect(proceed).toHaveBeenCalled());
    expect(api.set).toHaveBeenCalled();
    expect(screen.queryByTestId("unsaved-modal")).toBeNull();

    fireEvent.change(screen.getByTestId("field-input-outputStyle"), { target: { value: "y" } });
    const proceed2 = vi.fn();
    const cancel2 = vi.fn();
    await act(async () => { requestNavigation(proceed2, cancel2); });
    fireEvent.click(screen.getByRole("button", { name: "settings.discardChanges" }));
    expect(proceed2).toHaveBeenCalled();
    expect(screen.queryByTestId("unsaved-modal")).toBeNull();

    fireEvent.change(screen.getByTestId("field-input-outputStyle"), { target: { value: "z" } });
    const proceed3 = vi.fn();
    const cancel3 = vi.fn();
    await act(async () => { requestNavigation(proceed3, cancel3); });
    fireEvent.click(screen.getByRole("button", { name: "action.cancel" }));
    expect(cancel3).toHaveBeenCalled();
    expect(proceed3).not.toHaveBeenCalled();
  });

  it("config 加载失败 → console.error；advanced 归因编辑", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    api.get.mockRejectedValueOnce(new Error("boom"));
    render(<Settings />);
    await waitFor(() => expect(errSpy).toHaveBeenCalled());
    errSpy.mockRestore();
  });

  it("归因：自定义态 commit / pr 输入 → attribution 键写入；全清空 → 保留空串（= 隐藏署名）", async () => {
    api.get.mockResolvedValue({ model: "saved", attribution: { commit: "seed", pr: "" } });
    await renderGui();
    const inputs = [screen.getByLabelText("settings.attribution.commit"), screen.getByLabelText("settings.attribution.pr")] as HTMLInputElement[];
    expect(inputs).toHaveLength(2);
    fireEvent.change(inputs[0], { target: { value: "Lu <lu@x>" } });
    fireEvent.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect(api.set).toHaveBeenCalled());
    expect((api.set.mock.calls.at(-1)![2] as any).attribution.commit).toBe("Lu <lu@x>");
    fireEvent.change(inputs[0], { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "action.save" }));
    await waitFor(() => expect((api.set.mock.calls.at(-1)![2] as any).attribution).toEqual({ commit: "", pr: "" }));
  });

  it("load 异常路径（storage 空时回填推荐配置）", async () => {
    api.get.mockResolvedValueOnce(null);
    render(<Settings />);
    await waitFor(() => expect(api.set).not.toHaveBeenCalled());
    await act(async () => {});
    // 空存储 → 用 oss 预设默认配置填充（model=default）
    fireEvent.change(searchBox(), { target: { value: "sectionCore" } });
    expect((screen.getByTestId("field-input-outputStyle") as HTMLInputElement).value).toBe("default");
  });
});
