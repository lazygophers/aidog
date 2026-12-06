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

## Overview

**Creative North Star: "观测台（Observation Deck）"**

AiDog 的界面是一台盯着本机请求流的观测仪器：白底紫（light）/ 石墨夜（dark）两态，饱和紫是唯一的高声部，其余一切是安静的石墨中性色阶。IBM Plex Sans 负责界面语言，IBM Plex Mono 专门承载「机器吐出来的东西」——数值、协议名、密钥、标签，读一眼就知道哪段是数据哪段是人话。路由画布铺 16px 点阵网格，像坐标纸；界面语言 8 种含阿拉伯语 RTL，任何布局都要经得起方向翻转。

组件性格由用户拍板：**触感坚实，敢于按压**。状态反馈必须可感知——hover 底色加深一档并带细影，交互件不允许无状态变化；更强的按压反馈（如轻位移）是允许方向，不是现状。深度基线仍是「平底细影 + 浮层深影」：卡面贴着背景，弹层明确浮在界面之上。

**Key Characteristics:**
- 唯一高声部：饱和紫做主色，两模式同族（light #7A46C9 / dark #8B5CD9），占比克制
- 双字体制度：IBM Plex Sans 界面 / IBM Plex Mono 数据，等宽字体是「数据」的视觉标记
- 石墨中性色阶 + 莫兰迪去饱和语义色，dark 模式语义色整体调亮一档保 4.5:1
- 16px 点阵网格画布（数据流画布），坐标纸气质
- 字号下限 12px，根字号 14px

## Colors

一套冷石墨中性阶，唯一彩色高声部是饱和紫，语义色是莫兰迪去饱和族。深浅两模式共用色相，dark 整体调亮保对比度。

### Primary
- **鸢尾紫 Iris Violet** (#7A46C9 / dark **夜鸢尾** #8B5CD9)：主操作、选中态、焦点环、链接。dark 下的「看得见的紫」另有文字档 **夜鸢尾文字** #A377E8（图标 / 链接 / 强调文字，深底上更亮）。主色淡表面 **iris-wash**（light 紫 10% / dark 紫 14%）：hover 与选中淡底专用，禁止从主色现混——dark 主色近黑，混出来不可见。
- **夜鸢尾文字** (#A377E8)：dark 模式的图标色、链接色、accent 边框。凡「靠一圈边表达状态」的地方用 accent-edge（紫 45% 透明）。

### Secondary
- **图表序列族**：chart-2 #A377E8 / chart-3 #3D74D6·#6E9AE8 / chart-4 #C77E1E·#D9963C。图表主系列色 **不跟随 accent 单色化**（用户拍板 2026-09-23：保留蓝紫）——dark 主色近黑，近黑折线画在卡片上 1.01:1，数据看不见。

### Tertiary
- **莫兰迪语义色**（状态专用，禁当装饰）：成功 #1F9D61 / dark #3E9E6F；高峰警示 #C77E1E / dark #D9963C；危险 #D14B4B / dark #E06A6A（实心删除按钮用 destructive，白字压莫兰迪红对比不足）；信息 #3D74D6 / dark #6E9AE8。各配 10% 透明淡底。

### Neutral
- **石墨纸 graphite-paper** (#F6F7F9 / dark **石墨夜** #16181D)：页面底色。dark 侧栏顶栏同底。
- **纸面 paper** (#FFFFFF / dark #1E2127)：卡片、弹层表面。
- **次表面 graphite-surface-2** (#F1F3F6 / dark #262A32)：次级底、hover 淡底、secondary 按钮。
- **墨色 ink** (#1C2430 / dark #E4E7EC)：正文。二级 #5B6878 / #8E98A6，三级 #6B7686 / #78818E——文字梯度只有三级，别造第四级。
- **线 line** (#E3E7EC / dark #2A2E36)：1px 描边、分隔。强线 #C9D2DD / #3A404C：输入框描边。

### Named Rules
**The One Voice Rule.** 饱和紫是唯一高声部，任何一屏 ≤10% 面积。状态色只许表状态，禁当装饰。
**The Wash Rule.** hover / 选中淡底一律用 accent-wash token，禁止从 --primary 现场混色——dark 下混出近黑不可见（select.tsx 先例）。
**The Dark-Lift Rule.** dark 模式语义色全体调亮一档保 4.5:1；新加颜色必须给两模式各验一次对比度。

## Typography

**Display Font:** IBM Plex Sans（自托管 woff2，回退 Inter → 系统栈 → PingFang SC / Microsoft YaHei）
**Body Font:** 同上（界面与正文同族）
**Label/Mono Font:** IBM Plex Mono（回退 SF Mono → ui-monospace；数值、协议名、密钥、标签专用）

**Character:** 双字体制度是这套系统的识别核心：Sans 说人话，Mono 亮数据。看到等宽字 = 看到机器值，不用读内容就能分辨。

### Hierarchy
- **Display** (600, 22px, -0.025em): 页面主标题。
- **Title** (600, 15px, -0.015em): 卡片标题、区块标题。
- **Tile** (600, 13px): 平台卡 / 瓦片标题。
- **Body** (400, 13px, -0.011em, 根字号 14px / 行高 1.5): 正文与控件文字。
- **Label** (400, 12.5px): 表单标签。
- **Caption** (400, 12px): 辅助说明，**全系统字号下限 12px**。
- **Micro** (500, 11px, +0.06em, 大写): 徽标、极小标签（配合 4px 圆角）。
- **Num-XL / MD** (Mono, 28px/600 与 13.5px/400, -0.02~-0.03em): 余额、用量等大数字与行内数值——数字一律等宽。

### Named Rules
**The Mono-Is-Data Rule.** 数值、协议名、密钥、模型名一律 IBM Plex Mono；正文叙述禁用等宽。
**The 12px Floor Rule.** 任何新文字不得低于 12px，micro 档只给大写徽标用。

## Layout

侧栏导航（rail）200px，收起态 56px；外壳内边距 12px、壳间距 12px；页面横向留白 32px、纵向 24px；内容最大宽 1180px。内容区是 12 列网格、列距 10px；瓦片（平台卡等）内边距 16px 横 / 14px 纵，行高 9 单位。940px 以下算窄断点。间距只用 token 表 7 档（4 / 6 / 8 / 10 / 14 / 18 / 24），页面禁出现档外数值。8 语言含阿拉伯语 RTL，布局必须方向中性（逻辑属性优先，禁写死 left/right）。

## Elevation & Depth

平底细影为基线，浮层深影为结构性信号：卡面只有一层细影（0 1px 3px 5%——light 墨色 / dark 纯黑），中档 0 4px 20px 6% 补中间态，弹层 / 下拉 / 菜单用浮层深影（0 16px 40px，-12~-14px 收底）。「浮起来」=「在界面之上」，影子不表达装饰只表达层级。活动（live）节点另有紫色光晕 0 0 18px -6px 紫 55%——光晕是「活着」的状态标记，禁当通用 hover 效果。

### Shadow Vocabulary
- **rail-card** (`0 1px 3px rgba(28,36,48,.05)` / dark `rgba(0,0,0,.4)`): 卡片、瓦片默认。
- **mid** (`0 4px 20px rgba(28,36,48,.06)` / dark `rgba(0,0,0,.5)`): 中间态（token 表缺此档，沿用原值）。
- **float** (`0 16px 40px -14px rgba(28,36,48,.14)` / dark `-12px rgba(0,0,0,.55)`): Dialog、Popover、DropdownMenu。
- **live-halo** (`0 0 18px -6px rgba(139,92,217,.55)`): 活动节点光晕，仅 dark。

## Shapes

圆角语义：徽标 4px < 按钮 7px < 基准（输入框 / 小控件）8px < 卡片 10px < 大容器 16px < 特大 24px < 药丸 999px。层级越高圆角越大，控件永远比它所在的容器更「方」。描边统一 1px 实线；路由画布等数据流画布铺 16px 点阵网格背景（`radial-gradient(circle, var(--border) 1px, transparent 1px)`），节点是 12px 圆角小卡。背景光晕：主色径向渐变从页面顶部洒下（形状固定，颜色跟主色 token 走）。

## Components

组件底座是 shadcn + Radix，全部挂在主题变量上；改样式先改 `design/tokens/tokens.json` 再 `yarn tokens` 重新生成，禁手改生成物。

### Buttons
- **Shape:** 圆角 7px；高度三档 36px（默认）/ 32px（sm）/ 40px（lg），图标钮 36×36。
- **Primary:** 鸢尾紫实底 + 白字（dark 用近白 fg），细影；hover 底色加深一档（90% 透明度）。
- **Ghost / Outline:** 透明底或纸面底 + 1px 强线；hover 一律落 accent-wash 淡底（禁 bg-accent 惯用法——本仓 --accent 是文字紫）。
- **Destructive:** 莫兰迪危险红实底；注意浅色下白字对比只有 ~3.4:1，属用户拍板保留。
- **性格（用户拍板）：触感坚实**——状态反馈必须可感知：hover 有底色变化 + 细影；更强的按压反馈（如轻位移）是允许方向，不是现状。

### Cards / Containers
- **Corner Style:** 10px。
- **Background:** paper（#FFFFFF / #1E2127）。
- **Shadow Strategy:** rail-card 细影，见 Elevation。
- **Border:** 1px line；强调状态的容器改用 accent-edge。
- **Internal Padding:** 16px 横 / 14px 纵。

### Inputs / Fields
- **Style:** 纸面底 + 强线（#C9D2DD / #3A404C）1px 描边，圆角 8px。
- **Focus:** 焦点环 = live-edge（主色 45%/35% 透明），`ring-1 ring-ring`。
- **Error / Disabled:** 错误落莫兰迪危险红；disabled 透明度 50% + 禁指针。

### Navigation
- **Style:** 左侧 rail 200px（收起 56px），底色与页面同底（dark 同 #16181D），1px line 分隔；激活项 accent-wash 淡底 + accent 文字；hover 落 accent-wash。徽标（Code / 高峰等）用 4px 圆角 micro 字。
- **RTL:** ar-SA 下整体镜像，rail 落右侧。

### 状态灯 / 数值瓦片（signature）
观测台的核心签名件：等宽大数字 + 莫兰迪状态色小灯（余额分档绿橙红）+ peak 时段橙标。数值瓦片的数字必须是 Mono 档（num-xl / num-md），状态只用语义色 token，禁现调色。

## Do's and Don'ts

### Do:
- **Do** 改色先改 `design/tokens/tokens.json` 跑 `yarn tokens`，组件样式挂在主题变量上。
- **Do** hover / 选中淡底用 `--accent-subtle`（accent-wash）；浓 accent 底必须配对 `text-accent-foreground`。
- **Do** 每个新颜色深浅两模式各验一次对比度（dark 语义色调亮一档保 4.5:1）。
- **Do** 数字、协议名、密钥、模型名用 IBM Plex Mono；间距只用 7 档 token 值。
- **Do** 弹窗居中 + `createPortal(document.body)`，祖先有 transform / backdrop-filter 时 position:fixed 会退化。

### Don't:
- **Don't** 用 `bg-accent` 当 hover 淡底（本仓 --accent 是文字紫，dark 下出近白块）；淡底一律 accent-subtle。
- **Don't** 让图表跟随主色单色化——图表主系列保留蓝紫（用户拍板）。
- **Don't** 在 `globals.css` 裸写（unlayered）`position`；Tailwind 的 fixed / absolute 工具类在 layer 里会被压过，弹窗会脱位。
- **Don't** 硬编码界面中文字面量（门禁 `check:no-cjk-literal` 强制走 i18n），布局禁写死 left/right（RTL）。
- **Don't** 字号低于 12px、间距用档外数值、新增 side 抽屉（编辑流程用独立全页，浮层只用居中 Dialog）。
