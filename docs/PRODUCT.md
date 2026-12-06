# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

AiDog 的使用者与潜在用户：安装 AiDog、配置第一个平台和分组、验证第一个请求时查阅；使用中查功能说明（客户端接入、日志保留、内核模式）。第二受众：为 AiDog 贡献代码的开发者，按文档对齐行为。

## Product Purpose

AiDog 的官方文档站：把「从下载到第一个请求成功」的路径讲清，并为各功能（平台管理、分组路由、日志与统计、内核模式、客户端接入）提供可核查的说明。成功的标准：用户不靠提问就能完成安装、首次配置和首个请求验证。

## Positioning

官方一手文档：与产品行为同步、以中文版为结构真值镜像到 8 种语言。第三方教程无法保证与版本同步和 8 语言对齐。

## Operating Context

- Rspress 静态站，部署于 https://lazygophers.github.io/aidog/ ，README 与应用内链接指向它。
- 中文版是结构与内容真值源；en 等译本目录与路由结构镜像 zh，标题文字可译，顺序、层级、条数不可漂移。
- 站点截图等静态资源放 `docs/docs/public/`，README 两用图片同时落仓库 `screenshots/`。

## Capabilities and Constraints

- 语言：8 种（zh-Hans / en-US / ar-SA / fr-FR / de-DE / ru-RU / ja-JP / es-ES），缺译按「缺哪语言 × 哪页」盘点，不静默删段。
- 交付门禁：改文档或任一 README 后跑 `yarn check:docs`（含构建期死链图片检查）与 `yarn check:docs-drift`；相对路径断链逐语言核对。
- 章节内容差异（版本 / 平台特有段）在译本内显式声明，不静默删段。

## Evidence on Hand

- 站点现有页面：getting-started（installation / first-config / first-request）与功能说明页；截图素材在 `screenshots/` 与 `docs/docs/public/`。
- 不存在用户证言、案例、基准数据；文档禁止杜撰此类内容。

## Product Principles

1. 中文版是结构真值：任何结构调整先改 zh，译本跟进，不各自漂移。
2. 与产品行为同步优先于文采：文档描述以代码行为为准，写不清的先核实再写。
3. 图片与链接必须可达：死链、死图是门禁级错误，不是小瑕疵。

## Accessibility & Inclusion

8 语言镜像含阿拉伯语 RTL 站点排版。
