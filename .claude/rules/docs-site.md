# docs 站与多语言 README：图片路径、断链检查、译本对齐

## rspress 图片必须放 docs/docs/public/

rspress 静态资源根是 `docs/docs/public/`，md 里 `/xxx.png` 引用解析到它。图片放 `docs/public/` 会导致 `yarn check:docs` 的 rspress build 报 `Dead image`。README 与 docs 两用时各放一份：仓库根 `screenshots/`（README 相对路径引用）和 `docs/docs/public/`（docs 页 `/` 引用）；`scripts/check-docs-drift.mjs` 的 imgDirs 盘点 assets、screenshots 和 docs/docs/public。

## 交付检查

改 docs 或任一 README 后跑：

1. `yarn check:docs`（gen-command-docs --check、docs workspace eslint / biome / rspress build；检查 Dead image 和图片断链）；
2. `yarn check:docs-drift`；
3. 相对路径断链用脚本核（参照 `.tmp/docs-final-commit/zh-link-check.mjs`：walk 目录 → 正则提取 `](相对路径)` → `fs.existsSync` 逐条核；站内 `/` 开头路由链接与 http 外链跳过）。README 图片相对路径在 8 语言目录各解析一次，逐语言核对——zh 链接对不代表译本对。
4. 页面结构两项：标题不跳级（h1 后直接 h3 属缺陷，先例 2026-12-10 流向图 h3→h2）；站内跨语言链接保持当前 locale——英文页里指向中文页默认路径的链接要先经 locale 切换路由（实现见 `docs/rspress.config.ts::route.localeRedirect`，交互测试断言「首次访问英文页点站内链接仍在英文版」）。

## 多语言译本对齐

README/docs 译本以中文版为结构真值源：en docs 站目录与路由结构镜像 zh（整体重写为镜像结构，不保留 Rspress 模板旧目录）。批量产出译本后做一次「标题骨架比对」：提取各语言 `^#{1,3} ` 标题序列与中文版逐条对照——标题文字可译，顺序、层级、条数不可漂移；章节内容差异（版本/平台特有段）在译本内显式声明，不静默删段。机翻 agent 漏段 / 乱序靠这一步拦。

## 截图脚本 scripts/screenshots 要跟路由与新命令同步

先例（2026-12-09 T10）：界面改版后 `scripts/screenshots/shoot.mjs` 还走旧路由、`mocks.mjs` 缺新接线命令的假数据，38 张 docs-drift 截图是旧界面；收尾才把脚本改走 `/ui/<nav id>` 路由并补 `extraMocks`。

- 改导航、路由或新增前端调用的 RPC 命令的批次，同批检查 `.tmp/screenshots-redo/unmatched.log`（未匹配命令清单）是否为空，补 `mocks.mjs`；不留到收尾。
- 环境变量 `SHOOT_LOCALE` / `SHOOT_OUT` 可截 RTL 与指定目录；`yarn check:docs-drift` 为 EXIT=0 才算截图与界面一致。
- 前置与用法真值在 `scripts/screenshots/README.md`：跑 `shoot.mjs` 前先起 `yarn dev`（vite 端口 1420）等就绪，脚本自身不起 server。
- docs-drift 按 git 提交时间比对截图与 src：重拍的截图先 commit 门禁才归零，提交前红不等于真漂移；像素未变的 PNG 重拍字节相同、git 无新提交、提交时间不动，用 `sips -s format png <文件> --out <文件>` 重编码刷新字节再提交（先例：2026-12-09 首页 UI 改版轮同坑重犯 4 次）。
