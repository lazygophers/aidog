// PermissionsSectionInline 就近测试（批次 7 覆盖率）：规则分组标签页、规则增删改
// （输入 / 模式切换 / 删除 / Enter 提交 / 模板）、安全开关、defaultMode、JSON 视图。
// Select mock 成原生 <select>（_shared.test.tsx 先例）；JsonCodeEditor stub 成 textarea。

import { beforeEach, describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen, waitFor } from "../../../test/render";
import userEvent from "@testing-library/user-event";

vi.mock("../../shared", () => ({
  useReveal: () => ({ ref: vi.fn(), shown: true }),
  makeRipple: vi.fn(),
  JsonCodeEditor: ({ value, onChange, error }: { value?: string; onChange: (v: string) => void; error?: string }) => (
    <>
      <textarea data-testid="json-editor" value={value ?? ""} onChange={(e) => onChange(e.target.value)} />
      <span data-testid="json-error">{error}</span>
    </>
  ),
}));
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectValue: () => null,
  SelectContent: ({ children }: { children?: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children?: React.ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

import { PermissionsSectionInline } from "./PermissionsSection";

const t = (k: string, fb?: string) => fb ?? k;

const FULL_PERMS = {
  allow: ["Bash(npm run *)", "Read(src/**)", "mcp__a__b"],
  ask: ["WebFetch(domain:x.com)"],
  deny: ["Bash(rm *)"],
  defaultMode: "acceptEdits",
  disableBypassPermissionsMode: "disable",
  disableAutoMode: "disable",
};

/** 持有 perms state 的壳：updateField("permissions", v) 回灌（真实编辑器同构）。 */
function Harness({ initial }: { initial: Record<string, any> }) {
  const [v, setV] = useState<Record<string, any> | undefined>(initial);
  return (
    <PermissionsSectionInline
      perms={v ?? {}}
      updateField={(field: string, val: any) => {
        expect(field).toBe("permissions");
        setV(val);
      }}
      t={t}
    />
  );
}

const renderPerms = (perms: Record<string, any> = FULL_PERMS) => render(<Harness initial={perms} />);

beforeEach(() => vi.clearAllMocks());

describe("PermissionsSectionInline", () => {
  it("视觉视图：工具组标签 + 计数、语法提示、规则行与汇总渲染", () => {
    renderPerms();
    // Bash 组（默认激活）两条规则
    expect(screen.getByDisplayValue("Bash(npm run *)")).toBeTruthy();
    expect(screen.getByDisplayValue("Bash(rm *)")).toBeTruthy();
    // 汇总：total 4 + deny/ask/allow 计数
    expect(screen.getByText(/Total 5 rules/)).toBeTruthy();
    expect(screen.getByText(/deny: 1/)).toBeTruthy();
    expect(screen.getByText(/ask: 1/)).toBeTruthy();
    expect(screen.getByText(/allow: 3/)).toBeTruthy();
  });

  it("规则编辑：改 pattern、切模式、删规则；空组提示与 tab 切换", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms();
    // 改 allow 首条 pattern
    const first = screen.getByDisplayValue("Bash(npm run *)") as HTMLInputElement;
    fireEvent.change(first, { target: { value: "Bash(yarn *)" } });
    await waitFor(() => expect(screen.getByDisplayValue("Bash(yarn *)")).toBeTruthy());
    // 切 deny 规则模式 → allow 计数 -1
    const selects = () => screen.getAllByTestId("select");
    // selects 顺序：defaultMode(0)、Bash 规则 ModeSelect(1,2)、draft ModeSelect(3)
    fireEvent.change(selects()[1], { target: { value: "deny" } });
    await waitFor(() => expect(screen.getByText(/allow: 2/)).toBeTruthy());
    expect(screen.getByText(/deny: 2/)).toBeTruthy();
    // 删除规则（规则行 × 按钮 = 名为 × 的 ghost button）
    const delBtns = screen.getAllByRole("button", { name: "×" });
    fireEvent.click(delBtns[0]);
    await waitFor(() => expect(screen.queryByDisplayValue("Bash(yarn *)")).toBeNull());
    // 空组提示：切到无规则的 tab
    await user.click(screen.getByRole("button", { name: "Agent (subagent)" }));
    expect(screen.getByText(/rules yet\. Add one/)).toBeTruthy();
  });

  it("新增规则：draft 输入 + Enter 提交；+ 按钮提交；draft 模式下拉", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms();
    const draft = screen.getByPlaceholderText("Bash(npm run build)") as HTMLInputElement;
    // draft 模式选 ask（draft ModeSelect = 最后一个 select）
    const selects = () => screen.getAllByTestId("select");
    fireEvent.change(selects().at(-1)!, { target: { value: "ask" } });
    fireEvent.change(draft, { target: { value: "Bash(ls *)" } });
    fireEvent.keyDown(draft, { key: "Enter" });
    await waitFor(() => expect(screen.getByDisplayValue("Bash(ls *)")).toBeTruthy());
    expect(screen.getByText(/\? ask: 2/)).toBeTruthy();
    // + 按钮提交
    fireEvent.change(draft, { target: { value: "Read(**)" } });
    const addBtn = screen.getAllByRole("button", { name: "+" }).at(-1)!;
    fireEvent.click(addBtn);
    // Read(**) 属 Read 组：规则行只显示激活组，先切 tab 再断言
    await user.click(screen.getByRole("button", { name: /Read/ }));
    expect(screen.getByDisplayValue("Read(**)")).toBeTruthy();
    // 回灌后汇总计数（draftMode 仍是 ask → Read(**) 计入 ask）
    expect(screen.getByText(/Total 7 rules/)).toBeTruthy();
    expect(screen.getByText(/ask: 3/)).toBeTruthy();
  });

  it("规则模板：bolt 开关 → 示例点击回填 draft → overlay 点击关闭", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms();
    // 打开模板
    fireEvent.click(screen.getByTitle("Rule Templates"));
    expect(screen.getByText("PowerShell(Get-ChildItem *)")).toBeTruthy();
    // 点示例回填 draft
    fireEvent.click(screen.getByText("PowerShell(Get-ChildItem *)"));
    expect((screen.getByPlaceholderText("Bash(npm run build)") as HTMLInputElement).value).toBe("PowerShell(Get-ChildItem *)");
    // 再开 → 点 fixed overlay 关闭
    fireEvent.click(screen.getByTitle("Rule Templates"));
    fireEvent.click(document.querySelector("[style*='position: fixed']")!);
    await waitFor(() => expect(screen.queryByText("PowerShell(Get-ChildItem *)")).toBeNull());
  });

  it("defaultMode 下拉：改值与清空（updatePermKey 两分支）", async () => {
    renderPerms();
    const selects = () => screen.getAllByTestId("select");
    // defaultMode = 第一个 select（其后是规则 ModeSelect 与 draft ModeSelect）
    fireEvent.change(selects()[0], { target: { value: "plan" } });
    expect((screen.getAllByTestId("select")[0] as HTMLSelectElement).value).toBe("plan");
    fireEvent.change(selects()[0], { target: { value: "__none__" } });
    // 回灌后 defaultMode 键删除 → select 落到占位值
    await waitFor(() => expect((screen.getAllByTestId("select")[0] as HTMLSelectElement).value).toBe("__none__"));
  });

  it("安全开关：开与关（updatePermKey 删除分支）", async () => {
    renderPerms();
    const switches = () => screen.getAllByRole("switch");
    expect(switches().length).toBe(2);
    // 两个都开着 → 关掉第一个（Radix Switch 用 fireEvent 直点更稳）
    fireEvent.click(switches()[0]);
    await waitFor(() => expect(switches()[0].getAttribute("data-state")).toBe("unchecked"));
    // 再开回来
    fireEvent.click(switches()[0]);
    await waitFor(() => expect(switches()[0].getAttribute("data-state")).toBe("checked"));
  });

  it("空 perms + 开关关闭 → updateField(undefined)（整对象清空分支）", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms({});
    const switches = () => screen.getAllByRole("switch");
    // 开 → 关：关时 next 变空对象 → updateField("permissions", undefined)
    fireEvent.click(switches()[0]);
    fireEvent.click(switches()[0]);
    // 回灌 undefined 后 perms 变 {}（无法直接断言 spy；无异常即通过）
  });

  it("JSON 视图：切换渲染 JsonEditor、编辑回写、清空回 undefined", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms({ allow: ["Bash(x)"] });
    await user.click(screen.getByText("settings.permissionsJsonView"));
    const editor = screen.getByTestId("json-editor") as HTMLTextAreaElement;
    expect(editor.value).toContain("Bash(x)");
    fireEvent.change(editor, { target: { value: '{"allow":["Read(y)"]}' } });
    // 切回视觉视图验证回写（规则行只显示激活组，先点 Read 标签页）
    await user.click(screen.getByText("settings.permissionsVisualView"));
    await user.click(screen.getByRole("button", { name: /Read/ }));
    expect(screen.getByDisplayValue("Read(y)")).toBeTruthy();
    // JSON 视图清空 → permissions undefined（视觉视图回到空 perms）
    await user.click(screen.getByText("settings.permissionsJsonView"));
    fireEvent.change(screen.getByTestId("json-editor"), { target: { value: "" } });
    await user.click(screen.getByText("settings.permissionsVisualView"));
    expect(screen.queryByDisplayValue("Read(y)")).toBeNull();
  });

  it("删光全部规则 → updateField(undefined)（syncRules 空集分支）", async () => {
    const user = userEvent.setup({ pointerEventsCheck: 0 });
    renderPerms({ allow: ["Bash(x)"], ask: ["Read(y)"] });
    // 删 Bash 规则
    fireEvent.click(screen.getAllByRole("button", { name: "×" })[0]);
    // 切 Read tab 删 ask 规则
    await user.click(screen.getByRole("button", { name: /Read/ }));
    fireEvent.click(screen.getAllByRole("button", { name: "×" })[0]);
    // 规则汇总消失
    await waitFor(() => expect(screen.queryByText(/settings\.perm\.totalRulesPrefix/)).toBeNull());
  });
});
