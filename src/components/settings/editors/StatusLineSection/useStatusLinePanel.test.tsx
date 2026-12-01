// useStatusLinePanel 覆盖率测试（批次 10）：派生态 / toggle / setOption / deleteRow / 脚本预览 effect /
// 自定义应用 / 模式切换 / 加段 / 加行 / 重置 / 行对齐轮换。statuslineApi mock，其余真实。
import { describe, it, expect, vi, beforeEach } from "vitest";
import { renderHook, act } from "@testing-library/react";
import { useStatusLinePanel } from "./useStatusLinePanel";
import { DEFAULT_SEGMENTS, type StatusLineSegment } from "../../statusline-gen";

const m = vi.hoisted(() => ({ preview: vi.fn() }));
vi.mock("../../../../services/api", () => ({ statuslineApi: { preview: m.preview } }));

const seg = (id: string, over: Partial<StatusLineSegment> = {}): StatusLineSegment =>
  ({ id, type: "model", enabled: true, newline: false, options: {}, ...over });

beforeEach(() => {
  vi.clearAllMocks();
  m.preview.mockResolvedValue("#!/usr/bin/env python3");
});

function open(config: Record<string, any>, scriptType: "statusline" | "subagent" = "statusline") {
  const updateField = vi.fn();
  const h = renderHook(({ cfg }: { cfg: Record<string, any> }) =>
    useStatusLinePanel({ config: cfg, updateField, scriptType }),
    { initialProps: { cfg: config } },
  );
  return { updateField, ...h };
}

describe("派生态", () => {
  it("main：aidogKey/fieldName/默认 builtin；subagent 对称", () => {
    const main = open({});
    expect(main.result.current.aidogKey).toBe("_aidog_statusline");
    expect(main.result.current.fieldName).toBe("statusLine");
    expect(main.result.current.isMain).toBe(true);
    expect(main.result.current.mode).toBe("builtin");
    expect(main.result.current.enabled).toBe(false);
    expect(main.result.current.segments).toEqual(DEFAULT_SEGMENTS);
    main.unmount();
    const sub = open({}, "subagent");
    expect(sub.result.current.aidogKey).toBe("_aidog_subagent_statusline");
    expect(sub.result.current.fieldName).toBe("subagentStatusLine");
    expect(sub.result.current.isMain).toBe(false);
    expect(sub.result.current.defaultSegments.length).toBeGreaterThan(0);
    expect(sub.result.current.defaultSegments).not.toEqual(DEFAULT_SEGMENTS);
  });

  it("custom 模式 + customCommand 提取；segments 缺省克隆默认", () => {
    const { result } = open({ _aidog_statusline: { mode: "custom", customCommand: "cmd", enabled: true } });
    expect(result.current.mode).toBe("custom");
    expect(result.current.customCommand).toBe("cmd");
    expect(result.current.enabled).toBe(true);
    // 非字符串 customCommand → ""
    const { result: r2 } = open({ _aidog_statusline: { customCommand: 42 } });
    expect(r2.current.customCommand).toBe("");
  });
});

describe("handleToggle / setOption / updateSegments", () => {
  it("开：写 enabled true；关：清 fieldName 且写 enabled false", () => {
    const { updateField, result } = open({ _aidog_statusline: { enabled: true } });
    act(() => result.current.handleToggle(false));
    const calls = updateField.mock.calls;
    expect(calls.some(([f, v]) => f === "statusLine" && v === undefined)).toBe(true);
    expect(calls.some(([f, v]) => f === "_aidog_statusline" && v.enabled === false)).toBe(true);
    updateField.mockClear();
    act(() => result.current.handleToggle(true));
    expect(updateField.mock.calls.at(-1)?.[1]).toMatchObject({ enabled: true });
  });

  it("setOption：值写入；undefined 删键", () => {
    const { updateField, result } = open({ _aidog_statusline: { enabled: true, padding: "2" } });
    act(() => result.current.setOption("padding", "5"));
    expect(updateField.mock.calls.at(-1)?.[1]).toEqual({ enabled: true, padding: "5" });
    act(() => result.current.setOption("padding", undefined));
    expect(updateField.mock.calls.at(-1)?.[1]).toEqual({ enabled: true });
  });

  it("updateSegments 走 normalizeSegments 落盘", () => {
    const { updateField, result } = open({});
    act(() => result.current.updateSegments([seg("a", { options: { prefix: "x" } })]));
    const written = updateField.mock.calls.at(-1)?.[1];
    expect(written.segments).toHaveLength(1);
    expect(written.segments[0].id).toBe("a");
  });
});

describe("deleteRow", () => {
  const cfg = { _aidog_statusline: { enabled: true, segments: [seg("a", { newline: true }), seg("b"), seg("c", { newline: true })] } };

  it("按当前分组删整行（b 随行首 a 归 [a,b] 行）；未知 id 无操作", () => {
    const { updateField, result, rerender } = open(cfg);
    act(() => result.current.deleteRow("b"));
    expect(updateField.mock.calls.at(-1)?.[1].segments.map((s: StatusLineSegment) => s.id)).toEqual(["c"]);
    rerender({ cfg });
    act(() => result.current.deleteRow("a"));
    expect(updateField.mock.calls.at(-1)?.[1].segments.map((s: StatusLineSegment) => s.id)).toEqual(["c"]);
    rerender({ cfg });
    act(() => result.current.deleteRow("c"));
    expect(updateField.mock.calls.at(-1)?.[1].segments.map((s: StatusLineSegment) => s.id)).toEqual(["a", "b"]);
    rerender({ cfg });
    const before = updateField.mock.calls.length;
    act(() => result.current.deleteRow("zz"));
    expect(updateField.mock.calls.length).toBe(before);
  });
});

describe("脚本预览 effect", () => {
  it("showScript + enabled + builtin 才调 preview 并回填；失败 console.error", async () => {
    const errSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    const stored = { enabled: true, mode: "builtin", segments: [] };
    const { result, rerender } = open({ _aidog_statusline: { ...stored } });
    // 未开 showScript：不调
    expect(m.preview).not.toHaveBeenCalled();
    act(() => result.current.setShowScript(true));
    rerender({ cfg: { _aidog_statusline: { ...stored } } });
    await act(async () => { await Promise.resolve(); });
    expect(m.preview).toHaveBeenCalledWith("statusline", expect.objectContaining({ enabled: true }));
    expect(result.current.scriptPreview).toBe("#!/usr/bin/env python3");
    // 失败分支
    m.preview.mockRejectedValueOnce(new Error("boom"));
    act(() => result.current.setShowScript(false));
    act(() => result.current.setShowScript(true));
    rerender({ cfg: { _aidog_statusline: { ...stored } } });
    await act(async () => { await Promise.resolve(); });
    expect(errSpy).toHaveBeenCalled();
    errSpy.mockRestore();
  });

  it("custom 模式不调 preview", async () => {
    const stored = { enabled: true, mode: "custom" };
    const { result, rerender } = open({ _aidog_statusline: { ...stored } });
    act(() => result.current.setShowScript(true));
    rerender({ cfg: { _aidog_statusline: { ...stored } } });
    await act(async () => { await Promise.resolve(); });
    expect(m.preview).not.toHaveBeenCalled();
  });
});

describe("handleApplyCustom / switchMode", () => {
  it("空命令清字段；非空写 command（main 带官选项）；subagent 不带", () => {
    const { updateField, result, rerender } = open({ _aidog_statusline: { customCommand: "  my-cmd  " } });
    act(() => result.current.handleApplyCustom());
    const v = updateField.mock.calls.at(-1)?.[1];
    expect(v).toMatchObject({ type: "command", command: "my-cmd" });
    updateField.mockClear();
    // 命令清空后（rerender 反映新 config）再应用 → 清字段
    rerender({ cfg: { _aidog_statusline: { customCommand: "   " } } });
    act(() => result.current.handleApplyCustom());
    expect(updateField.mock.calls.at(-1)).toEqual(["statusLine", undefined]);
    updateField.mockClear();
    const sub = open({ _aidog_subagent_statusline: { customCommand: "cmd2" } }, "subagent");
    act(() => sub.result.current.handleApplyCustom());
    expect(sub.updateField.mock.calls.at(-1)?.[1]).toEqual({ type: "command", command: "cmd2" });
  });

  it("switchMode：同模不动；切换清 fieldName 并写 mode", () => {
    const { updateField, result } = open({ _aidog_statusline: { mode: "builtin" } });
    act(() => result.current.switchMode("builtin"));
    expect(updateField).not.toHaveBeenCalled();
    act(() => result.current.switchMode("custom"));
    const calls = updateField.mock.calls;
    expect(calls.some(([f, v]) => f === "statusLine" && v === undefined)).toBe(true);
    expect(calls.some(([f, v]) => f === "_aidog_statusline" && v.mode === "custom")).toBe(true);
  });
});

describe("addSegment / addRow / resetToDefaultLayout", () => {
  it("addSegment 已知类型追加并收菜单；未知类型无操作", () => {
    const { updateField, result } = open({ _aidog_statusline: { enabled: true, segments: [] } });
    act(() => { result.current.setShowAddMenu(true); result.current.addSegment("context-pct"); });
    const written = updateField.mock.calls.at(-1)?.[1];
    expect(written.segments).toHaveLength(1);
    expect(written.segments[0].type).toBe("context-pct");
    expect(written.segments[0].enabled).toBe(true);
    expect(result.current.showAddMenu).toBe(false);
    const before = updateField.mock.calls.length;
    act(() => result.current.addSegment("nope" as never));
    expect(updateField.mock.calls.length).toBe(before);
  });

  it("addRow：空列表首行无 newline；已有段落后续行 newline", () => {
    const cfg0 = { _aidog_statusline: { enabled: true, segments: [] } };
    const { updateField, result, rerender } = open(cfg0);
    act(() => result.current.addRow());
    expect(updateField.mock.calls.at(-1)?.[1].segments[0].newline).toBe(false);
    const cfg1 = { _aidog_statusline: { enabled: true, segments: updateField.mock.calls.at(-1)?.[1].segments } };
    rerender({ cfg: cfg1 });
    act(() => result.current.addRow());
    expect(updateField.mock.calls.at(-1)?.[1].segments[1].newline).toBe(true);
  });

  it("resetToDefaultLayout 写回默认布局深拷贝", () => {
    const { updateField, result } = open({});
    act(() => result.current.resetToDefaultLayout());
    const written = updateField.mock.calls.at(-1)?.[1].segments;
    expect(written).toEqual(DEFAULT_SEGMENTS);
    expect(written[0]).not.toBe(DEFAULT_SEGMENTS[0]);
  });
});

describe("cycleRowAlign", () => {
  const cfg = { _aidog_statusline: { enabled: true, segments: [seg("a", { newline: true }), seg("b")] } };

  it("行 leader 轮换 left→center→right；未知 seg 无操作", () => {
    const { updateField, result, rerender } = open(cfg);
    act(() => result.current.cycleRowAlign("b"));
    expect(updateField.mock.calls.at(-1)?.[1].segments[0].align).toBe("center");
    rerender({ cfg: { _aidog_statusline: { enabled: true, segments: [seg("a", { newline: true }), seg("b")] } } });
    act(() => result.current.cycleRowAlign("a"));
    expect(updateField.mock.calls.at(-1)?.[1].segments[0].align).toBe("center");
    rerender({ cfg });
    const before = updateField.mock.calls.length;
    act(() => result.current.cycleRowAlign("zz"));
    expect(updateField.mock.calls.length).toBe(before);
  });
});
