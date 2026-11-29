// EnvEditor 就近测试（批次 8 覆盖率）：五类控件行、搜索过滤、自定义变量增改删、Add Known 菜单。
// Select mock 成原生 <select>（Radix 在 jsdom 交互不稳，_shared.test.tsx 先例）；
// Input/Button mock 成原生元素带 data-testid（同先例）。t 传 fallback 优先 → 断言英文兜底文案。
import { describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen } from "../../../test/render";

vi.mock("@/components/ui/input", () => ({
  Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => <input {...props} data-testid={props["data-testid"] ?? "input"} />,
}));
vi.mock("@/components/ui/button", () => ({
  Button: ({ children, variant: _variant, className: _c, style: _s, ...props }: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: string }) => (
    <button {...props} data-testid={props["data-testid"] ?? "button"}>{children}</button>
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
vi.mock("@/components/ui/switch", () => ({
  Switch: ({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (v: boolean) => void }) => (
    <button data-testid="toggle" data-state={checked ? "checked" : "unchecked"} onClick={() => onCheckedChange(!checked)} />
  ),
}));

import { EnvEditor } from "./EnvEditor";
import { ENV_VAR_DEFS } from "../../../services/claude-settings-schema";

const t = (k: string, fb?: string) => fb ?? k;
const byType = (type: string) => ENV_VAR_DEFS.find((d) => d.type === type)!;
const boolDef = byType("boolean");
const selDef = byType("select");
const numDef = byType("number");
const pwdDef = byType("password");
const strDef = byType("string");

/** 每类型各一条已设值 + 一条未知自定义变量；state 回灌，受控行为可多步交互。 */
function EditorHarness({ initial }: { initial: Record<string, string> }) {
  const [env, setEnv] = useState(initial);
  return <EnvEditor env={env} onChange={setEnv} t={t} />;
}

const envFixture = (): Record<string, string> => ({
  [boolDef.key]: "1",
  [selDef.key]: selDef.options![0],
  [numDef.key]: "5",
  [pwdDef.key]: "s3cret",
  [strDef.key]: "plain",
  MY_UNKNOWN: "uv",
});

/** 取指定 key 所在行的根（grid 容器）：从 key 副标题 span 向上两层。 */
// key 副标题 div → label 列 div → grid 行 div
const rowOf = (key: string) => screen.getByText(key).closest("div")!.parentElement!.parentElement!;

describe("EnvEditor", () => {
  it("boolean 行：Toggle 反映 envBool，切换写 0/1，删除按钮删键", () => {
    render(<EditorHarness initial={envFixture()} />);
    const row = rowOf(boolDef.key);
    const toggle = row.querySelector('[data-testid="toggle"]') as HTMLElement;
    expect(toggle).toHaveAttribute("data-state", "checked");
    fireEvent.click(toggle);
    expect(row.querySelector('[data-testid="toggle"]')).toHaveAttribute("data-state", "unchecked");
    fireEvent.click(row.querySelector('[data-testid="toggle"]') as HTMLElement);
    const remove = row.querySelector('button[title="Remove"]') as HTMLButtonElement;
    expect(remove).toBeTruthy();
    fireEvent.click(remove);
    expect(screen.queryByText(boolDef.key)).toBeNull();
  });

  it("envBool 大小写不敏感：YES 视为已开", () => {
    render(<EditorHarness initial={{ [boolDef.key]: "YES" }} />);
    expect(document.querySelector('[data-testid="toggle"]')).toHaveAttribute("data-state", "checked");
    fireEvent.click(document.querySelector('[data-testid="toggle"]') as HTMLElement);
  });

  it("select 行：切值写新值，切 __none__ 写 undefined", () => {
    render(<EditorHarness initial={{ [selDef.key]: selDef.options![0] }} />);
    const select = screen.getByTestId("select") as HTMLSelectElement;
    expect(select.value).toBe(selDef.options![0]);
    const second = selDef.options![1] ?? selDef.options![0];
    fireEvent.change(select, { target: { value: second } });
    // 切 __none__ → onChange(undefined) → 该行随 env 变化卸载
    fireEvent.change(select, { target: { value: "__none__" } });
    expect(screen.queryByTestId("select")).toBeNull();
  });

  it("number 行：输入写值，清空删键", () => {
    render(<EditorHarness initial={{ [numDef.key]: "5" }} />);
    const row = rowOf(numDef.key);
    const input = row.querySelector('input[type="number"]') as HTMLInputElement;
    expect(input).toHaveValue(5);
    fireEvent.change(input, { target: { value: "42" } });
    expect((row.querySelector('input[type="number"]') as HTMLInputElement).value).toBe("42");
    fireEvent.change(input, { target: { value: "" } });
    expect(screen.queryByText(numDef.key)).toBeNull();
  });

  it("password 行：密文/明文切换按钮与输入写值", () => {
    render(<EditorHarness initial={{ [pwdDef.key]: "s3cret" }} />);
    const row = rowOf(pwdDef.key);
    const input = row.querySelector("input") as HTMLInputElement;
    expect(input).toHaveAttribute("type", "password");
    // show 按钮：无 title 且无文本的按钮（SvgIcon-only）
    const showBtn = screen.getAllByRole("button").find(
      (b) => !b.getAttribute("title") && b.textContent === "" && b.getAttribute("data-testid") !== "toggle",
    )!;
    fireEvent.click(showBtn);
    expect((row.querySelector("input") as HTMLInputElement).type).toBe("text");
    fireEvent.change(input, { target: { value: "hush" } });
    expect((row.querySelector("input") as HTMLInputElement).value).toBe("hush");
  });

  it("string 行：输入写值、清空删键；未知自定义变量可改值与删除", () => {
    const onChange = vi.fn();
    render(<EnvEditor env={envFixture()} onChange={onChange} t={t} />);
    const valueInput = screen.getByDisplayValue("plain") as HTMLInputElement;
    fireEvent.change(valueInput, { target: { value: "" } });
    // 未知变量：readOnly key 输入 + 可编辑 value 输入 + × 删除
    const keyInput = screen.getByDisplayValue("MY_UNKNOWN") as HTMLInputElement;
    expect(keyInput).toHaveAttribute("readonly");
    const valInput = screen.getByDisplayValue("uv") as HTMLInputElement;
    fireEvent.change(valInput, { target: { value: "oven" } });
    expect(onChange).toHaveBeenLastCalledWith(expect.objectContaining({ MY_UNKNOWN: "oven" }));
    const rowsContainer = keyInput.closest("div")!.parentElement!;
    fireEvent.click(rowsContainer.querySelector("button") as HTMLElement);
    expect(onChange).toHaveBeenLastCalledWith(expect.not.objectContaining({ MY_UNKNOWN: expect.anything() }));
  });

  it("搜索：按自定义变量 value 过滤、无结果提示、清除按钮恢复全列表", () => {
    render(<EditorHarness initial={envFixture()} />);
    const search = screen.getByPlaceholderText("Search environment variables…") as HTMLInputElement;
    // 按未知变量 value 过滤 → 只剩 Custom 组，add 区隐藏
    fireEvent.change(search, { target: { value: "uv" } });
    expect(screen.getByDisplayValue("MY_UNKNOWN")).toBeInTheDocument();
    expect(screen.queryByTestId("select")).toBeNull();
    expect(screen.queryByPlaceholderText("KEY")).toBeNull();
    // 无结果
    fireEvent.change(search, { target: { value: "zzz_no_match_zzz" } });
    expect(screen.getByText("No matching environment variables")).toBeInTheDocument();
    // 清除按钮（搜索区的 ×，文档序第一个 ×）
    fireEvent.click(screen.getAllByText("×")[0]);
    expect(screen.queryByText("No matching environment variables")).toBeNull();
    expect(screen.getByTestId("select")).toBeInTheDocument();
    expect(screen.getByPlaceholderText("KEY")).toBeInTheDocument();
  });

  it("自定义变量：KEY/VALUE 输入与 + Custom；空 key 不提交，提交后输入清空", () => {
    const onChange = vi.fn();
    render(<EnvEditor env={{}} onChange={onChange} t={t} />);
    const keyIn = screen.getByPlaceholderText("KEY");
    const valIn = screen.getByPlaceholderText("VALUE");
    const addBtn = screen.getAllByTestId("button").find((b) => b.textContent === "+ Custom")!;
    fireEvent.click(addBtn); // 空 key → 不提交
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.change(keyIn, { target: { value: "  " } });
    fireEvent.click(addBtn);
    expect(onChange).not.toHaveBeenCalled();
    fireEvent.change(keyIn, { target: { value: "TEAM_KEY" } });
    fireEvent.change(valIn, { target: { value: "v1" } });
    fireEvent.click(addBtn);
    expect(onChange).toHaveBeenLastCalledWith({ TEAM_KEY: "v1" });
    expect(keyIn).toHaveValue("");
    expect(valIn).toHaveValue("");
  });

  it("+ Add Known 菜单：分组列出未设变量，hover 高亮，点 boolean 项写默认 1", () => {
    const onChange = vi.fn();
    render(<EnvEditor env={{}} onChange={onChange} t={t} />);
    fireEvent.click(screen.getAllByTestId("button").find((b) => b.textContent === "+ Add Known")!);
    const item = screen.getByText(boolDef.label).closest("button")!;
    fireEvent.mouseEnter(item);
    fireEvent.mouseLeave(item);
    fireEvent.click(item);
    expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ [boolDef.key]: "1" }));
  });
});
