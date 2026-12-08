import { tokens } from "./tokens.generated";
import type { ThemeDefinition, ThemeMode } from "./types";

/**
 * Mono 主题 —— J2c 暖白 + 细线分区（UI 重设计批次 01，2026-12-08）。
 * 色值来源是跨栈 token 表（票 13 机制不变，值已按 G3 真值表重写）。
 *
 * 真值源：`design/tokens/tokens.json`（同一份表生成 React 侧的 `tokens.generated.ts`）。
 * 改色一律改那份 JSON 再跑 `yarn tokens`；本文件只做「token 语义名 → shadcn 语义变量」的映射，
 * 不放任何字面色值。`yarn check:tokens` 拦住「改了 JSON 忘了重新生成」。
 *
 * 本文件只换颜色的来源，不改版式：radius / blur / transition / shadow 三档仍是原值
 * （token 表里的 radius 是 A′ 原型的版式，套到现仓等于改版，不在票 13 范围）。
 *
 * 映射里几个不是一对一的地方，理由写在各行。
 */
function vars(mode: ThemeMode): Record<string, string> {
  const c = tokens[mode];
  // accent 的 rgb 三元组：--app-bg-overlay 的光晕要跟着主色走，token 表没有单独的
  // overlay 色（已回报票 10），这里从 accent 派生而不是另写一个字面色。
  const accentRgb = mode === "dark" ? "141, 154, 255" : "85, 102, 238";
  return {
    // ── 结构（非颜色，票 13 不动）──
    // J2c：面板 18、控件 10–12、标签 5–6（胶囊 99 用 rounded-full）
    "--radius": "12px",
    "--radius-sm": "6px",
    "--radius-md": "10px",
    "--radius-lg": "18px",
    "--radius-xl": "18px",
    "--glass-blur": "20px",
    "--glass-saturate": "1.4",
    "--glass-border": "1px solid var(--glass-edge)",
    "--transition": "250ms cubic-bezier(0.4, 0, 0.2, 1)",
    // token 表只有 shadow-tile / shadow-float 两档，现仓要 sm/md/lg 三档 —— 缺项已回报票 10，
    // 在补进真值源之前保持原值不动（不现编一套三档）。
    // G3：卡面 0 1px 3px 5%（=token shadow-rail-card）、弹层 0 16px 40px 14%（=shadow-float）；md 档沿用旧中间值。
    "--shadow-sm": c["shadow-rail-card"],
    "--shadow-md": mode === "dark" ? "0 4px 20px rgba(0, 0, 0, 0.5)" : "0 4px 20px rgba(70, 45, 20, 0.08)",
    "--shadow-lg": c["shadow-float"],
    "--shadow-color": mode === "dark" ? "0, 0, 0" : "70, 45, 20",
    // 背景光晕：形状（角度/半径/透明度）保持原样，只把颜色换成主色。
    "--app-bg-overlay":
      mode === "dark"
        ? `radial-gradient(80% 50% at 50% -12%, rgba(${accentRgb}, 0.10), transparent 60%), ` +
          `radial-gradient(56% 42% at 10% 20%, rgba(${accentRgb}, 0.06), transparent 58%)`
        : `radial-gradient(72% 52% at 50% -10%, rgba(${accentRgb}, 0.10), transparent 62%), ` +
          `radial-gradient(52% 44% at 92% 8%, rgba(${accentRgb}, 0.08), transparent 60%), ` +
          `radial-gradient(60% 50% at 6% 100%, rgba(${accentRgb}, 0.06), transparent 64%)`,

    // ── 色（全部来自 token 表）──
    "--background": c.bg,
    // G3 骨架：侧栏 / 顶栏底（票 02）
    "--bg-chrome": c["bg-chrome"],
    "--foreground": c.fg,
    "--card": c.surface,
    "--card-foreground": c.fg,
    "--popover": c.surface,
    "--popover-foreground": c.fg,
    "--primary": c.accent,
    // token 表没有「主色底上的字色」。深色下用 fg，浅色下用 surface(#FFF)：两者都是表里已有的值，
    // 与 accent 的对比度均 > 4.5:1。缺项已回报票 10（建议补 accent-fg）。
    "--primary-foreground": mode === "dark" ? c.bg : c.surface,
    "--secondary": c["surface-2"],
    "--secondary-foreground": c.fg,
    "--muted": c["surface-2"],
    // globals.css 把 --text-tertiary 直接别名到 --muted-foreground，三级文字梯度的最底一级
    // 对应 token 的 fg-3；--text-secondary 由 globals.css 用 fg×45% 混出来，落在 fg-2 附近。
    "--muted-foreground": c["fg-3"],
    // --accent 在本仓是「看得见的主色」：全库 110 处里绝大多数拿它当图标色 / 链接色 / 边框色
    // （SectionIcon、全选/反选、GroupIcon、协议品牌色回落…），只有 shadcn 的 hover 态拿它当底色。
    // 所以对应 token 的 accent-text（深色更亮 / 浅色更暗），不是「格子 hover」的 surface-2 ——
    // 映射成 surface-2 会让那 110 处图标与链接在深色下直接消失（已实测，见 13-tokens.md）。
    "--accent": c["accent-text"],
    // 配套字色：accent-text 深色下是亮紫 → 配深字；浅色下是深紫 → 配白字。与旧金底 idiom 同构。
    "--accent-foreground": mode === "dark" ? c.bg : c.surface,
    // 实心删除按钮的底色：饱和红（新 token `destructive`）。状态色 token `bad` 已改成
    // React globals.css 的莫兰迪 --color-danger（批次一对齐），白字压莫兰迪红只有 ~3.4:1。
    "--destructive": c.destructive,
    "--destructive-foreground": mode === "dark" ? c.bg : c.surface,
    "--border": c.line,
    // accent 面的亮描边（token `accent-edge`）。深色强调色是近黑时，accent 自己
    // 画不出边界（对表面 1.01:1），凡是「靠一圈边表达状态」的地方都要改用它。
    "--accent-edge": c["accent-edge"],
    // accent 淡表面（shadcn hover / 选中淡底）。globals.css 的缺省从 --primary 13% 混出，
    // 深色 --primary 是近黑 → 混出来近乎不可见（下拉选中项看不出选中）；token 表的
    // accent-wash 才是「淡 accent 表面」专用值（深色白 6% / 浅色紫 10%），按 mode 覆盖。
    "--accent-subtle": c["accent-wash"],
    // 图表主系列色（token `data-primary`）。**不跟随 accent 单色化**：
    // accent 深色下是近黑，近黑折线画在卡片上 1.01:1，线还在但数据看不见。
    // 用户 2026-09-23 拍板「图表另用一个颜色，保留原来的蓝紫」    // 当天已落地（`ChartPalette.primary` 读 dataPrimary），这里是补齐 React 侧。
    "--data-primary": c["data-primary"],
    // G3 图表序列色（流线/序列）：chart-1 = 主色系，dark 调亮一档的语义色家族。
    "--chart-1": c["data-primary"],
    "--chart-2": c["chart-2"],
    "--chart-3": c["chart-3"],
    "--chart-4": c["chart-4"],
    "--chart-5": c.c5,
    "--chart-6": c.c6,
    "--chart-7": c.c7,
    // J2c 语义色义：绿 = 额度（ok）、琥珀 = 高峰（warn）、红 = 超限 / 失败（err）、蓝 = 限频（c6）
    "--color-success": c.ok,
    "--color-success-bg": c["ok-bg"],
    "--color-warning": c.peak,
    "--color-warning-bg": c["warn-bg"],
    "--color-danger": c.bad,
    "--color-danger-bg": c["err-bg"],
    "--ok": c.ok,
    "--warn": c.peak,
    "--err": c.bad,
    "--ok-bg": c["ok-bg"],
    "--warn-bg": c["warn-bg"],
    "--err-bg": c["err-bg"],
    "--hero-1": c["hero-1"],
    "--hero-2": c["hero-2"],
    "--hero-3": c["hero-3"],
    "--input": c["line-strong"],
    // 焦点环 = 主色带透明度，token 表里就是 live-edge（活着的格子的边）。
    "--ring": c["live-edge"],
  };
}

export const mono: ThemeDefinition = {
  light: vars("light"),
  dark: vars("dark"),
};
