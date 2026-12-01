// @vitest-environment node
import { resolveConfig } from "vite";
import { expect, test } from "vitest";

// 深层路由通过 /ui/ 加载资源；旧 vite.config.js 不得覆盖配置。
test("vite 解析到 vite.config.ts 且 base 支持深层路由", async () => {
  const cfg = await resolveConfig({ root: process.cwd(), configLoader: "runner" }, "build");
  expect(cfg.configFile).toMatch(/vite\.config\.ts$/);
  expect(cfg.base).toBe("/ui/");
});
