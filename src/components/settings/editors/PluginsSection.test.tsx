// PluginsSectionInline 就近测试（批次 8 覆盖率）：enabledPlugins 增删开关、marketplace 增删改、
// MarketplaceSourceEditor 九类 source（字段行 / skipLfs / headers JSON / settings 内嵌 plugins / autoUpdate）、
// pluginConfigs JSON、skipped 两个列表。Harness 按字段合并回灌（对齐外层编辑器语义），交互多步状态累积。
import { describe, expect, it, vi } from "vitest";
import { useState } from "react";
import { fireEvent, render, screen } from "../../../test/render";

vi.mock("../../../services/transport", () => ({ invoke: vi.fn(), isTauri: vi.fn(() => false) }));
vi.mock("@tauri-apps/plugin-dialog", () => ({ open: vi.fn() }));
vi.mock("../../shared", () => ({
  useReveal: () => ({ ref: vi.fn(), shown: true }),
  makeRipple: vi.fn(),
  JsonCodeEditor: ({ value, onChange, error }: { value: string; onChange: (v: string) => void; error: string }) => (
    <><textarea data-testid="json-editor" value={value} onChange={(event) => onChange(event.target.value)} /><span data-testid="json-error">{error}</span></>
  ),
}));
vi.mock("@/components/ui/input", () => ({ Input: (props: React.InputHTMLAttributes<HTMLInputElement>) => <input {...props} data-testid={props["data-testid"] ?? "input"} /> }));
vi.mock("@/components/ui/button", () => ({ Button: ({ children, variant: _v, ...props }: React.ButtonHTMLAttributes<HTMLButtonElement> & { variant?: string }) => <button {...props} data-testid={props["data-testid"] ?? "button"}>{children}</button> }));
vi.mock("@/components/ui/select", () => ({
  Select: ({ children, value, onValueChange }: { children: React.ReactNode; value: string; onValueChange: (v: string) => void }) => <select data-testid="select" value={value} onChange={(e) => onValueChange(e.target.value)}>{children}</select>,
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

import { PluginsSectionInline } from "./PluginsSection";

function Harness({ initial }: { initial?: Record<string, any> }) {
  const [config, setConfig] = useState<Record<string, any>>(initial ?? {});
  return (
    <PluginsSectionInline
      config={config}
      updateField={(field, v) => setConfig((prev) => ({ ...prev, [field]: v }))}
    />
  );
}

const plusButtons = () => screen.getAllByTestId("button").filter((b) => b.textContent === "+");
const toggles = () => screen.getAllByTestId("toggle");

describe("PluginsSectionInline", () => {
  it("enabledPlugins：空/空白 key 不提交，Enter 与 + 添加，开关切换，删除归 undefined", () => {
    render(<Harness />);
    // 文档序 + 按钮：[插件添加, marketplace 添加, skippedPlugins 列表, skippedMarketplaces 列表]
    expect(plusButtons().length).toBe(4);
    // 空与空白 key → 不提交
    fireEvent.click(plusButtons()[0]);
    // 同名 placeholder 也被 skippedPlugins 列表草稿使用 → 取文档序第一个（插件区输入）
    const pluginInput = screen.getAllByPlaceholderText("plugin-name@marketplace")[0];
    fireEvent.change(pluginInput, { target: { value: "  " } });
    fireEvent.keyDown(pluginInput, { key: "Enter" });
    expect(screen.queryByText("p@m")).toBeNull();
    // 输入 key → Enter 添加
    fireEvent.change(pluginInput, { target: { value: "p@m" } });
    fireEvent.keyDown(pluginInput, { key: "Enter" });
    expect(screen.getByText("p@m")).toBeInTheDocument();
    expect(toggles()[0]).toHaveAttribute("data-state", "checked");
    // 开关 → false → 再开
    fireEvent.click(toggles()[0]);
    expect(toggles()[0]).toHaveAttribute("data-state", "unchecked");
    fireEvent.click(toggles()[0]);
    expect(toggles()[0]).toHaveAttribute("data-state", "checked");
    // 删除（title 锚）→ 唯一条目删空归 undefined；hover 着色分支顺带覆盖
    const removeBtn = screen.getByTitle("settings.plugins.removePlugin");
    fireEvent.mouseEnter(removeBtn);
    fireEvent.mouseLeave(removeBtn);
    fireEvent.click(removeBtn);
    expect(screen.queryByText("p@m")).toBeNull();
    // 再经 + 按钮添加（addPlugin 按钮路径）
    fireEvent.change(screen.getAllByPlaceholderText("plugin-name@marketplace")[0], { target: { value: "q@n" } });
    fireEvent.click(plusButtons()[0]);
    expect(screen.getByText("q@n")).toBeInTheDocument();
  });

  it("extraKnownMarketplaces：添加（空名不提交）、Path 字段、hover 与移除", () => {
    render(<Harness />);
    const mktInput = screen.getAllByPlaceholderText("marketplace-name")[0];
    fireEvent.change(mktInput, { target: { value: " " } });
    fireEvent.click(plusButtons()[1]);
    expect(screen.queryByText("team")).toBeNull();
    fireEvent.change(mktInput, { target: { value: "team" } });
    fireEvent.keyDown(mktInput, { key: "Enter" });
    expect(screen.getByText("team")).toBeInTheDocument();
    // Path 字段（placeholder i18n key 锚）
    const pathInput = screen.getByPlaceholderText("settings.plugins.localPathPh");
    fireEvent.change(pathInput, { target: { value: "/opt/x" } });
    expect(screen.getByPlaceholderText("settings.plugins.localPathPh")).toHaveValue("/opt/x");
    const removeMkt = screen.getByTitle("settings.plugins.removeMarketplace");
    fireEvent.mouseEnter(removeMkt);
    fireEvent.mouseLeave(removeMkt);
    fireEvent.click(removeMkt);
    expect(screen.queryByText("team")).toBeNull();
  });

  it("MarketplaceSourceEditor：github 字段行与 skipLfs、切 type 清空字段、directory path 字段", () => {
    render(<Harness initial={{ extraKnownMarketplaces: { team: { source: { source: "github" } } } }} />);
    // github 默认字段：repo（required）输入
    fireEvent.change(screen.getByPlaceholderText("owner/repo"), { target: { value: "acme/p" } });
    expect(screen.getByPlaceholderText("owner/repo")).toHaveValue("acme/p");
    // skipLfs toggle（当前唯一 toggle）
    fireEvent.click(toggles()[0]);
    expect(toggles()[0]).toHaveAttribute("data-state", "checked");
    // 切 type → 只留 source（字段清空）
    fireEvent.change(screen.getByTestId("select"), { target: { value: "directory" } });
    expect(screen.queryByPlaceholderText("owner/repo")).toBeNull();
    // directory 字段：path
    fireEvent.change(screen.getByPlaceholderText("/usr/local/share/claude/plugins"), { target: { value: "/opt/plugins" } });
    expect(screen.getByPlaceholderText("/usr/local/share/claude/plugins")).toHaveValue("/opt/plugins");
    // autoUpdate toggle
    fireEvent.click(toggles()[0]);
  });

  it("source=url：headers 输入非法 JSON 保持，合法 JSON 写对象", () => {
    const updateField = vi.fn();
    render(<PluginsSectionInline config={{ extraKnownMarketplaces: { team: { source: { source: "url", url: "https://x/marketplace.json" } } } }} updateField={updateField} />);
    const headers = screen.getByPlaceholderText('{"Authorization": "Bearer ${TOKEN}"}');
    fireEvent.change(headers, { target: { value: "{" } }); // catch 分支：不提交
    fireEvent.change(headers, { target: { value: '{"Authorization":"Bearer t"}' } });
    expect(updateField).toHaveBeenCalledTimes(1);
    // autoUpdate toggle（url source 也有）
    fireEvent.click(toggles()[0]);
    expect(updateField).toHaveBeenCalledTimes(2);
  });

  it("source=settings：+ Plugin 增项、plugin 名输入、内嵌 source 字段与 skipLfs、删末项归 undefined、autoUpdate", () => {
    render(<Harness initial={{ extraKnownMarketplaces: { team: { source: { source: "settings" } } } }} />);
    // + Plugin
    fireEvent.click(screen.getAllByTestId("button").find((b) => b.textContent === "+ Plugin")!);
    // plugin 名输入
    fireEvent.change(screen.getByPlaceholderText("plugin-name"), { target: { value: "helper" } });
    // 内嵌 github source（compact）：repo 输入走内嵌 onChange
    fireEvent.change(screen.getByPlaceholderText("owner/repo"), { target: { value: "a/b" } });
    // 三个 toggle：内嵌 skipLfs、内嵌 autoUpdate、外层 autoUpdate（文档序）
    expect(toggles().length).toBe(3);
    fireEvent.click(toggles()[2]); // 外层 autoUpdate
    fireEvent.click(toggles()[0]); // 内嵌 skipLfs
    expect(toggles()[0]).toHaveAttribute("data-state", "checked");
    expect(toggles()[2]).toHaveAttribute("data-state", "checked");
    // 删 plugin（IconClose：无文本无 title 按钮）→ 末项删除归 undefined
    const del = screen.getAllByTestId("button").find((b) => b.textContent === "" && !b.getAttribute("title") && b.getAttribute("data-testid") !== "toggle")!;
    fireEvent.click(del);
    expect(screen.queryByPlaceholderText("plugin-name")).toBeNull();
    // 外层 autoUpdate 保留为唯一 toggle，再点关掉
    expect(toggles().length).toBe(1);
    expect(toggles()[0]).toHaveAttribute("data-state", "checked");
    fireEvent.click(toggles()[0]);
    expect(toggles()[0]).toHaveAttribute("data-state", "unchecked");
  });

  it("pluginConfigs JsonEditor 与 skippedPlugins / skippedMarketplaces 列表添加", () => {
    render(<Harness initial={{ pluginConfigs: { "p@m": {} }, skippedPlugins: ["x@y"], skippedMarketplaces: [] }} />);
    fireEvent.change(screen.getByTestId("json-editor"), { target: { value: '{"p@m":{"a":1}}' } });
    // 两个列表草稿（draft testid），Enter 添加
    const drafts = screen.getAllByTestId("string-list-draft");
    fireEvent.change(drafts[0], { target: { value: "n@m" } });
    fireEvent.keyDown(drafts[0], { key: "Enter" });
    fireEvent.change(drafts[1], { target: { value: "mkt2" } });
    fireEvent.keyDown(drafts[1], { key: "Enter" });
    expect(screen.getByDisplayValue("n@m")).toBeInTheDocument();
    expect(screen.getByDisplayValue("mkt2")).toBeInTheDocument();
  });
});
