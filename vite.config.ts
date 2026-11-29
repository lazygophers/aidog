/// <reference types="vitest/config" />
import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import fs from "node:fs";
import path from "node:path";

// @ts-expect-error process is a nodejs global
const host = process.env.TAURI_DEV_HOST;

// 桌面 webview 的资源协议不剥离 /ui 前缀（tauri get_asset 直接查 dist/<path>），
// 把整份产物复制进 dist/ui/，让绝对引用 /ui/assets/* 在协议根下也能命中。
// 浏览器与内核 --ui-dir 托管侧自带 strip /ui + SPA 回落，用根拷贝即可。
function uiNestedCopy(): Plugin {
  return {
    name: "aidog-ui-nested-copy",
    apply: "build",
    closeBundle() {
      const root = path.resolve(import.meta.dirname, "dist");
      const dest = path.join(root, "ui");
      fs.rmSync(dest, { recursive: true, force: true });
      fs.mkdirSync(dest);
      for (const entry of fs.readdirSync(root, { withFileTypes: true })) {
        if (entry.name === "ui") continue;
        fs.cpSync(path.join(root, entry.name), path.join(dest, entry.name), { recursive: true });
      }
    },
  };
}

// https://vite.dev/config/
export default defineConfig(async () => ({
  // 页面路由用真 path（/ui/settings/api 两级）：相对 base 在两级子路径下资源落错目录，
  // 改绝对 /ui/ 后浏览器托管（代理端口 /ui/，ADR 0010）任意深度子路径资源都命中。
  base: "/ui/",
  plugins: [react(), tailwindcss(), uiNestedCopy()],

  resolve: {
    // ponytail: @ alias 供 shadcn 组件 (@/components/ui, @/lib/utils) 解析, 与 tsconfig paths 同步
    alias: {
      "@": path.resolve(import.meta.dirname, "./src"),
      // aidog_i18n crate：前端 locale JSON 真值源（Rust/前端共享，禁抄第二份）
      "@aidog-i18n": path.resolve(import.meta.dirname, "./src-tauri/crates/aidog_i18n"),
    },
  },

  clearScreen: false,
  server: {
    port: 1420,
    strictPort: true,
    host: host || false,
    hmr: host
      ? {
          protocol: "ws",
          host,
          port: 1421,
        }
      : undefined,
    watch: {
      // ponytail: 排除 src-tauri + 所有 worktree（task worktree 内 dist 改动会触发误 reload）
      ignored: ["**/src-tauri/**", "**/.worktrees/**"],
    },
  },
  build: {
    rolldownOptions: {
      input: {
        main: "./index.html",
        popover: "./popover.html",
      },
    },
  },
  test: {
    globals: true,
    environment: "jsdom",
    setupFiles: ["./src/test/setup.ts"],
    css: false,
    // 默认 5s 在满载机器上不够：userEvent 驱动的组件测试单跑 1-2s，并发跑时同一批
    // jsdom worker 抢 CPU 会冲到 6s+，表现为随机文件超时（每次失败集合都不同）。
    // 15s 只挡真正卡死的用例，不改变任何断言。
    testTimeout: 15000,
    // 默认 workers = CPU-1（本机 8 核起 7 个）。jsdom + userEvent 的组件测试是 CPU 密集型，
    // 7 个并跑互相抢核，等待型断言（waitFor/findBy）随机超时。压到 4 个换稳定。
    maxWorkers: 4,
    include: ["src/**/*.{test,spec}.{ts,tsx}"],
    coverage: {
      provider: "v8",
      reporter: ["text", "text-summary", "html", "lcov"],
      reportsDirectory: "./coverage",
      // 仅统计已建立测试覆盖的纯逻辑层 + 共享展示组件 + 服务封装。
      // 巨石页面 / 编排容器（Platforms/Groups/Logs/Settings/editors 等）IPC fan-out +
      // 乐观更新 + epoch 守卫，全量渲染测成本极高且脆，按 PRD §6 决策不纳入分母
      // （避免为薄编排壳硬凑行覆盖）。其纯函数逻辑已抽至 utils/shared，单独测覆盖。
      include: [
        "src/utils/**/*.ts",
        "src/components/charts/*.ts",
        "src/components/shared/**/*.{ts,tsx}",
        "src/services/api/**/*.ts",
      ],
      exclude: [
        "src/**/*.{test,spec}.{ts,tsx}",
        "src/test/**",
      ],
      // 阈值贴着实测水位下方设（实测 stmt 95.7 / branch 90.1 / func 97.2 / line 97.2），
      // 留几个点的余量给正常波动，退化立刻红。
      thresholds: {
        branches: 88,
        functions: 95,
        lines: 95,
        statements: 93,
      },
    },
  },
}));
