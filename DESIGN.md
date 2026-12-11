---
name: AiDog
description: 本地 AI 网关的仪器化桌面界面 —— J2c 暖白 + 细线分区 + Geist / Bricolage（暖黑夜色）
colors:
  warm-paper: "#F6F1EA"
  warm-chrome: "#FFFDFA"
  panel: "#FFFFFF"
  panel-2: "#FBF8F4"
  night-bg: "#121014"
  night-chrome: "#18151A"
  night-panel: "#1B181D"
  night-panel-2: "#221F25"
  ink: "#2B2420"
  ink-2: "#665B52"
  ink-3: "#776C62"
  night-ink: "#F3ECE6"
  night-ink-2: "#B9AEA6"
  night-ink-3: "#968B84"
  line: "rgba(70,45,20,.09)"
  line-strong: "rgba(70,45,20,.15)"
  night-line: "rgba(255,235,220,.08)"
  night-line-strong: "rgba(255,235,220,.16)"
  brand: "#4A58DC"
  brand-night: "#A5AFFF"
  brand-wash: "rgba(85,102,238,.10)"
  brand-wash-night: "rgba(141,154,255,.14)"
  data-primary: "#5566EE"
  data-primary-night: "#8D9AFF"
  ok: "#117A5A"
  ok-night: "#4CD6A4"
  peak: "#9A6200"
  peak-night: "#F5C453"
  bad: "#C7383F"
  bad-night: "#FF7C84"
  chart-teal: "#16A99A"
  chart-orange: "#EE8460"
  chart-gold: "#DDA21C"
  chart-pink: "#DB5A8B"
  chart-blue: "#3D97E0"
  chart-violet: "#8D6AE6"
typography:
  display:
    fontFamily: "Bricolage Grotesque Variable, Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "22px"
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: "-0.025em"
  title:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "15px"
    fontWeight: 600
    letterSpacing: "-0.015em"
  tile:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "13px"
    fontWeight: 600
  body:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    letterSpacing: "-0.011em"
  label:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "12.5px"
    fontWeight: 400
  caption:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "12px"
    fontWeight: 400
  micro:
    fontFamily: "Geist Variable, -apple-system, PingFang SC, sans-serif"
    fontSize: "11px"
    fontWeight: 500
    letterSpacing: "0.06em"
  num-xl:
    fontFamily: "Geist Mono Variable, ui-monospace, SF Mono, monospace"
    fontSize: "28px"
    fontWeight: 600
    letterSpacing: "-0.03em"
  num-lg:
    fontFamily: "Geist Mono Variable, ui-monospace, SF Mono, monospace"
    fontSize: "18.5px"
    fontWeight: 600
    letterSpacing: "-0.03em"
  num-md:
    fontFamily: "Geist Mono Variable, ui-monospace, SF Mono, monospace"
    fontSize: "13.5px"
    fontWeight: 400
    letterSpacing: "-0.02em"
  num-sm:
    fontFamily: "Geist Mono Variable, ui-monospace, SF Mono, monospace"
    fontSize: "12.5px"
    fontWeight: 400
    letterSpacing: "-0.02em"
rounded:
  chip: "6px"
  control: "10px"
  panel: "18px"
  pill: "99px"
spacing:
  xs: "4px"
  sm: "6px"
  "8": "8px"
  md: "10px"
  lg: "14px"
  xl: "18px"
  "2xl": "24px"
components:
  button-primary:
    backgroundColor: "{colors.brand}"
    textColor: "{colors.panel}"
    rounded: "{rounded.control}"
    padding: "8px 16px"
    height: "36px"
  button-primary-hover:
    backgroundColor: "rgba(74,88,220,.9)"
  button-outline:
    backgroundColor: "{colors.warm-paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 16px"
    height: "36px"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
    padding: "8px 16px"
    height: "36px"
  card:
    backgroundColor: "{colors.panel}"
    textColor: "{colors.ink}"
    rounded: "{rounded.panel}"
  input:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.control}"
  chip:
    backgroundColor: "{colors.brand-wash}"
    textColor: "{colors.brand}"
    rounded: "{rounded.pill}"
---

<!-- impeccable:design-map -->
Name: AiDog
Colors: primary: brand #4A58DC; secondary: data-primary #5566EE; tertiary: ok #117A5A; neutral: warm-paper #F6F1EA; primary: brand-night #A5AFFF
Fonts: Bricolage Grotesque (display)；Geist (title, tile, body, label, micro)；Geist Mono (num-xl, num-md)
Spacing: xs 4px, sm 6px, 8px, md 10px, lg 14px, xl 18px, 2xl 24px
Radius: chip 6px (--radius-sm), control 10px (--radius-md), card 12px (--radius), panel 18px (--radius-lg), pill 99px (--radius-pill)；1–4px 只给细条与图例色块
Motion: --ease cubic-bezier(0.4,0,0.2,1) 状态过渡；--ease-enter cubic-bezier(.2,.7,.2,1) 入场与进度条填充
North Star: "观测台（Observation Deck）"
Rules:
- The One Voice Rule. 饱和 brand 是唯一高声部，任何一屏 ≤10% 面积。状态色只许表状态，禁当装饰。
- The Wash Rule. 悬停和选中的淡底使用 `--accent-subtle`。
- The Dark-Lift Rule. 新增语义文字分别检查浅色与深色对比度。
- The Mono-Is-Data Rule. 数值、协议名、密钥、模型名一律 Geist Mono；正文叙述禁用等宽。
- The 12px Floor Rule. 任何新文字不得低于 12px，micro（11px）档只给大写徽标用。
- The Flat-By-Default Rule. 表面静态几乎无阴影；深度靠细线与表面色差，阴影只作状态响应。
Elevation:
- tile: 0 1px 2px rgba(70,45,20,.06)（dark none）
- mid: 0 4px 20px rgba(70,45,20,.08)（dark 纯黑）
- float: 0 16px 34px -16px rgba(70,45,20,.20)（dark 纯黑）
- live-halo: 0 0 18px -6px rgba(141,154,255,.55)（dark 专属）
Don't:
- Don't 用 `bg-accent` 当 hover 淡底（本仓 --accent 是文字紫，dark 下出近白块）；淡底一律 accent-subtle。
- Don't 让图表跟随主色单色化——图表主系列保留 data-primary 蓝紫（用户拍板）。
- Don't 在 `globals.css` 裸写（unlayered）`position`；Tailwind 的 fixed / absolute 工具类在 layer 里会被压过，弹窗会脱位。
- Don't 硬编码界面中文字面量（门禁 `check:no-cjk-literal` 强制走 i18n），布局禁写死 left/right（RTL）。
- Don't 字号低于 12px、间距用档外数值、新增 side 抽屉、卡内嵌卡。
Do:
- Do 改色先改 `design/tokens/tokens.json` 跑 `yarn tokens`，组件样式挂在主题变量上。
- Do hover / 选中淡底用 `--accent-subtle`（accent-wash）；浓 accent 底必须配对 `text-accent-foreground`。
- Do 弹层 `createPortal(document.body)` 居中 Dialog；编辑主流程独立全页。
Map: design/tokens/tokens.json
Full: .impeccable/design-full.md (read a section when you need its detail)
