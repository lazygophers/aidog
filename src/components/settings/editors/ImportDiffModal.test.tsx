// ImportDiffModal 就近测试（批次 8 覆盖率）：叶子/父节点选择、tri-state、toggleAll、apply/onClose。
// 断言锚 i18n key（test/render 隔离 i18n 缺 key 回 key 本身），不锚译文。
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "../../../test/render";

vi.mock("../../../services/api", () => ({ getManagedPaths: vi.fn(async () => []) }));
vi.mock("../../shared", () => ({ makeRipple: vi.fn() }));
vi.mock("@/components/ui/button", () => ({
  Button: ({ children, variant: _variant, className: _c, ...props }: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: string }) => (
    <button {...props} data-testid={props["data-testid"] ?? "button"}>{children}</button>
  ),
}));
vi.mock("@/components/ui/dialog", () => ({
  Dialog: ({ children, open }: { children: React.ReactNode; open: boolean }) => (open ? <div data-testid="dialog">{children}</div> : null),
  DialogContent: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogHeader: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
  DialogTitle: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
}));
vi.mock("@/components/ui/switch", () => ({
  Switch: ({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (v: boolean) => void }) => (
    <button data-testid="toggle" data-state={checked ? "checked" : "unchecked"} onClick={() => onCheckedChange(!checked)} />
  ),
}));

import { ImportDiffModal, type DiffNode } from "./ImportDiff";

const diff: DiffNode[] = [
  { path: "model", label: "model", current: "opus", incoming: "sonnet" },
  { path: "added", label: "added", current: undefined, incoming: "new" },
  { path: "removed", label: "removed", current: "old", incoming: undefined },
  {
    path: "env", label: "env", current: { A: "1", B: "2" }, incoming: { A: "9", B: "2", C: "3" },
    children: [
      { path: "env.A", label: "A", current: "1", incoming: "9" },
      { path: "env.B", label: "B", current: undefined, incoming: "2" },
      { path: "env.C", label: "C", current: "2", incoming: "3" },
    ],
  },
];
// 叶子全集：model / added / removed / env.{A,B,C}
const ALL = ["model", "added", "removed", "env.A", "env.B", "env.C"];

const setup = () => {
  const onApply = vi.fn();
  const onClose = vi.fn();
  render(<ImportDiffModal diff={diff} onApply={onApply} onClose={onClose} incomingLabel="IncomingL" />);
  return { onApply, onClose };
};

const applyBtn = () => screen.getAllByTestId("button").find((b) => b.textContent!.includes("settings.editor.importSelected"))!;

describe("ImportDiffModal", () => {
  it("初始全选：叶子行渲染 added/removed/changed 三态与值预览，apply 带全部叶子路径", () => {
    const { onApply } = setup();
    // added / removed 徽标（i18n key 文本）
    expect(screen.getAllByText("settings.editor.diffAdded").length).toBeGreaterThan(0);
    expect(screen.getAllByText("settings.editor.diffRemoved").length).toBeGreaterThan(0);
    // current undefined → (none)（i18n key）
    expect(screen.getAllByText("settings.editor.none").length).toBeGreaterThan(0);
    // 自定义 incomingLabel 生效
    expect(screen.getAllByText("IncomingL").length).toBeGreaterThan(0);
    // 计数 6/6
    expect(screen.getByText(/6\/6/)).toBeInTheDocument();
    fireEvent.click(applyBtn());
    expect(onApply).toHaveBeenCalledWith(new Set(ALL));
  });

  it("点叶子行取消勾选再勾选；apply 在 0 选中时禁用", () => {
    const { onApply } = setup();
    fireEvent.click(screen.getByText("added"));
    expect(screen.getByText(/5\/6/)).toBeInTheDocument();
    fireEvent.click(screen.getByText("added"));
    expect(screen.getByText(/6\/6/)).toBeInTheDocument();
    // 全部取消 → apply disabled
    fireEvent.click(screen.getByText("settings.editor.deselectAll"));
    expect(applyBtn()).toBeDisabled();
    fireEvent.click(applyBtn());
    expect(onApply).not.toHaveBeenCalled();
  });

  it("父节点 tri-state：整体关/开，partial 徽标，toggleNode 只动本组叶子", () => {
    setup();
    const envLabel = screen.getByText("env");
    const parentRow = envLabel.closest("div")!.parentElement!;
    // 初始全选 → Object 徽标
    expect(parentRow.textContent).toContain("settings.editor.diffObject");
    // 点父行 → 全选态 toggleNode 关全组 → 3/6
    fireEvent.click(envLabel);
    expect(screen.getByText(/3\/6/)).toBeInTheDocument();
    expect(parentRow.textContent).toContain("settings.editor.diffObject");
    // 再点父行 → 全组开
    fireEvent.click(envLabel);
    expect(screen.getByText(/6\/6/)).toBeInTheDocument();
    // 取消一个子叶 → partial
    fireEvent.click(screen.getByText("A"));
    expect(parentRow.textContent).toContain("settings.editor.diffPartial");
  });

  it("行点击 toggleLeaf、selectAll 全选、Cancel 生效", () => {
    const { onClose } = setup();
    // 注：mock Switch 点击会冒泡到行 div 双次 toggle 抵消（真实 UI 由包层 span stopPropagation 拦），
    // 因此交互走行点击口径。
    fireEvent.click(screen.getByText("added"));
    expect(screen.getByText(/5\/6/)).toBeInTheDocument();
    // 5/6 → 按钮是 selectAll → 点它全选回 6/6
    fireEvent.click(screen.getByText("settings.editor.selectAll"));
    expect(screen.getByText(/6\/6/)).toBeInTheDocument();
    // Cancel
    const cancel = screen.getAllByTestId("button").find((b) => b.textContent === "action.cancel")!;
    fireEvent.click(cancel);
    expect(onClose).toHaveBeenCalled();
  });
});
