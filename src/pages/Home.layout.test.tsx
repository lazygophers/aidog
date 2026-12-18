// 首页布局回归（设计评审 F1 F2 F21 F26）：jsdom 无排版，这里锁 home.css 的容器查询规则；
// 几何证据（1024 / 1280 宽两块面板不相交、流向图右列完整、分组列不截断）由 Playwright 真渲染断言，见批次进度文件。
import { describe, it, expect } from "vitest";
import { readFileSync } from "node:fs";

const css = readFileSync(`${process.cwd()}/src/pages/Home/home.css`, "utf8");

/** 取 `@container (max-width: <w>px){...}` 整块（块内可含嵌套花括号）。 */
function containerBlock(w: number): string {
  const head = css.indexOf(`@container (max-width: ${w}px)`);
  if (head < 0) return "";
  let i = css.indexOf("{", head), depth = 0;
  const start = i;
  for (; i < css.length; i++) {
    if (css[i] === "{") depth++;
    if (css[i] === "}" && --depth === 0) break;
  }
  return css.slice(start, i + 1);
}

describe("home.css 响应式规则", () => {
  it("流向图行在 ≤1200px 容器宽度改为单列（额度与花费面板移到图下方）", () => {
    const b = containerBlock(1200);
    expect(b).toContain(".hm-two.flow");
    expect(b).toContain(".hm-side");
  });

  it("≤820px 容器宽度的指标区改成一排四列，首屏不被 2×2 读数占满", () => {
    const b = containerBlock(820);
    expect(b).toMatch(/\.hm-ro\{[^}]*grid-template-columns:repeat\(4/);
  });

  it("最近请求的分组列有固定列宽，不被挤成零宽", () => {
    expect(css).toMatch(/\.hm-tbl \.c-gr\{width:\d+px/);
  });
});
