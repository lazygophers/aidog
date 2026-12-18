// 侧栏平台导航徽标（F25）：文字色不能直接用 --warn（浅色下对 warn-bg 只有 3.96:1），要向前景色混深到 ≥4.5:1。
// 实际对比度由 Playwright 在深浅两主题下读 getComputedStyle 计算（见批次 3 进度文件）；这里锁住样式规则不被改回。
import { describe, it, expect } from "vitest";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";

const css = readFileSync(resolve(process.cwd(), "src/styles/globals.css"), "utf8");

describe(".g3-item-badge 文字色", () => {
  it("向 --foreground 混合，不直接用 var(--warn)", () => {
    const block = css.match(/\.g3-item-badge\s*\{([^}]*)\}/)?.[1] ?? "";
    expect(block).toMatch(/color:\s*color-mix\([^)]*var\(--warn\)[^)]*var\(--foreground\)[^)]*\)/);
  });
});
