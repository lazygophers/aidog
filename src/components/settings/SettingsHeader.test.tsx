// 近黑强调色那一轮的护栏：选中态不能用 --primary 当**前景**。
//
// --primary 映射 token `accent`，深色下是近黑 #101012；拿它当字色，
// 选中项就是近黑压在近黑底上。前景走 --accent（token `accent-text`）。
// 页头的 表单 / JSON 切换现在是 st.css 的 .st-seg，护栏同时检查样式表。
import { describe, it, expect, vi } from "vitest";
import { render, screen } from "../../test/render";
import { SettingsHeader } from "./SettingsHeader";
import { readFileSync } from "node:fs";

const stCss = readFileSync("src/components/settings/st.css", "utf8");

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
    const rule = (sel: string) => stCss.split("\n").find((l) => l.startsWith(sel)) ?? "";
    expect(rule(".st-seg button.on")).toContain("var(--st-brand)");
    expect(rule(".st-seg button.on")).not.toContain("var(--primary)");
    expect(stCss).toContain("--st-brand:var(--accent)");
  });
});
