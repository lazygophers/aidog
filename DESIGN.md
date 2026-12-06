---
name: AiDog
description: 观测台 G3 —— 本地 AI 网关的仪器化桌面界面（白底紫 / 石墨夜）
colors:
  iris-violet: "#7A46C9"
  night-iris: "#8B5CD9"
  night-iris-text: "#A377E8"
  iris-wash: "rgba(122,70,201,.10)"
  iris-edge: "#7A46C9"
  graphite-paper: "#F6F7F9"
  graphite-chrome: "#FAFBFC"
  paper: "#FFFFFF"
  graphite-surface-2: "#F1F3F6"
  night-bg: "#16181D"
  night-surface: "#1E2127"
  night-surface-2: "#262A32"
  ink: "#1C2430"
  night-ink: "#E4E7EC"
  ink-2: "#5B6878"
  ink-3: "#6B7686"
  night-ink-2: "#8E98A6"
  night-ink-3: "#78818E"
  line: "#E3E7EC"
  night-line: "#2A2E36"
  line-strong: "#C9D2DD"
  night-line-strong: "#3A404C"
  morandi-ok: "#1F9D61"
  morandi-ok-night: "#3E9E6F"
  morandi-peak: "#C77E1E"
  morandi-peak-night: "#D9963C"
  morandi-danger: "#D14B4B"
  morandi-danger-night: "#E06A6A"
  morandi-info: "#3D74D6"
  morandi-info-night: "#6E9AE8"
  chart-secondary: "#A377E8"
typography:
  display:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "22px"
    fontWeight: 600
    lineHeight: 1.3
    letterSpacing: "-0.025em"
  title:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "15px"
    fontWeight: 600
    letterSpacing: "-0.015em"
  tile:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "13px"
    fontWeight: 600
  body:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "13px"
    fontWeight: 400
    letterSpacing: "-0.011em"
  label:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "12.5px"
    fontWeight: 400
  micro:
    fontFamily: "IBM Plex Sans, Inter, -apple-system, PingFang SC, sans-serif"
    fontSize: "11px"
    fontWeight: 500
    letterSpacing: "0.06em"
  num-xl:
    fontFamily: "IBM Plex Mono, SF Mono, ui-monospace, monospace"
    fontSize: "28px"
    fontWeight: 600
    letterSpacing: "-0.03em"
  num-md:
    fontFamily: "IBM Plex Mono, SF Mono, ui-monospace, monospace"
    fontSize: "13.5px"
    fontWeight: 400
    letterSpacing: "-0.02em"
rounded:
  badge: "4px"
  button: "7px"
  base: "8px"
  card: "10px"
  lg: "16px"
  xl: "24px"
  pill: "999px"
spacing:
  xs: "4px"
  sm: "6px"
  md: "8px"
  lg: "10px"
  xl: "14px"
  "2xl": "18px"
  "3xl": "24px"
components:
  button-primary:
    backgroundColor: "{colors.iris-violet}"
    textColor: "{colors.paper}"
    rounded: "{rounded.button}"
    padding: "8px 16px"
    height: "36px"
  button-outline:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.button}"
    padding: "8px 16px"
    height: "36px"
  button-ghost:
    backgroundColor: "transparent"
    textColor: "{colors.ink}"
    rounded: "{rounded.button}"
    padding: "8px 16px"
    height: "36px"
  card:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.card}"
  input:
    backgroundColor: "{colors.paper}"
    textColor: "{colors.ink}"
    rounded: "{rounded.base}"
---

# Design System: AiDog · 观测台 G3

<!-- impeccable:design-map -->
Name: AiDog
Colors: primary: iris-violet #7A46C9; secondary: chart-secondary #A377E8; tertiary: morandi-ok #1F9D61; neutral: graphite-paper #F6F7F9; primary: night-iris #8B5CD9; primary: night-iris-text #A377E8 (+13 more in the sidecar)
Fonts: IBM Plex Sans (display, title, tile, body, label, micro); IBM Plex Mono (num-xl, num-md)
Spacing: xs 4px, sm 6px, md 8px, lg 10px, xl 14px, 2xl 18px, 3xl 24px
Radius: badge 4px, button 7px, base 8px, card 10px, lg 16px, xl 24px, pill 999px
North Star: "观测台（Observation Deck）"
Rules:
- The One Voice Rule. 饱和紫是唯一高声部，任何一屏 ≤10% 面积。状态色只许表状态，禁当装饰。
- The Wash Rule. hover / 选中淡底一律用 accent-wash token，禁止从 --primary 现场混色——dark 下混出近黑不可见（select.tsx 先例）。
- The Dark-Lift Rule. dark 模式语义色全体调亮一档保 4.5:1；新加颜色必须给两模式各验一次对比度。
- The Mono-Is-Data Rule. 数值、协议名、密钥、模型名一律 IBM Plex Mono；正文叙述禁用等宽。
- The 12px Floor Rule. 任何新文字不得低于 12px，micro 档只给大写徽标用。
Elevation:
- rail-card: 0 1px 3px rgba(28,36,48,.05)
- mid: 0 4px 20px rgba(28,36,48,.06)
- float: 0 16px 40px -14px rgba(28,36,48,.14)
- live-halo: 0 0 18px -6px rgba(139,92,217,.55)
Don't:
- Don't 用 `bg-accent` 当 hover 淡底（本仓 --accent 是文字紫，dark 下出近白块）；淡底一律 accent-subtle。
- Don't 让图表跟随主色单色化——图表主系列保留蓝紫（用户拍板）。
- Don't 在 `globals.css` 裸写（unlayered）`position`；Tailwind 的 fixed / absolute 工具类在 layer 里会被压过，弹窗会脱位。
- Don't 硬编码界面中文字面量（门禁 `check:no-cjk-literal` 强制走 i18n），布局禁写死 left/right（RTL）。
- Don't 字号低于 12px、间距用档外数值、新增 side 抽屉（编辑流程用独立全页，浮层只用居中 Dialog）。
Do:
- Do 改色先改 `design/tokens/tokens.json` 跑 `yarn tokens`，组件样式挂在主题变量上。
- Do hover / 选中淡底用 `--accent-subtle`（accent-wash）；浓 accent 底必须配对 `text-accent-foreground`。
- (+3 more)
Map: design/tokens/tokens.json
Full: .impeccable/design-full.md (read a section when you need its detail)
