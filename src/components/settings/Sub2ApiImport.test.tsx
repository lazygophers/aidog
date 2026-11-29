// Sub2ApiImportSection 就近测试（批次 7 覆盖率）：粘贴解析 / 选文件双入口、
// 账号预览（协议映射徽标 / key 脱敏三分支 / 未识别兜底）、勾选与导入全链路。
// Select mock 成原生 <select>（_shared.test.tsx 先例）；JsonCodeEditor stub 成 textarea。

import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "../../test/render";
import userEvent from "@testing-library/user-event";

const h = vi.hoisted(() => ({
  parse: vi.fn(),
  readFile: vi.fn(),
  import: vi.fn(),
  pickPath: vi.fn(),
  buildProtocols: vi.fn(),
  mapPlatform: vi.fn(),
  toPlatformJson: vi.fn(),
  onReport: vi.fn(),
}));

vi.mock("../../services/pathPicker", () => ({ pickPath: h.pickPath }));
vi.mock("../../services/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../services/api")>();
  return { ...actual, sub2apiApi: { parse: h.parse, readFile: h.readFile, import: h.import } };
});
vi.mock("../../domains/platforms/defaults", () => ({ buildProtocolsFromPresets: h.buildProtocols }));
vi.mock("../../domains/platforms/useProtocolMeta", () => ({ useProtocolLabelMap: () => ({}) }));
vi.mock("../../utils/sub2apiMatch", () => ({
  mapPlatformToProtocol: h.mapPlatform,
  sub2apiAccountToPlatformJson: h.toPlatformJson,
}));
vi.mock("../../components/shared", () => ({
  useReveal: () => ({ ref: vi.fn(), shown: true }),
  makeRipple: vi.fn(),
  JsonCodeEditor: ({ value, onChange }: { value?: string; onChange: (v: string) => void }) => (
    <textarea data-testid="json-editor" value={value ?? ""} onChange={(e) => onChange(e.target.value)} />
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

import { Sub2ApiImportSection } from "./Sub2ApiImport";

const t = (k: string, fb?: string) => fb ?? k;

const ACCOUNTS = [
  { name: "acc-a", platform: "anthropic", apiKey: "sk-abcdefghijklmnopqrstuvwx", baseUrl: "https://a.example.com" },
  { name: "acc-b", platform: "mystery", apiKey: "short", baseUrl: "" },
  { name: "acc-c", platform: "openai", apiKey: undefined, baseUrl: "https://c.example.com" },
];

beforeEach(() => {
  vi.clearAllMocks();
  h.buildProtocols.mockResolvedValue([
    { value: "anthropic", label: "Anthropic" },
    { value: "openai", label: "OpenAI" },
    { value: "glm_coding", label: "GLM Coding", codingPlan: true },
  ]);
  h.mapPlatform.mockImplementation((p: string) =>
    ["anthropic", "openai", "gemini"].includes(p)
      ? { protocol: p, recognized: true }
      : { protocol: "openai", recognized: false },
  );
  h.toPlatformJson.mockImplementation((acc: { name: string }) => ({ name: acc.name, platform_type: "openai" }));
  h.parse.mockResolvedValue({ accounts: ACCOUNTS });
  h.readFile.mockResolvedValue(JSON.stringify({ accounts: ACCOUNTS }));
  h.pickPath.mockResolvedValue("/picked/sub2api.json");
  h.import.mockResolvedValue({ applied: 2, skipped: 0, failed: [] });
});

describe("Sub2ApiImportSection", () => {
  it("空粘贴解析：显「先提供 JSON」错误", async () => {
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.parsePaste"));
    await waitFor(() => expect(screen.getByText(/importExport\.sub2api\.emptyInput/)).toBeTruthy());
    expect(h.parse).not.toHaveBeenCalled();
  });

  it("粘贴解析成功：账号列表渲染（脱敏长 key / 短 key / 无 key、base_url、未识别徽标）", async () => {
    const user = userEvent.setup();
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.change(screen.getByTestId("json-editor"), { target: { value: '{"accounts":[]}' } });
    fireEvent.click(screen.getByText("importExport.sub2api.parsePaste"));
    await waitFor(() => expect(screen.getByText("acc-a")).toBeTruthy());
    expect(h.parse).toHaveBeenCalledWith('{"accounts":[]}');
    // key 脱敏三分支：长 key 前后 4 位、≤10 位打码、缺 key 徽标
    expect(screen.getByText("sk-a\u2022\u2022\u2022\u2022uvwx")).toBeTruthy();
    expect(screen.getByText("••••")).toBeTruthy();
    expect(screen.getAllByText("importExport.sub2api.noKey").length).toBe(1);
    // base_url
    expect(screen.getByText("https://a.example.com")).toBeTruthy();
    // 未识别（mystery 平台）徽标
    expect(screen.getAllByText("importExport.sub2api.unrecognized").length).toBe(1);
    // 默认全选 + selected chip
    expect(screen.getByText("3/3")).toBeTruthy();
    // 协议下拉渲染（codingPlan 过滤后）：3 行 × 2 选项
    expect(screen.getAllByTestId("select").length).toBe(3);
    expect(screen.getAllByText("Anthropic").length).toBe(3);
    expect(screen.queryAllByText("GLM Coding").length).toBe(0);
  });

  it("粘贴解析失败：显错误并清空列表", async () => {
    h.parse.mockRejectedValue("parse-fail");
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.change(screen.getByTestId("json-editor"), { target: { value: "junk" } });
    fireEvent.click(screen.getByText("importExport.sub2api.parsePaste"));
    await waitFor(() => expect(screen.getByText(/parse-fail/)).toBeTruthy());
  });

  it("选文件入口：pickPath → readFile → 解析；pickPath 取消（null）不解析", async () => {
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(screen.getByText("acc-a")).toBeTruthy());
    expect(h.readFile).toHaveBeenCalledWith("/picked/sub2api.json");
    expect(h.parse).toHaveBeenCalledWith(JSON.stringify({ accounts: ACCOUNTS }));
    // 粘贴框回填了文件文本
    expect((screen.getByTestId("json-editor") as HTMLTextAreaElement).value).toContain("accounts");

    // 取消选择
    h.parse.mockClear();
    h.pickPath.mockResolvedValue(null as never);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(h.pickPath).toHaveBeenCalledTimes(2));
    expect(h.parse).not.toHaveBeenCalled();
  });

  it("选文件失败：显错误", async () => {
    h.pickPath.mockRejectedValue("pick-fail");
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(screen.getByText(/pick-fail/)).toBeTruthy());
  });

  it("勾选切换：行点击 / 键盘、全选 / 反选；协议下拉手改", async () => {
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(screen.getByText("3/3")).toBeTruthy());
    // 行点击取消选中（勾选圆点是行内唯一 role=button 元素）
    const circle = (name: string) => screen.getByText(name).parentElement!.querySelector('[role="button"]')!;
    fireEvent.click(circle("acc-a"));
    await waitFor(() => expect(screen.getByText("2/3")).toBeTruthy());
    // 键盘空格再勾回
    fireEvent.keyDown(circle("acc-a"), { key: " " });
    await waitFor(() => expect(screen.getByText("3/3")).toBeTruthy());
    // 反选 → 0/3 → 导入按钮禁用
    fireEvent.click(screen.getByText("importExport.deselectAll"));
    expect(screen.getByText("0/3")).toBeTruthy();
    expect((screen.getByText(/importExport\.sub2api\.importBtn/)).closest("button")).toHaveProperty("disabled", true);
    // 全选
    fireEvent.click(screen.getByText("importExport.selectAll"));
    expect(screen.getByText("3/3")).toBeTruthy();
    // 协议手改 → override 徽标消失（recognized:false 行改后不再显「未识别」）
    const unknownRow = screen.getByText("acc-b").parentElement!;
    expect(screen.getAllByText("importExport.sub2api.unrecognized").length).toBe(1);
    const rowSelect = unknownRow.querySelector("select") as HTMLSelectElement;
    fireEvent.change(rowSelect, { target: { value: "anthropic" } });
    await waitFor(() => expect(screen.queryAllByText("importExport.sub2api.unrecognized").length).toBe(0));
  });

  it("导入成功：payload 只含选中行、autoGroup 透传、onReport 回调", async () => {
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(screen.getByText("3/3")).toBeTruthy());
    fireEvent.click(screen.getByText("acc-c").parentElement!.querySelector('[role="button"]')!); // 取消第三行
    fireEvent.click(screen.getByText(/importExport\.sub2api\.importBtn/));
    await waitFor(() => expect(h.onReport).toHaveBeenCalled());
    expect(h.toPlatformJson).toHaveBeenCalledTimes(2);
    expect(h.toPlatformJson.mock.calls.every((c) => c[0].name !== "acc-c")).toBe(true);
    expect(h.import).toHaveBeenCalledWith(expect.any(Array), [], true);
  });

  it("autoGroup 关闭后导入透传 false；导入失败显错误不回调", async () => {
    render(<Sub2ApiImportSection onReport={h.onReport} />);
    fireEvent.click(screen.getByText("importExport.sub2api.pickFile"));
    await waitFor(() => expect(screen.getByText("3/3")).toBeTruthy());
    fireEvent.click(screen.getByRole("switch"));
    h.import.mockRejectedValue("import-fail");
    fireEvent.click(screen.getByText(/importExport\.sub2api\.importBtn/));
    await waitFor(() => expect(screen.getByText(/import-fail/)).toBeTruthy());
    expect(h.import).toHaveBeenLastCalledWith(expect.any(Array), [], false);
    expect(h.onReport).not.toHaveBeenCalled();
  });
});
