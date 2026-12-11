// 近黑强调色那一轮的护栏：选中态不能用 --primary 当**前景**。
//
// --primary 映射 token `accent`，深色下是近黑 #101012；拿它当字色，
// 选中项就是近黑压在近黑底上。前景走 --accent（token `accent-text`）。
// 页头的 表单 / JSON 切换走共用分段控件 Seg（insight.css 的 .ins-seg），护栏同时检查样式表。
import { describe, it, expect, vi } from "vitest";
import { render, screen } from "../../test/render";
import { SettingsHeader } from "./SettingsHeader";
import { readFileSync } from "node:fs";

const stCss = readFileSync("src/components/settings/st.css", "utf8");
const insCss = readFileSync("src/components/stats/insight.css", "utf8");

describe("SettingsHeader 的 mode 切换按钮", () => {
  it("选中态用 aria-pressed 标出，且选中样式不取 --primary 当前景", () => {
    render(
      <SettingsHeader
        title="T"
        mode="gui"
        onModeChange={vi.fn()}
        search=""
        onSearchChange={vi.fn()}
        onLoadRecommended={vi.fn()}
        onImport={vi.fn()}
        onSave={vi.fn()}
        saving={false}
        toast=""
        dirty={false}
      />,
    );
    expect(screen.getByTestId("settings-mode-gui")).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByTestId("settings-mode-json")).toHaveAttribute("aria-pressed", "false");
    const rule = (sel: string) => insCss.split("\n").find((l) => l.startsWith(sel)) ?? "";
    expect(rule(".ins-seg button[aria-pressed=\"true\"]")).toContain("var(--accent)");
    expect(rule(".ins-seg button[aria-pressed=\"true\"]")).not.toContain("var(--primary)");
    expect(stCss).toContain("--st-brand:var(--accent)");
  });
});

describe("SettingsHeader 未保存计数", () => {
  const base = { title: "T", mode: "gui" as const, onModeChange: vi.fn(), onSave: vi.fn(), saving: false, toast: "", dirty: false };
  it("0 处未保存时不显示提示", () => {
    render(<SettingsHeader {...base} unsavedCount={0} />);
    expect(screen.queryByTestId("st-unsaved")).toBeNull();
  });
  it("有未保存更改时显示计数", () => {
    render(<SettingsHeader {...base} unsavedCount={2} dirty />);
    expect(screen.getByTestId("st-unsaved")).toHaveTextContent("2");
  });
});
