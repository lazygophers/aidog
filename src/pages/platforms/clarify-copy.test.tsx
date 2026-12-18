// 文案澄清：档位 L 常驻说明、编辑页导航计数的含义。锚 data-testid。
import { describe, expect, it } from "vitest";
import { render, screen } from "../../test/render";
import { PlatformRowCols } from "./PlatformRow";
import { EditNav } from "./EditNav";

describe("PlatformRowCols 档位 L 常驻说明", () => {
  it("列头下方常驻一行说明（不只在悬停里）", () => {
    const t = ((k: string, d?: string) => d ?? k) as never;
    render(<PlatformRowCols t={t} />);
    const hint = screen.getByTestId("platform-row-lhint");
    expect(hint.textContent ?? "").not.toBe("");
    expect(hint.textContent).toContain("L");
  });
});

describe("EditNav 计数的含义", () => {
  it("带 countHint 的计数有 title 与读屏文本；没带的不加", () => {
    render(<EditNav label="nav" active="a" onSelect={() => {}} sections={[
      { id: "a", label: "A", count: "0/8", countHint: "Model slots filled / total" },
      { id: "b", label: "B", count: "2" },
    ]} />);
    const a = screen.getByTestId("pe-count-a");
    expect(a.getAttribute("title")).toBe("Model slots filled / total");
    expect(a.getAttribute("aria-label")).toContain("0/8");
    expect(screen.getByTestId("pe-count-b").getAttribute("title")).toBeNull();
  });
});
