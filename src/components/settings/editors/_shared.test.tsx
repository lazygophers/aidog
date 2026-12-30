import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../../test/render";
import { FieldLabel, FieldRow, Highlighted, Hint, JsonEditor, KvEditor, KvSelectEditor, ObjectEditor, PathInput, Section, StringListEditor, SubHeading, Toggle } from "./_shared";
import { invoke, isDesktop } from "../../../services/transport";
import { mockDesktop } from "../../../test/desktopMock";

vi.mock("../../../services/transport", () => ({ invoke: vi.fn(), isDesktop: vi.fn(() => false) }));
const open = vi.hoisted(() => vi.fn());
vi.mock("../../shared", () => ({
  useReveal: () => ({ ref: vi.fn(), shown: true }),
  makeRipple: vi.fn(),
  JsonCodeEditor: ({ value, onChange, error }: { value: string; onChange: (value: string) => void; error: string }) => (
    <><textarea data-testid="json-editor" value={value} onChange={(event) => onChange(event.target.value)} /><span data-testid="json-error">{error}</span></>
  ),
}));
vi.mock("@/components/ui/input", () => ({ Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => <input {...props} data-testid={props["data-testid"] ?? "input"} /> }));
vi.mock("@/components/ui/button", () => ({ Button: ({ children, variant: _variant, ...props }: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: string }) => <button {...props} data-testid={props["data-testid"] ?? "button"}>{children}</button> }));
vi.mock("@/components/ui/switch", () => ({ Switch: ({ checked, onCheckedChange }: { checked: boolean; onCheckedChange: (v: boolean) => void }) => <button data-testid="toggle" data-state={checked ? "checked" : "unchecked"} onClick={() => onCheckedChange(!checked)} /> }));
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>,
  SelectTrigger: () => null,
  SelectValue: () => null,
  SelectContent: ({ children }: { children: React.ReactNode }) => <>{children}</>,
  SelectItem: ({ children, value }: { children: React.ReactNode; value: string }) => <option value={value}>{children}</option>,
}));

const addBtn = () => screen.getAllByTestId("button").at(-1)!;

describe("shared settings editors", () => {
  it("highlights the first case-insensitive match and preserves unmatched text", () => {
    const { rerender } = render(<div data-testid="highlight"><Highlighted text="Alpha alpha" query="ALPHA" /></div>);
    expect(screen.getByTestId("highlight").innerHTML).toContain(">Alpha</mark>");
    rerender(<div data-testid="highlight"><Highlighted text="Alpha alpha" query="missing" /></div>);
    expect(screen.getByTestId("highlight").innerHTML).not.toContain("<mark");
    rerender(<div data-testid="highlight"><Highlighted text="Alpha alpha" /></div>);
    expect(screen.getByTestId("highlight")).toHaveTextContent("Alpha alpha");
  });

  it("emits parsed JSON, reports invalid input and clears empty input", () => {
    const onChange = vi.fn();
    const { rerender } = render(<JsonEditor value={{ a: 1 }} onChange={onChange} />);
    const input = screen.getByTestId("json-editor");
    fireEvent.change(input, { target: { value: '{"a":2}' } });
    expect(onChange).toHaveBeenLastCalledWith({ a: 2 });
    fireEvent.change(input, { target: { value: "{" } });
    expect(screen.getByTestId("json-error")).toHaveTextContent("Invalid JSON");
    fireEvent.change(input, { target: { value: " " } });
    expect(onChange).toHaveBeenLastCalledWith(undefined);
    expect(screen.getByTestId("json-error")).toBeEmptyDOMElement();
    rerender(<JsonEditor value={null} onChange={onChange} />);
    expect(input).toHaveValue("");
  });

  it("falls back to String(value) when JSON serialization throws", () => {
    const circular: Record<string, unknown> = {};
    circular.self = circular;
    render(<JsonEditor value={circular} onChange={vi.fn()} />);
    expect(screen.getByTestId("json-editor")).toHaveValue("[object Object]");
  });

  it("Toggle forwards changes and Section toggles children visibility", () => {
    const onChange = vi.fn();
    render(<Toggle active onChange={onChange} disabled />);
    expect(screen.getByTestId("toggle")).toHaveAttribute("data-state", "checked");
    fireEvent.click(screen.getByTestId("toggle"));
    expect(onChange).toHaveBeenCalledWith(false);

    render(<Section title="sec"><span data-testid="sec-body">body</span></Section>);
    expect(screen.queryByTestId("sec-body")).toBeNull();
    fireEvent.click(screen.getByText("sec"));
    expect(screen.getByTestId("sec-body")).toBeInTheDocument();
    fireEvent.click(screen.getByText("sec"));
    expect(screen.queryByTestId("sec-body")).toBeNull();
  });

  it("FieldLabel renders description, highlight and reset affordance", () => {
    const t = (key: string, fallback?: string) => fallback ?? key;
    const onReset = vi.fn();
    render(<FieldLabel field={{ key: "k", label: "L", type: "string" }} t={t} />);
    expect(screen.queryByRole("button")).toBeNull();
    render(<FieldLabel field={{ key: "autoCompact", label: "Auto Compact", type: "boolean", description: "desc text" }} t={t} nonDefault onReset={onReset} highlight="compact" />);
    const reset = screen.getAllByRole("button").at(-1)!;
    expect(reset.getAttribute("aria-label")).toBe("settings.resetToDefault");
    fireEvent.click(reset);
    expect(onReset).toHaveBeenCalled();
  });

  it("KvEditor edits values, deletes entries and adds new keys", () => {
    const onChange = vi.fn();
    const { rerender } = render(<KvEditor items={{ A: "1", B: "2" }} onChange={onChange} keyPlaceholder="ENV_KEY" />);
    const inputs = screen.getAllByTestId("input");
    expect(inputs[0]).toHaveValue("A");
    fireEvent.change(inputs[1], { target: { value: "9" } });
    expect(onChange).toHaveBeenLastCalledWith({ A: "9", B: "2" });
    fireEvent.click(screen.getAllByTestId("button")[0]);
    expect(onChange).toHaveBeenLastCalledWith({ B: "2" });
    rerender(<KvEditor items={{ B: "2" }} onChange={onChange} keyPlaceholder="ENV_KEY" />);
    const [keyIn, valIn] = screen.getAllByTestId("input").slice(-2);
    expect(keyIn).toHaveAttribute("placeholder", "ENV_KEY");
    fireEvent.change(keyIn, { target: { value: "C" } });
    fireEvent.change(valIn, { target: { value: "3" } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenLastCalledWith({ B: "2", C: "3" });
    fireEvent.change(keyIn, { target: { value: "  " } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenCalledTimes(3);
  });

  it("StringListEditor edits, deletes, and adds via Enter and button", () => {
    const onChange = vi.fn();
    const { rerender } = render(<StringListEditor items={["a", "b"]} onChange={onChange} addLabel="ADD" />);
    const inputs = screen.getAllByTestId("input");
    fireEvent.change(inputs[1], { target: { value: "b2" } });
    expect(onChange).toHaveBeenLastCalledWith(["a", "b2"]);
    fireEvent.click(screen.getAllByTestId("button")[0]);
    expect(onChange).toHaveBeenLastCalledWith(["b"]);
    rerender(<StringListEditor items={["b"]} onChange={onChange} addLabel="ADD" />);
    const draft = screen.getByTestId("string-list-draft");
    expect(draft).toHaveAttribute("placeholder", "ADD");
    fireEvent.change(draft, { target: { value: "c" } });
    fireEvent.keyDown(draft, { key: "Enter" });
    expect(onChange).toHaveBeenLastCalledWith(["b", "c"]);
    rerender(<StringListEditor items={["b"]} onChange={onChange} addLabel="ADD" />);
    fireEvent.change(screen.getByTestId("string-list-draft"), { target: { value: "d" } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenLastCalledWith(["b", "d"]);
    fireEvent.change(screen.getByTestId("string-list-draft"), { target: { value: " " } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenCalledTimes(4);
  });

  it("KvSelectEditor adds keys with first option and deletes entries", () => {
    const onChange = vi.fn();
    const { rerender } = render(<KvSelectEditor items={{ skillA: "on" }} onChange={onChange} valueOptions={["on", "off"]} />);
    fireEvent.change(screen.getByTestId("select"), { target: { value: "off" } });
    expect(onChange).toHaveBeenLastCalledWith({ skillA: "off" });
    fireEvent.click(screen.getAllByTestId("button")[0]);
    expect(onChange).toHaveBeenLastCalledWith({});
    rerender(<KvSelectEditor items={{}} onChange={onChange} valueOptions={["on", "off"]} keyPlaceholder="SKILL" />);
    const keyIn = screen.getAllByTestId("input").at(-1)!;
    expect(keyIn).toHaveAttribute("placeholder", "SKILL");
    fireEvent.change(keyIn, { target: { value: "skillB" } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenLastCalledWith({ skillB: "on" });
  });

  it("ObjectEditor edits boolean, select, string and list sub-fields, collapsing to undefined when empty", () => {
    const onChange = vi.fn();
    const fields = [
      { key: "b", label: "Bool", type: "boolean" as const },
      { key: "s", label: "Sel", type: "select" as const, options: ["x", "y"] },
      { key: "t", label: "Str", type: "string" as const, placeholder: "PH" },
      { key: "l", label: "List", type: "string[]" as const },
    ];
    const { rerender } = render(<ObjectEditor value={{ b: true, s: "x", t: "hi", l: ["a"] }} onChange={onChange} fields={fields} addLabel="ADD_ITEM" />);
    fireEvent.click(screen.getByTestId("toggle"));
    expect(onChange).toHaveBeenLastCalledWith({ s: "x", t: "hi", l: ["a"] });
    rerender(<ObjectEditor value={{ b: false, s: "x", t: "hi", l: ["a"] }} onChange={onChange} fields={fields} addLabel="ADD_ITEM" />);
    fireEvent.change(screen.getAllByTestId("select")[0], { target: { value: "__none__" } });
    expect(onChange).toHaveBeenLastCalledWith({ b: false, t: "hi", l: ["a"] });
    rerender(<ObjectEditor value={{ b: false, t: "hi", l: ["a"] }} onChange={onChange} fields={fields} addLabel="ADD_ITEM" />);
    const strInput = screen.getAllByTestId("input").find((el) => el.getAttribute("placeholder") === "PH")!;
    fireEvent.change(strInput, { target: { value: "" } });
    expect(onChange).toHaveBeenLastCalledWith({ b: false, l: ["a"] });
    rerender(<ObjectEditor value={{ b: false }} onChange={onChange} fields={fields} addLabel="ADD_ITEM" />);
    const listDraft = screen.getByTestId("string-list-draft");
    expect(listDraft).toHaveAttribute("placeholder", "ADD_ITEM");
    fireEvent.change(listDraft, { target: { value: "z" } });
    fireEvent.click(addBtn());
    expect(onChange).toHaveBeenLastCalledWith({ b: false, l: ["z"] });
    rerender(<ObjectEditor value={{ b: true }} onChange={onChange} fields={fields} addLabel="ADD_ITEM" />);
    fireEvent.click(screen.getByTestId("toggle"));
    expect(onChange).toHaveBeenLastCalledWith(undefined);
  });

  it("FieldRow, SubHeading and Hint render children", () => {
    render(
      <div>
        <FieldRow label="row" icon={<i data-testid="icon" />}><span data-testid="row-child">c</span></FieldRow>
        <SubHeading><span data-testid="sub">s</span></SubHeading>
        <Hint><span data-testid="hint-child">h</span></Hint>
      </div>,
    );
    expect(screen.getByTestId("icon")).toBeInTheDocument();
    expect(screen.getByTestId("row-child")).toBeInTheDocument();
    expect(screen.getByTestId("sub")).toBeInTheDocument();
    expect(screen.getByTestId("hint-child")).toBeInTheDocument();
  });
});

describe("PathInput", () => {
  const nowSec = () => Math.floor(Date.now() / 1000);
  const suggestion = (over: Partial<{ name: string; full_path: string; is_dir: boolean; modified: number }> = {}) => ({ name: "dir1", full_path: "/tmp/dir1", is_dir: true, modified: nowSec() - 2, ...over });
  const type = (value: string) => fireEvent.change(screen.getAllByTestId("input")[0], { target: { value } });
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  // 真实 timers：fake timers 会饿死 React 被动更新的调度，blur 隐藏分支测不到
  const settle = () => waitFor(() => expect(document.body.innerHTML).not.toMatch(/animate-fade-in-fast/), { timeout: 2000 });

  beforeEach(() => {
    vi.mocked(invoke).mockReset();
    vi.mocked(isDesktop).mockReturnValue(false);
    open.mockReset();
    mockDesktop((cmd, args) => (cmd === "desktop_dialog_open" ? open(args) : null));
  });

  it("shows hint when empty, fetches suggestions with debounce and renders them", async () => {
    const onChange = vi.fn();
    vi.mocked(invoke).mockResolvedValue([suggestion()]);
    render(<PathInput value={undefined} onChange={onChange} pathType="directory" />);
    expect(screen.getByText("settings.editor.dirHint")).toBeInTheDocument();
    type("/tm");
    await waitFor(() => expect(screen.getByText("dir1")).toBeInTheDocument());
    fireEvent.focus(screen.getAllByTestId("input")[0]);
    expect(screen.getByText("dir1")).toBeInTheDocument();
    expect(invoke).toHaveBeenCalledWith("fs_autocomplete", { input: "/tm" });
    expect(screen.getByText("settings.editor.justNow")).toBeInTheDocument();
  });

  it("formats older timestamps (hours / days / date) and clears suggestions on empty input", async () => {
    const onChange = vi.fn();
    vi.mocked(invoke).mockImplementation(async (_cmd: string, args: { input: string }) => {
      if (args.input === "/h") return [suggestion({ modified: nowSec() - 7200 })];
      if (args.input === "/d") return [suggestion({ modified: nowSec() - 5 * 86400 })];
      if (args.input === "/o") return [suggestion({ name: "old", full_path: "/old", is_dir: false, modified: nowSec() - 90 * 86400 })];
      return [];
    });
    render(<PathInput value={undefined} onChange={onChange} pathType="file" />);
    expect(screen.getByText("settings.editor.fileHint")).toBeInTheDocument();
    type("/h");
    await waitFor(() => expect(screen.getByText("2settings.editor.hoursAgo")).toBeInTheDocument());
    type("/d");
    await waitFor(() => expect(screen.getByText("5settings.editor.daysAgo")).toBeInTheDocument());
    type("/o");
    await waitFor(() => expect(screen.getByText("old")).toBeInTheDocument());
    const year = new Date(nowSec() * 1000 - 90 * 86400000);
    const ymd = `${year.getFullYear()}-${String(year.getMonth() + 1).padStart(2, "0")}-${String(year.getDate()).padStart(2, "0")}`;
    expect(screen.getByText(ymd)).toBeInTheDocument();
    fireEvent.mouseDown(screen.getByText("old"));
    expect(onChange).toHaveBeenLastCalledWith("/old");
    type("");
    await sleep(250);
    expect(screen.queryByText("old")).toBeNull();
  });

  it("keyboard navigation: arrows cycle, Tab picks highlighted-or-first, Enter picks highlighted, Escape hides", async () => {
    const onChange = vi.fn();
    vi.mocked(invoke).mockResolvedValue([suggestion(), suggestion({ name: "dir2", full_path: "/tmp/dir2" })]);
    render(<PathInput value="" onChange={onChange} pathType="directory" />);
    const input = screen.getAllByTestId("input")[0];
    type("/t");
    await waitFor(() => expect(screen.getByText("dir1")).toBeInTheDocument());
    expect(screen.getByText("dir2")).toBeInTheDocument();
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "ArrowDown" });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(onChange).toHaveBeenLastCalledWith("/tmp/dir1/");
    type("/t");
    await sleep(250);
    fireEvent.keyDown(input, { key: "ArrowUp" });
    fireEvent.keyDown(input, { key: "Tab" });
    expect(onChange).toHaveBeenLastCalledWith("/tmp/dir2/");
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.queryByText("dir1")).toBeNull();
  });

  it("picks a file suggestion, hides on blur, ignores invoke failures, skips empty input", async () => {
    const onChange = vi.fn();
    vi.mocked(invoke).mockResolvedValue([suggestion({ is_dir: false })]);
    render(<PathInput value={undefined} onChange={onChange} pathType="file" />);
    const input = screen.getAllByTestId("input")[0];
    type("~/x");
    await waitFor(() => expect(screen.getByText("dir1")).toBeInTheDocument());
    fireEvent.mouseDown(screen.getByText("dir1"));
    expect(onChange).toHaveBeenLastCalledWith("/tmp/dir1");
    type("~/y");
    await waitFor(() => expect(screen.getByText("dir1")).toBeInTheDocument());
    fireEvent.focusOut(input);
    await settle();
    expect(screen.queryByText("dir1")).toBeNull();
    vi.mocked(invoke).mockRejectedValue(new Error("boom"));
    type("~/z");
    await sleep(250);
    expect(screen.queryByText("dir1")).toBeNull();
    const callsBefore = vi.mocked(invoke).mock.calls.length;
    type("");
    await sleep(250);
    expect(vi.mocked(invoke).mock.calls.length).toBe(callsBefore);
  });

  it("directory pick button appears only on desktop and forwards the native selection", async () => {
    vi.mocked(isDesktop).mockReturnValue(true);
    const onChange = vi.fn();
    render(<PathInput value={undefined} onChange={onChange} pathType="directory" />);
    open.mockRejectedValue(new Error("cancel"));
    fireEvent.click(screen.getAllByTestId("button")[0]);
    await waitFor(() => expect(open).toHaveBeenCalledWith(expect.objectContaining({ directory: true })));
    expect(onChange).not.toHaveBeenCalled();
    open.mockResolvedValue("/chosen/dir");
    fireEvent.click(screen.getAllByTestId("button")[0]);
    await waitFor(() => expect(onChange).toHaveBeenCalledWith("/chosen/dir"));
    render(<PathInput value={undefined} onChange={vi.fn()} pathType="file" />);
    open.mockResolvedValue(null);
    fireEvent.click(screen.getAllByTestId("button").at(-1)!);
    await waitFor(() => expect(open).toHaveBeenLastCalledWith(expect.objectContaining({ directory: false })));
    expect(onChange).toHaveBeenCalledTimes(1);
  });
});
