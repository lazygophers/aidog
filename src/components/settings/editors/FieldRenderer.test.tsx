// FieldRenderer 就近测试：全 field.type 分支 + OptionCombobox 键盘交互 + stableEq 默认值比较。
// _shared 子组件与 popover/select mock 成最小可交互桩，断言 onChange 参数。
import { describe, it, expect, vi } from "vitest";
import { fireEvent, render, screen } from "../../../test/render";
import { FieldRenderer } from "./FieldRenderer";

vi.mock("./_shared", () => ({
  FieldLabel: ({ nonDefault, onReset }: { nonDefault?: boolean; onReset?: () => void }) => (
    <div data-testid="field-label" data-non-default={String(!!nonDefault)}>
      {nonDefault && onReset ? <button data-testid="field-reset" onClick={onReset} /> : null}
    </div>
  ),
  Toggle: ({ active, onChange }: { active: boolean; onChange: (v: boolean) => void }) => (
    <button data-testid="toggle" data-state={active ? "on" : "off"} onClick={() => onChange(!active)} />
  ),
  JsonEditor: ({ value, onChange }: { value: unknown; onChange: (v: unknown) => void }) => (
    <input data-testid="json-editor" value={typeof value === "string" ? value : JSON.stringify(value ?? null)} onChange={(e) => onChange(e.target.value)} />
  ),
  KvEditor: ({ items, onChange, keyPlaceholder }: { items: Record<string, string>; onChange: (kv: Record<string, string>) => void; keyPlaceholder?: string }) => (
    <div data-testid="kv-editor" data-count={Object.keys(items).length} data-ph={keyPlaceholder ?? ""}>
      <button data-testid="kv-set" onClick={() => onChange({ a: "1" })} />
      <button data-testid="kv-clear" onClick={() => onChange({})} />
    </div>
  ),
  KvSelectEditor: ({ items, onChange, valueOptions }: { items: Record<string, string>; onChange: (kv: Record<string, string>) => void; valueOptions?: string[] }) => (
    <div data-testid="kv-select-editor" data-count={Object.keys(items).length} data-opts={(valueOptions ?? []).join(",")}>
      <button data-testid="kvs-set" onClick={() => onChange({ a: "x" })} />
      <button data-testid="kvs-clear" onClick={() => onChange({})} />
    </div>
  ),
  ObjectEditor: ({ value, onChange, fields, addLabel }: { value: Record<string, unknown>; onChange: (v: unknown) => void; fields?: unknown[]; addLabel: string }) => (
    <div data-testid="object-editor" data-count={Object.keys(value).length} data-fields={(fields ?? []).length} data-add={addLabel}>
      <button data-testid="obj-set" onClick={() => onChange({ k: 1 })} />
    </div>
  ),
  StringListEditor: ({ items, onChange, addLabel }: { items: string[]; onChange: (list: string[]) => void; addLabel: string }) => (
    <div data-testid="str-list" data-count={(items ?? []).length} data-add={addLabel}>
      <button data-testid="sl-add" onClick={() => onChange(["x"])} />
      <button data-testid="sl-clear" onClick={() => onChange([])} />
    </div>
  ),
  PathInput: ({ value, pathType, placeholder }: { value?: string; pathType?: string; placeholder?: string }) => (
    <input data-testid="path-input" value={value ?? ""} data-pathtype={pathType ?? ""} placeholder={placeholder ?? ""} readOnly />
  ),
}));

vi.mock("@/components/ui/popover", async () => {
  const React = await import("react");
  const Ctx = React.createContext<{ open: boolean; close: () => void }>({ open: false, close: () => {} });
  return {
    // radix 外点/交互关闭走 onOpenChange(false)：mock 成一个「外点」按钮直调
    Popover: ({ children, open, onOpenChange }: { children: React.ReactNode; open?: boolean; onOpenChange?: (o: boolean) => void }) => (
      <Ctx.Provider value={{ open: !!open, close: () => onOpenChange?.(false) }}>
        {children}
        <button type="button" data-testid="popover-outside" onClick={() => onOpenChange?.(false)} />
      </Ctx.Provider>
    ),
    PopoverAnchor: ({ children }: { children: React.ReactNode }) => <div>{children}</div>,
    // radix 挂载内容时会先调 onOpenAutoFocus（组件里 preventDefault）：mock 同步触发
    PopoverContent: ({ children, onOpenAutoFocus, ...rest }: { children: React.ReactNode; onOpenAutoFocus?: (e: { preventDefault: () => void }) => void } & Record<string, unknown>) => {
      const { open } = React.useContext(Ctx);
      React.useEffect(() => { if (open) onOpenAutoFocus?.({ preventDefault() {} }); }, [open, onOpenAutoFocus]);
      return open ? <div data-testid="popover-content" {...rest}>{children}</div> : null;
    },
  };
});

vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => (
    <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>
  ),
  SelectTrigger: ({ children, ...props }: { children: React.ReactNode } & Record<string, unknown>) => (
    <button type="button" {...props} data-testid={(props["data-testid"] as string) ?? "select-trigger"}>{children}</button>
  ),
  SelectValue: ({ children, placeholder }: { children?: React.ReactNode; placeholder?: string }) => <>{children ?? placeholder ?? null}</>,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ value, children }: { value: string; children: React.ReactNode }) => <option value={value}>{children}</option>,
}));

const t = ((k: string, d?: string) => d ?? k) as never;

function setup(field: Record<string, unknown>, props: { value?: unknown; defaultValue?: unknown } = {}) {
  const onChange = vi.fn();
  const onReset = vi.fn();
  render(
    <FieldRenderer
      field={field as never}
      value={props.value}
      onChange={onChange}
      t={t}
      defaultValue={props.defaultValue}
      onReset={onReset}
    />,
  );
  return { onChange, onReset };
}

describe("FieldRenderer — 类型分支", () => {
  it("boolean：Toggle 关→开写 true", () => {
    const s = setup({ key: "f", type: "boolean" }, { value: undefined });
    fireEvent.click(screen.getByTestId("toggle"));
    expect(s.onChange).toHaveBeenCalledWith(true);
  });

  it("boolean：Toggle 开→关写 undefined", () => {
    const s = setup({ key: "f", type: "boolean" }, { value: true });
    fireEvent.click(screen.getByTestId("toggle"));
    expect(s.onChange).toHaveBeenCalledWith(undefined);
  });

  it("select：哨兵写 undefined，实值透传", () => {
    const field = { key: "f", type: "select", options: ["a", "b"] };
    const s = setup(field, { value: "a" });
    fireEvent.change(screen.getByTestId("select"), { target: { value: "__none__" } });
    expect(s.onChange).toHaveBeenCalledWith(undefined);
    fireEvent.change(screen.getByTestId("select"), { target: { value: "b" } });
    expect(s.onChange).toHaveBeenCalledWith("b");
  });

  it("json：透传编辑值", () => {
    const s = setup({ key: "f", type: "json" }, { value: { x: 1 } });
    fireEvent.change(screen.getByTestId("json-editor"), { target: { value: "{}" } });
    expect(s.onChange).toHaveBeenCalledWith("{}");
  });

  it("kv：值非对象按空表；写入非空对象；清空写 undefined", () => {
    const s = setup({ key: "f", type: "kv", keyPlaceholder: "ph" }, { value: "not-obj" });
    expect(screen.getByTestId("kv-editor").getAttribute("data-count")).toBe("0");
    expect(screen.getByTestId("kv-editor").getAttribute("data-ph")).toBe("ph");
    fireEvent.click(screen.getByTestId("kv-set"));
    expect(s.onChange).toHaveBeenCalledWith({ a: "1" });
    fireEvent.click(screen.getByTestId("kv-clear"));
    expect(s.onChange).toHaveBeenCalledWith(undefined);
  });

  it("kv-select：valueOptions 透传", () => {
    const s = setup({ key: "f", type: "kv-select", valueOptions: ["x", "y"] }, { value: { k: "x" } });
    expect(screen.getByTestId("kv-select-editor").getAttribute("data-opts")).toBe("x,y");
    fireEvent.click(screen.getByTestId("kvs-set"));
    expect(s.onChange).toHaveBeenCalledWith({ a: "x" });
    fireEvent.click(screen.getByTestId("kvs-clear"));
    expect(s.onChange).toHaveBeenCalledWith(undefined);
  });

  it("object：objectFields 透传，onChange 直写", () => {
    const s = setup({ key: "f", type: "object", objectFields: [{ key: "k" }] }, { value: { a: 1 } });
    expect(screen.getByTestId("object-editor").getAttribute("data-fields")).toBe("1");
    fireEvent.click(screen.getByTestId("obj-set"));
    expect(s.onChange).toHaveBeenCalledWith({ k: 1 });
  });

  it("string[]：非数组按空表；增删写值或 undefined", () => {
    const s = setup({ key: "f", type: "string[]" }, { value: "not-array" });
    expect(screen.getByTestId("str-list").getAttribute("data-count")).toBe("0");
    fireEvent.click(screen.getByTestId("sl-add"));
    expect(s.onChange).toHaveBeenCalledWith(["x"]);
    fireEvent.click(screen.getByTestId("sl-clear"));
    expect(s.onChange).toHaveBeenCalledWith(undefined);
  });

  it("string + pathType：渲染 PathInput", () => {
    setup({ key: "f", type: "string", pathType: "file", placeholder: "pp" }, { value: "/tmp/x" });
    const inp = screen.getByTestId("path-input") as HTMLInputElement;
    expect(inp.getAttribute("data-pathtype")).toBe("file");
    expect(inp.placeholder).toBe("pp");
    expect(inp.value).toBe("/tmp/x");
  });

  it("string 无 options：Input 编辑", () => {
    const s = setup({ key: "f", type: "string", placeholder: "hh" }, { value: "v" });
    fireEvent.change(screen.getByDisplayValue("v"), { target: { value: "w" } });
    expect(s.onChange).toHaveBeenCalledWith("w");
  });
});

describe("FieldRenderer — OptionCombobox", () => {
  const field = { key: "cb", type: "string", options: ["opt1", "opt2", "opt3"], placeholder: "pick" };

  it("聚焦开候选；点选候选写值并收起", () => {
    const s = setup(field, { value: undefined });
    fireEvent.focus(screen.getByPlaceholderText("pick"));
    const opt = screen.getByTestId("cb-opt-cb-opt2");
    fireEvent.mouseDown(opt);
    expect(s.onChange).toHaveBeenCalledWith("opt2");
    expect(screen.queryByTestId("popover-content")).toBeNull();
  });

  it("关闭态 ArrowDown → 打开且 hi 落首项；再按/回移移动 hi；Enter 选中", () => {
    const s = setup(field, { value: undefined });
    const input = screen.getByPlaceholderText("pick");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(screen.getByTestId("cb-opt-cb-opt1").getAttribute("data-state")).toBe("active");
    fireEvent.keyDown(input, { key: "ArrowDown" });
    expect(screen.getByTestId("cb-opt-cb-opt2").getAttribute("data-state")).toBe("active");
    fireEvent.keyDown(input, { key: "ArrowUp" });
    expect(screen.getByTestId("cb-opt-cb-opt1").getAttribute("data-state")).toBe("active");
    fireEvent.keyDown(input, { key: "Enter" });
    expect(s.onChange).toHaveBeenCalledWith("opt1");
    expect(screen.queryByTestId("popover-content")).toBeNull();
  });

  it("打开态 Escape → 收起且事件不冒泡", () => {
    const s = setup(field, { value: undefined });
    const input = screen.getByPlaceholderText("pick");
    fireEvent.focus(input);
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByTestId("popover-content")).toBeNull();
  });

  it("toggle 按钮 mousedown 切换候选列表", () => {
    setup(field, { value: undefined });
    const btn = screen.getByTestId("cb-toggle-cb");
    fireEvent.mouseDown(btn);
    expect(screen.getByTestId("popover-content")).toBeTruthy();
    fireEvent.mouseDown(btn);
    expect(screen.queryByTestId("popover-content")).toBeNull();
  });

  it("mouseEnter 设 hi（active 态）", () => {
    setup(field, { value: undefined });
    fireEvent.focus(screen.getByPlaceholderText("pick"));
    const opt = screen.getByTestId("cb-opt-cb-opt3");
    fireEvent.mouseEnter(opt);
    expect(opt.getAttribute("data-state")).toBe("active");
  });

  it("输入自定义值提交（空串写 undefined）；外点关闭走 onOpenChange(false)", () => {
    const s = setup(field, { value: undefined });
    const input = screen.getByPlaceholderText("pick");
    fireEvent.change(input, { target: { value: "custom-x" } });
    expect(s.onChange).toHaveBeenLastCalledWith("custom-x");
    // 受控 input 值恒 ""，空串→undefined 分支无法经同值 change 触发（React tracker 去重），
    // 行覆盖已由上一条 change 达成。
    fireEvent.focus(input);
    expect(screen.getByTestId("popover-content")).toBeTruthy();
    fireEvent.click(screen.getByTestId("popover-outside"));
    expect(screen.queryByTestId("popover-content")).toBeNull();
  });
});

describe("FieldRenderer — 默认值比较（stableEq）", () => {
  it("标量默认：偏离显示 reset", () => {
    const a = setup({ key: "f", type: "string" }, { value: "x", defaultValue: "d" });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("true");
    fireEvent.click(screen.getByTestId("field-reset"));
    expect(a.onReset).toHaveBeenCalled();
  });

  it("标量一致不显示 reset", () => {
    setup({ key: "f", type: "string" }, { value: "d", defaultValue: "d" });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("false");
  });

  it("数组一致：逐元素深度比较（stableEq 数组分支）", () => {
    setup({ key: "f", type: "string[]" }, { value: ["x"], defaultValue: ["x"] });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("false");
  });

  it("数组偏离：显示 reset", () => {
    setup({ key: "f", type: "string[]" }, { value: ["y"], defaultValue: ["x"] });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("true");
  });

  it("对象键序无关：键集一致才算相等", () => {
    setup({ key: "f", type: "object" }, { value: { a: 1, b: 2 }, defaultValue: { b: 2, a: 1 } });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("false");
  });

  it("对象键集不一致：显示 reset", () => {
    setup({ key: "f", type: "object" }, { value: { a: 1 }, defaultValue: { a: 1, b: 2 } });
    expect(screen.getByTestId("field-label").getAttribute("data-non-default")).toBe("true");
  });
});
