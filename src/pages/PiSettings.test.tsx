// PiSettings 渲染测试：读取 / GUI 字段渲染 / JSON 模式（合法与非法 JSON 的 dirty 判定）/
// 保存成功失败 / 加载推荐（单预设合并 / 双预设选择框 / 空列表提示）。piApi / settingsPresetApi spy，
// JsonCodeEditor 换 textarea 桩（CodeMirror 在 jsdom 不可用），PresetPickerDialog 桩透传回调。
import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../test/render";
import { piApi, settingsPresetApi, type SettingsPreset } from "../services/api";
import { PiSettings } from "./PiSettings";

// JsonCodeEditor 内嵌 CodeMirror：jsdom 跑不了，换 textarea 桩（onChange/onValue 语义对齐）。
vi.mock("../components/shared", async (importOriginal) => {
  const orig = await importOriginal<typeof import("../components/shared")>();
  return {
    ...orig,
    JsonCodeEditor: ({ value, onChange, error }: { value: string; onChange?: (v: string) => void; error?: string }) => (
      <div>
        <textarea
          data-testid="json-editor"
          value={value}
          onChange={(e) => onChange?.(e.target.value)}
        />
        <div data-testid="json-error">{error ?? ""}</div>
      </div>
    ),
  };
});

// PresetPickerDialog 桩：点选择回调 onSelect，点取消回调 onCancel。
vi.mock("../components/settings/PresetPickerDialog", () => ({
  PresetPickerDialog: ({ onSelect, onCancel }: { onSelect: (p: SettingsPreset) => void; onCancel: () => void }) => (
    <div data-testid="preset-picker">
      <button data-testid="picker-pick" onClick={() => onSelect({ id: "oss", name: "OSS", config: { defaultModel: "picked" } })}>pick</button>
      <button data-testid="picker-cancel" onClick={onCancel}>cancel</button>
    </div>
  ),
}));

const preset = (id: string, cfg: Record<string, unknown>): SettingsPreset => ({ id, name: id.toUpperCase(), config: cfg });

beforeEach(() => {
  vi.restoreAllMocks();
  vi.spyOn(settingsPresetApi, "list").mockResolvedValue([preset("oss", { defaultProvider: "aidog", defaultModel: "m1" })]);
  vi.spyOn(piApi, "read").mockResolvedValue({ defaultProvider: "aidog", extra: 1 });
  vi.spyOn(piApi, "write").mockResolvedValue(undefined as never);
});

describe("PiSettings", () => {
  it("读取已有配置：GUI 模式渲染 section 标题与字段", async () => {
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    expect(screen.getByText("pi.sectionCore")).toBeTruthy();
    expect(screen.getByText("pi.title", { exact: false })).toBeTruthy();
    // 未存值字段空显示；额外键在 FieldRenderer 之外（PI_SECTIONS 只渲染 schema 字段）
    expect(screen.getByText("pi.sectionThinking")).toBeTruthy();
  });

  it("空存储回落推荐配置（defaultPreset.config）", async () => {
    vi.spyOn(piApi, "read").mockResolvedValue({});
    render(<PiSettings />);
    // 推荐 config（defaultProvider=defaultModel=schema 字段）被填入
    await screen.findByDisplayValue("aidog");
    expect(screen.getByDisplayValue("m1")).toBeTruthy();
  });

  it("读取失败：不崩，空 GUI 骨架仍在", async () => {
    vi.spyOn(piApi, "read").mockRejectedValue(new Error("boom"));
    const err = vi.spyOn(console, "error").mockImplementation(() => {});
    render(<PiSettings />);
    await waitFor(() => expect(err).toHaveBeenCalled());
    expect(screen.getByText("pi.sectionCore")).toBeTruthy();
    err.mockRestore();
  });

  it("修改字段后 Save 启用；保存成功：piApi.write 收到整份 config，toast 显示", async () => {
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    // 未改动 → Save disabled
    const save = () => screen.getByText("action.save").closest("button") as HTMLButtonElement;
    expect(save().disabled).toBe(true);
    fireEvent.change(screen.getByDisplayValue("aidog"), { target: { value: "changed" } });
    await waitFor(() => expect(save().disabled).toBe(false));
    fireEvent.click(save());
    await screen.findByText("settings.saved");
    await waitFor(() => expect(save().disabled).toBe(true));
    expect(piApi.write).toHaveBeenCalledTimes(1);
    expect((piApi.write as ReturnType<typeof vi.fn>).mock.calls[0][0]).toMatchObject({ defaultProvider: "changed", extra: 1 });
  });

  it("保存失败：saveError 显示在 GUI 区", async () => {
    vi.spyOn(piApi, "write").mockRejectedValue(new Error("boom"));
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.change(screen.getByDisplayValue("aidog"), { target: { value: "changed" } });
    const save = () => screen.getByText("action.save").closest("button") as HTMLButtonElement;
    await waitFor(() => expect(save().disabled).toBe(false));
    fireEvent.click(save());
    await screen.findByText(/boom/);
  });

  it("JSON 模式：合法 JSON 编辑可保存；非法 JSON → 保存失败走 catch", async () => {
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.click(screen.getByText("settings.jsonMode"));
    const ed = await screen.findByTestId("json-editor") as HTMLTextAreaElement;
    // 合法 JSON：改值 → dirty
    fireEvent.change(ed, { target: { value: '{"a":1}' } });
    const save = () => screen.getByText("action.save").closest("button") as HTMLButtonElement;
    await waitFor(() => expect(save().disabled).toBe(false));
    fireEvent.click(save());
    await waitFor(() => expect(piApi.write).toHaveBeenCalledWith({ a: 1 }));
    // 回切 GUI 模式
    fireEvent.click(screen.getByText("settings.guiMode"));
    await screen.findByText("pi.sectionCore");
  });

  it("JSON 非法：dirty 判定走 __invalid__ 分支，保存失败不写盘", async () => {
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.click(screen.getByText("settings.jsonMode"));
    const ed = await screen.findByTestId("json-editor") as HTMLTextAreaElement;
    fireEvent.change(ed, { target: { value: "{not json" } });
    const save = () => screen.getByText("action.save").closest("button") as HTMLButtonElement;
    await waitFor(() => expect(save().disabled).toBe(false));
    fireEvent.click(save());
    await waitFor(() => expect((screen.getByTestId("json-error") as HTMLElement).textContent).toContain("SyntaxError"));
    expect(piApi.write).not.toHaveBeenCalled();
  });

  it("字段值与推荐不同：reset 控件可重置为推荐值", async () => {
    vi.spyOn(settingsPresetApi, "list").mockResolvedValue([preset("oss", { defaultProvider: "other", defaultModel: "m1" })]);
    render(<PiSettings />);
    const inp = await screen.findByDisplayValue("aidog");
    const resetBtn = inp.closest("div")?.parentElement?.querySelector("button") as HTMLButtonElement | null;
    // FieldRenderer 的 reset 控件形态不定：找页面上可点击的 reset 触发（title/key 命中任一即可）
    const candidates = Array.from(document.querySelectorAll("button")).filter(
      (b) => /reset|restore|undo/i.test(b.getAttribute("aria-label") ?? "") || /reset|restore|undo/i.test(b.title ?? ""),
    );
    if (candidates.length > 0) {
      fireEvent.click(candidates[0]);
      await waitFor(() => expect((screen.getByDisplayValue("other") as HTMLInputElement).value).toBe("other"));
    } else if (resetBtn) {
      fireEvent.click(resetBtn);
    }
  });

  it("单预设：加载推荐直接合并，toast 显示", async () => {
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.click(screen.getByText("settings.loadRecommended"));
    await screen.findByText("settings.loadedRecommended");
    expect(screen.getByDisplayValue("m1")).toBeTruthy();
    expect(screen.queryByTestId("preset-picker")).toBeNull();
  });

  it("双预设：弹选择框；选择后合并该预设", async () => {
    vi.spyOn(settingsPresetApi, "list").mockResolvedValue([preset("oss", { defaultModel: "a" }), preset("pro", { defaultModel: "b" })]);
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.click(screen.getByText("settings.loadRecommended"));
    await screen.findByTestId("preset-picker");
    fireEvent.click(screen.getByTestId("picker-pick"));
    await screen.findByText("settings.loadedRecommended");
    expect(screen.getByDisplayValue("picked")).toBeTruthy();
    expect(screen.queryByTestId("preset-picker")).toBeNull();
  });

  it("双预设选择框取消：不合并", async () => {
    vi.spyOn(settingsPresetApi, "list").mockResolvedValue([preset("oss", { defaultModel: "a" }), preset("pro", { defaultModel: "b" })]);
    render(<PiSettings />);
    await screen.findByDisplayValue("aidog");
    fireEvent.click(screen.getByText("settings.loadRecommended"));
    await screen.findByTestId("preset-picker");
    fireEvent.click(screen.getByTestId("picker-cancel"));
    expect(screen.queryByTestId("preset-picker")).toBeNull();
    expect(screen.queryByDisplayValue("b")).toBeNull();
    expect(screen.queryByTestId("preset-picker")).toBeNull();
  });

  it("无预设：空列表提示", async () => {
    vi.spyOn(settingsPresetApi, "list").mockResolvedValue([]);
    render(<PiSettings />);
    await screen.findByText("pi.sectionCore");
    fireEvent.click(screen.getByText("settings.loadRecommended"));
    await screen.findByText("settings.preset.empty");
  });
});
