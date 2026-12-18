import { describe, it, expect } from "vitest";
import { render, screen } from "@testing-library/react";
import { Button } from "./button";

describe("Button outline 变体（批次 3 F8）", () => {
  it("用 secondary 填充 + input 描边，深色下不与页面底色融在一起（应用没有 .dark 祖先类，dark: 前缀不生效）", () => {
    render(<Button variant="outline" data-testid="b">x</Button>);
    const cls = screen.getByTestId("b").className.split(/\s+/);
    expect(cls).toContain("bg-secondary");
    expect(cls).toContain("border-input");
    expect(cls).not.toContain("bg-background");
  });
});
