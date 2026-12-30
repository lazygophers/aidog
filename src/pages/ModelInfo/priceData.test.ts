// 防漂移检查：前端 CNY_PER_USD 须与后端 internal/billing/price.go 的 CNYPerUSD 相等。
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, it, expect } from "vitest";
import { CNY_PER_USD, toUsd } from "./priceData";

describe("CNY_PER_USD", () => {
  it("与后端 price.go 常量一致", () => {
    const src = readFileSync(resolve(process.cwd(), "internal/billing/price.go"), "utf8");
    const m = /const CNYPerUSD = ([0-9.]+)/.exec(src);
    expect(m).not.toBeNull();
    expect(CNY_PER_USD).toBe(Number(m![1]));
  });
  it("toUsd 仅换算 CNY", () => {
    expect(toUsd(CNY_PER_USD, "CNY")).toBe(1);
    expect(toUsd(5, "USD")).toBe(5);
    expect(toUsd(5)).toBe(5);
  });
});
