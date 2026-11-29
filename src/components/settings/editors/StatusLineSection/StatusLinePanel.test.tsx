import { describe, it, expect, vi } from "vitest";
import { render, screen, fireEvent, cleanup } from "@testing-library/react";
import { StatusLinePanel } from "./StatusLinePanel";
import { SEGMENT_DEF_MAP } from "../../statusline-gen";

vi.mock("../../../../services/api", () => ({
  statuslineApi: { preview: vi.fn().mockResolvedValue("print('preview')") },
}));

const t = ((_k: string, d?: string) => d ?? _k) as never;

// 官方新增字段对应的 segment，设置页添加菜单必须能选到。
const NEW_TYPES = [
  "spend-limit", "prompt-cache", "fast-mode", "worktree-path",
  "worktree-original-cwd", "pr-kind", "agent-type", "task-description", "task-effort",
];

function open(scriptType: "statusline" | "subagent") {
  render(
    <StatusLinePanel
      config={{ [scriptType === "statusline" ? "_aidog_statusline" : "_aidog_subagent_statusline"]: { enabled: true, mode: "builtin" } }}
      updateField={() => {}}
      scriptType={scriptType}
      t={t}
    />,
  );
  fireEvent.click(screen.getByTestId("sl-add-toggle"));
}

describe("StatusLinePanel 新增段不存默认前缀", () => {
  it("新增 context-cache 段后 options 不含 prefix", () => {
    const updateField = vi.fn();
    render(
      <StatusLinePanel
        config={{ _aidog_statusline: { enabled: true, mode: "builtin", segments: [] } }}
        updateField={updateField}
        scriptType="statusline"
        t={t}
      />,
    );
    fireEvent.click(screen.getByTestId("sl-add-toggle"));
    fireEvent.click(screen.getByTestId("sl-add-context-cache"));
    const segs = updateField.mock.calls.at(-1)?.[1]?.segments;
    expect(segs?.at(-1)?.type).toBe("context-cache");
    expect(segs?.at(-1)?.options).not.toHaveProperty("prefix");
    expect(segs?.at(-1)?.options).toHaveProperty("mode", "tokens");
  });
});

describe("StatusLinePanel 添加菜单", () => {
  it("既有 segment 仍可选（基线）", () => {
    open("statusline");
    expect(screen.getByTestId("sl-add-pr-state")).toBeTruthy();
  });

  it.each(NEW_TYPES)("新 segment %s 可在添加菜单选到且有定义", (type) => {
    open("statusline");
    expect(screen.getByTestId(`sl-add-${type}`)).toBeTruthy();
    expect(SEGMENT_DEF_MAP.get(type as never)).toBeTruthy();
  });
});

// ── 全交互扩展：行内开关 / 行头操作 / 编辑弹窗 / 模式切换 / 脚本预览 ──

const SEG_A = { id: "s1", type: "model", enabled: true, newline: false, options: {} };
const SEG_B = { id: "s2", type: "pr-state", enabled: true, newline: true, options: {} };

function renderBuiltin(updateField = vi.fn()) {
  render(
    <StatusLinePanel
      config={{ _aidog_statusline: { enabled: true, mode: "builtin", segments: [SEG_A, SEG_B] } }}
      updateField={updateField}
      scriptType="statusline"
      t={t}
    />,
  );
  return updateField;
}

/** 列表里带开关的行（glass-surface 容器，按渲染顺序 = segments 顺序）。 */
function rowDivs() {
  return Array.from(document.body.querySelectorAll("div.glass-surface")).filter(
    (d) => d.querySelector('[role="switch"]'),
  );
}

describe("StatusLinePanel — 行内交互（builtin）", () => {
  it("行开关 / 换行标记 / 删除段各触发 updateSegments", () => {
    document.body.innerHTML = "";
    const updateField = renderBuiltin();
    const rows = rowDivs();
    expect(rows).toHaveLength(2);
    // 行开关：关掉第二段（normalizeSegments 会剥首段 newline，newline 断言用第二段）
    fireEvent.click(rows[1].querySelector('[role="switch"]')!);
    const afterToggle = updateField.mock.calls.at(-1)?.[1]?.segments;
    expect(afterToggle[1].enabled).toBe(false);
    // 换行标记 ↵：给第二段保持 newline（点击后仍 true）
    const rowButtons = Array.from(rows[1].querySelectorAll("button"));
    fireEvent.click(rowButtons.at(-3)!);
    expect(updateField.mock.calls.at(-1)?.[1]?.segments[1].newline).toBe(false); // ↵ 已带 newline，点击后翻回 false
    // 删除第二段（行内最后一个按钮）
    fireEvent.click(rowButtons.at(-1)!);
    const afterDelete = updateField.mock.calls.at(-1)?.[1]?.segments as typeof SEG_A[];
    expect(afterDelete.some((s) => s.id === "s2")).toBe(false);
  });

  it("行头（每行首段都有）：对齐循环 + 删整行", () => {
    document.body.innerHTML = "";
    const updateField = renderBuiltin();
    // 两行各有行头：[0]=s1 行，[1]=s2 行；对 s2 行做对齐循环与删整行
    const alignBtns = screen.getAllByTitle("statusline.rowAlign");
    expect(alignBtns).toHaveLength(2);
    fireEvent.click(alignBtns[1]);
    const afterAlign = updateField.mock.calls.at(-1)?.[1]?.segments;
    expect(afterAlign.find((s: typeof SEG_B) => s.id === "s2").align).toBe("center");
    fireEvent.click(screen.getAllByTitle("Delete row")[1]);
    const afterDelete = updateField.mock.calls.at(-1)?.[1]?.segments as typeof SEG_A[];
    expect(afterDelete.some((s) => s.id === "s2")).toBe(false);
    expect(afterDelete.some((s) => s.id === "s1")).toBe(true);
  });

  it("编辑弹窗：打开后保存回写 patch", async () => {
    document.body.innerHTML = "";
    const updateField = renderBuiltin();
    const rows = rowDivs();
    const rowButtons = Array.from(rows[0].querySelectorAll("button"));
    fireEvent.click(rowButtons.at(-2)!); // edit（行内按钮序：switch、↵、edit、delete）
    const save = await vi.waitFor(() => {
      const el = screen.getByTestId("sl-seg-save");
      return el;
    });
    fireEvent.click(save);
    expect(updateField.mock.calls.at(-1)?.[1]?.segments[0].id).toBe("s1");
  });

  it("脚本预览开关触发 preview RPC 并展开 pre", async () => {
    document.body.innerHTML = "";
    const { statuslineApi } = await import("../../../../services/api");
    renderBuiltin();
    fireEvent.click(screen.getByRole("button", { name: /Script Preview/ }));
    await vi.waitFor(() => expect((statuslineApi as { preview: ReturnType<typeof vi.fn> }).preview).toHaveBeenCalled());
    expect(document.body.querySelector("pre")).not.toBeNull();
  });

  it("添加菜单项 hover 高亮（mouseenter/leave）", () => {
    document.body.innerHTML = "";
    renderBuiltin();
    fireEvent.click(screen.getByTestId("sl-add-toggle"));
    const item = screen.getByTestId("sl-add-model");
    fireEvent.mouseEnter(item);
    expect(item.style.background).toBe("var(--bg-glass)");
    fireEvent.mouseLeave(item);
    expect(item.style.background === "var(--bg-glass)").toBe(false);
  });
});

describe("StatusLinePanel — custom 模式", () => {
  it("模式切换清 native 字段；command 键入回写；Apply 写 native 字段", () => {
    cleanup();
    const updateField = renderBuiltin();
    fireEvent.click(screen.getByText("Custom script"));
    // switchMode：清 fieldName + 写 mode
    expect(updateField).toHaveBeenCalledWith("statusLine", undefined);
    expect(updateField).toHaveBeenLastCalledWith("_aidog_statusline", expect.objectContaining({ mode: "custom" }));

    cleanup();
    const uf2 = vi.fn();
    render(
      <StatusLinePanel
        config={{ _aidog_statusline: { enabled: true, mode: "custom", customCommand: "~/.claude/x.sh" } }}
        updateField={uf2}
        scriptType="statusline"
        t={t}
      />,
    );
    const editable = screen.getByPlaceholderText("~/.claude/my-statusline.sh or an inline command");
    fireEvent.change(editable, { target: { value: "bash new.sh" } });
    expect(uf2).toHaveBeenLastCalledWith(
      "_aidog_statusline",
      expect.objectContaining({ customCommand: "bash new.sh" }),
    );
    fireEvent.click(screen.getByText("Apply custom script"));
    expect(uf2).toHaveBeenLastCalledWith(
      "statusLine",
      expect.objectContaining({ type: "command", command: "~/.claude/x.sh" }),
    );
  });
});
