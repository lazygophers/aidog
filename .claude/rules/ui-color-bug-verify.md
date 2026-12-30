# 在浏览器验证配色和菜单问题

## 配色验证

1. 两次读代码得到的配色推断相互矛盾时，改用浏览器测量。`yarn dev` 启动 Vite，用 Playwright `chromium.launch({ channel: "chrome" })` 打开页面。分别触发选中和键盘高亮，读取 `getComputedStyle(el).backgroundColor` 和 `color`，深色和浅色各一次。
2. Playwright 截图或渲染验证均使用系统 Chrome，包括 huashu-design 的 `design_lint`。无法运行时标「做了没验证」。报告写实际测得的值。配色变量含义见 `AGENTS.md` 的 `--accent` 条目。
3. 采信执行者提交的无遮挡、无重叠或动画正常结论前，自己渲染并检查元素位置。减少动效模式同样用真实组件和位置断言确认，先让相交断言复现失败。
4. 验证 macOS 桌面窗口行为时，用 Playwright WebKit 并单独记录真实桌面应用验收。用 `channel: "webkit"` 启动。需要补安装时，从 `node_modules/playwright-core/browsers.json` 读取修订号，下载 `https://registry.npmmirror.com/-/binary/playwright/builds/webkit/<rev>/webkit-mac-15-arm64.zip`，解压到 `~/Library/Caches/ms-playwright/webkit-<rev>/` 并写空文件 `INSTALLATION_COMPLETE`。无界面启动浏览器并读到用户代理字符串即验证安装成功。

## 菜单点击无反应

先在真实渲染中复现，再对照同步切换和延后切换，记录页面响应情况及调用栈。Radix 菜单关闭时同步卸载触发器可让主线程停在 React 被动副作用处理中。延后切换见 `src/pages/Groups/GroupListItem.tsx::GroupListItem`。

## 排查同类配色

发现一处 `accent` 用错时，同一会话检查整个前端：`grep -r 'bg-accent\|var(--accent)' src/`。有意使用实色背景时保留 `text-accent-foreground` 配对。悬停、聚焦或选中需要淡底时用 `bg-accent-subtle` 或 `--accent-subtle`。当前无调用者的组件也修，避免后续复用时重现。应用中无法触发的路径，在提交回报和最终验收中列「未覆盖路径 N 条」。

## Vite 无桌面进程时渲染组件

1. 组件因桌面调用未返回数据而无法渲染时，启动 Vite（1420），用 Playwright `channel: "chrome"` 和 `page.route("**/api/rpc/**")` 按命令名返回本地假数据，同时拦截 `**/api/events`。未匹配的命令记录下来并返回 `null`。
2. 假数据字段类型逐项对照真实只读响应或 Go 结构体的 JSON tag 定义。名称带「演示」，ID 带 `demo-`，日期相对于当前时间。截图前重启本次启动的 Vite，避免旧进程的模块缓存显示未翻译的键。
3. 给执行者写明「RPC、WebSocket、SSE 与外网请求全部 abort 或返回本地假响应；不使用 `route.continue()`；仅允许已明确指定的本地静态资源服务」。首跑前核对实际脚本与服务端转发逻辑，确认页面自动请求也被拦截。使用独立的 WebSocket 拦截接口。
4. 只有搭建替代数据服务代价过高时，才根据组件 `className` 和 `AGENTS.md` 的配色变量规则推导深浅两种模式。标「源码推导，Vite-only 无 IPC，未跑真渲染」。
5. 同时扫描应用和文档站时，按站点分别核对路径语义，再设置请求拦截：文档站的 `/api/` 可能是页面或静态资源路径；应用的管理接口仍须按第 3 条拦截。

## 设计检测提示的核验

检测器报告样式异常时，先检查样式表是否加载，再用浏览器计算样式核对实际渲染。记录测量结果与检测范围；提出忽略规则前核对用户是否允许豁免。用户要求不豁免页面时，保留提示并说明误报证据。

## 显示数据错误时查本机只读接口

需要真实数据时，可用本机 AiDog 的 `POST 127.0.0.1:9890/api/rpc/proxy_log_list` 或 `proxy_log_get`。仅调用 list / get，保留用户进程及设置。若钩子拦截 `curl`，在 `.tmp/<任务名>/` 写 Node `fetch` 脚本，运行后删除。设有 `auth_token` 时带 Bearer。9890 不通时标「做了没验证」，停止查询该实例。
