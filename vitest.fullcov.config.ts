// 全分母覆盖率测量用：include 扩到全部 src，目标口径（goal 禁止任何接口跳过）。
// 默认 `yarn test:cov` 仍走 vite.config.ts 的受限分母；本文件仅经 --config 显式使用。
import { defineConfig } from "vitest/config";
import base from "./vite.config.ts";

export default async () => {
	const resolved =
		typeof base === "function"
			? await base({ command: "serve", mode: "test" })
			: base;
	resolved.test = resolved.test ?? {};
	resolved.test.coverage = {
		provider: "v8" as const,
		reporter: ["text-summary", "lcov"],
		reportsDirectory: "./coverage-full",
		enabled: true,
		reportOnFailure: true,
		include: ["src/**/*.{ts,tsx}"],
		exclude: ["src/**/*.{test,spec}.{ts,tsx}", "src/test/**"],
	};
	return defineConfig(resolved);
};
