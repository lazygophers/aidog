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

# Design System: AiDog · J2c 暖白仪表台

## Overview

**Creative North Star: "观测台（Observation Deck）"**

AiDog 的界面用于监控本地 AI 网关和编辑路由配置。浅色使用暖白页面底和白色数据面板。深色使用暖黑页面底和分层面板。细线划分内容，品牌蓝紫标识操作与选中项。

读数和状态是信息层级的重点。数字使用等宽字形对齐。状态以文字或图标配合语义色表达。紧凑列表用统一间距区分组内内容和独立区块。

**Key Characteristics:**
- 暖白 / 暖黑双色模式，色值全部来自 `design/tokens/tokens.json`（单一真值源，`yarn tokens` 生成）
- 细线分区：1px 半透明暖棕/暖白线，禁用重色块分区
- 数字即界面：等宽 tabular-nums，28/18.5/13.5/12.5 四档读数
- 状态色只表状态（绿=额度、琥珀=高峰、红=超限、蓝=限频），不当装饰
- 品牌紫 ≤ 一屏 10% 面积，淡底一律 accent-wash

## Colors

暖纸底上的墨色文字与蓝紫 brand；语义色莫兰迪化，深色模式使用独立的语义色，正文大小的文字对比度目标为 4.5:1。

### Primary
- **品牌蓝紫 brand**（light #4A58DC / dark #A5AFFF）：选中态、主按钮、焦点环、活着状态的边。两模式各对底 ≥4.5:1。
- **品牌淡底 brand-wash**（light rgba(85,102,238,.10) / dark rgba(141,154,255,.14)）：hover / 选中淡底专用（`--accent-subtle`）。

### Secondary
- **图表主色 data-primary**（light #5566EE / dark #8D9AFF）：图表序列 1。独立于品牌色。

### Tertiary
- **成功绿 ok**（light #117A5A / dark #4CD6A4）：额度、成功、余额健康。
- **高峰琥珀 peak**（light #9A6200 / dark #F5C453）：高峰时段、警告、倍率。
- **危险红 bad**（light #C7383F / dark #FF7C84）：失败、超限、删除（destructive 实心底同值）。
- **限频蓝 chart-blue**（#3D97E0 / #6CBCFF）：限频读数与图表序列 6。
- **状态淡底** ok-bg / warn-bg / err-bg：各语义色 10–16% 透明度淡底，用于徽章与告警条。

### Neutral
- **暖纸 warm-paper**（#F6F1EA / night #121014）：页面底。
- **暖铬 warm-chrome**（#FFFDFA / night #18151A）：侧栏、顶栏底。
- **面板 panel**（#FFFFFF / night #1B181D）：数据卡面。
- **次表面 panel-2**（#FBF8F4 / night #221F25）：次表面、hover 底。
- **墨色三级** ink #2B2420 / ink-2 #665B52 / ink-3 #776C62（night 为 #F3ECE6 / #B9AEA6 / #968B84）：主文字、辅助文字、标签刻度。
- **细线 line**（light rgba(70,45,20,.09) / night rgba(255,235,220,.08)）：分区线；line-strong（.15/.16）给输入框边。

### Named Rules
**The One Voice Rule.** 饱和 brand 是唯一高声部，任何一屏 ≤10% 面积。状态色只许表状态，禁当装饰。
**The Wash Rule.** 悬停和选中的淡底使用 `--accent-subtle`，由主题映射到 `accent-wash`。
**The Dark-Lift Rule.** 新增语义文字在浅色和深色的实际背景上分别检查对比度，正文大小的文字目标为 4.5:1。

## Typography

**Display Font:** Bricolage Grotesque Variable（回落 Geist Variable → 系统字体；仅标题 h1–h3）
**Body Font:** Geist Variable（回落 -apple-system → PingFang SC / Microsoft YaHei，中文不打包）
**Data Font:** Geist Mono Variable（回落 ui-monospace / SF Mono）

**Character:** 人文标题 + 中性正文 + 冷等宽数据的三声部。全站 `font-variant-numeric: tabular-nums`，数字永远对齐。三族经 @fontsource-variable 随应用打包，离线可用。

### Hierarchy
- **Display**（600, 22px, -0.025em, Bricolage）：页面大标题。
- **Title**（600, 15px, -0.015em）：卡片标题、区块头。
- **Tile**（600, 13px）：tile 标题、表头。
- **Body**（400, 13px, -0.011em）：正文、列表行。全局基准 font-size 14px，组件内以 13px 密排。
- **Label**（400, 12.5px）/ **Caption**（400, 12px）：表单标签、辅助说明。
- **Micro**（500, 11px, 0.06em, 大写）：大写徽标专用档。
- **数据读数**（Geist Mono）：num-xl 28/600、num-lg 18.5/600、num-md 13.5/400、num-sm 12.5/400，tracking -0.03/-0.02em。

### Named Rules
**The Mono-Is-Data Rule.** 数值、协议名、密钥、模型名一律 Geist Mono；正文叙述禁用等宽。
**The 12px Floor Rule.** 任何新文字不得低于 12px，micro（11px）档只给大写徽标用。

## Layout

左侧固定 rail（200px，可折叠 56px）+ 内容区；内容最大宽 1180px，页面内边距 32/24。12 列栅格 gap 10px；tile 内边距 16/14。托盘浮层宽 328px。间距只有 7 档（4/6/10/14/18/24，外加高频 gap 8），页面禁档外数值。

响应式双轨：容器查询（`container-type: inline-size`）+ 媒体查询。窄断点 940px；平台编辑页栅格 1100/900/640 逐级收窄；平台列表行在容器窄时折成两行。按分组和按平台分别在 1039px 和 1179px 切换。容器 ≤600px 时折成三行。RTL（ar-SA）用 logical properties，禁写死 left/right。

## Elevation & Depth

平面为主 + 暖色调微阴影。阴影永远带暖棕偏光（rgba(70,45,20,…)），dark 换纯黑；深度主要由细线和表面色差（panel vs panel-2）表达，不靠阴影堆叠。

### Shadow Vocabulary
- **tile**（`0 1px 2px rgba(70,45,20,.06)`，dark none）：卡面默认，几乎不可察觉。
- **mid**（`0 4px 20px rgba(70,45,20,.08)`，dark `0 4px 20px rgba(0,0,0,.5)`）：悬浮卡、下拉。
- **float**（`0 16px 34px -16px rgba(70,45,20,.20)`，dark `0 18px 36px -16px rgba(0,0,0,.65)`）：弹层、Dialog。
- **live-halo**（dark `0 0 18px -6px rgba(141,154,255,.55)`，light none）：状态点光晕，dark 专属。

### Named Rules
**The Flat-By-Default Rule.** 表面静态时几乎无阴影；深度靠细线与表面色差，阴影只作状态响应（弹层、悬浮）。

## Shapes

三档圆角 + 胶囊：面板 18px、控件 10–12px、标签/小徽标 5–6px、胶囊 99px（`rounded-full`）。分区线一律 1px 半透明细线；输入框用 line-strong 边、透明底。强调描边 accent-edge 只给选中/活着状态。禁新增 side 抽屉；编辑类主流程用独立全页，浮层只用居中 Dialog（createPortal 到 body）。

## Components

### Buttons
- **Shape:** 10px 圆角（lg 档 12px），高 36 / 32 / 40px（default / sm / lg）。
- **Primary:** brand 实底，浅色配白字、深色配底色字（#FFFFFF / #121014），hover 90% 透明度。
- **Outline / Ghost:** 描边按钮用页面底色和输入框边线，幽灵按钮用透明底。悬停使用品牌淡底。
- **Destructive:** 使用 `--destructive` 和配套的 `--destructive-foreground`。
- **Focus:** 2px ring，色 live-edge（=brand）。

### Chips / 徽章
- 胶囊 99px；状态徽章用语义淡底（ok-bg / warn-bg / err-bg）+ 同系文字色；计数徽章可走 micro 大写档。

### Cards / Containers
- **Corner:** 18px；**Background:** panel（白 / 暖黑面板）；**Border:** 1px line 细线；**Shadow:** tile 档几乎不可见；**Padding:** 16/14。
- 卡内禁再嵌卡（nested cards 禁）。

### Inputs / Fields
- 10px 圆角、透明底、line-strong 边、高 36px；focus 2px brand ring；错误态红边 + `role="alert"` 文案。

### Navigation
- 左侧 rail：bg-chrome 底，item hover / 选中用 accent-subtle，选中文字转 brand 加重；可折叠到 56px 图标态。
- 平台编辑页左右主从：左菜单每项独立切换右侧视图（非滚动锚定），菜单项右侧带计数徽章。

### 状态点（Signature）
- 8px 圆点 + 语义色；活着状态 3s 呼吸环（live-ring / live-halo），dark 加光晕。

## Do's and Don'ts

### Do:
- **Do** 改色先改 `design/tokens/tokens.json` 跑 `yarn tokens`，组件样式挂在主题变量上（`yarn check:tokens` 拦截忘生成）。
- **Do** hover / 选中淡底用 `--accent-subtle`（accent-wash）；浓 accent 底必须配对 `text-accent-foreground`。
- **Do** 数值、协议名、模型名用 Geist Mono + tabular-nums。
- **Do** 弹层 `createPortal(document.body)` 居中 Dialog；编辑主流程独立全页。
- **Do** 新文字 ≥12px、间距只用 7 档、新色两模式各验对比度。

### Don't:
- **Don't** 用 `bg-accent` 当 hover 淡底（本仓 `--accent` 是文字紫，dark 下出近白块）；淡底一律 accent-subtle。
- **Don't** 让图表跟随主色单色化——图表主系列保留 data-primary 蓝紫（用户拍板）。
- **Don't** 在 `globals.css` 裸写（unlayered）`position`；Tailwind 的 fixed / absolute 工具类在 layer 里会被压过，弹窗会脱位。
- **Don't** 硬编码界面中文字面量（门禁 `check:no-cjk-literal` 强制走 i18n），布局禁写死 left/right（RTL）。
- **Don't** 字号低于 12px、间距用档外数值、新增 side 抽屉、卡内嵌卡。
