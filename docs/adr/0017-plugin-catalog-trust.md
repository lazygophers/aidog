# 官方插件目录的信任根

## 状态

采纳。首批签名包由 #270 发布，目录在此之前为空。

## 决策

官方目录安装使用应用更新器的 Ed25519 minisign 公钥验证 `package.json` 和 `package.sig`。签名必须通过；SHA-256 仅检测传输损坏，不作为信任根。安装前还须核对目录中的包 ID、版本与已签名清单一致，并复用本地插件安装的契约与冲突校验。校验失败不改变已安装状态。

目录与包下载属于非平台出站请求，沿用 NonPlatform 代理配置并禁止重定向。平台默认配置可随签名插件分发；此路径不恢复内置 registry 的远程同步。

默认目录为 `https://raw.githubusercontent.com/lazygophers/aidog/master/plugins/index.json`，与本仓 MCP 推荐目录同用 raw GitHub 静态文件。清单随本 PR 合并后生效；#270 发布首批签名包。部署者可通过 `AIDOG_PLUGIN_CATALOG_URL` 覆盖目录地址，但不能覆盖公钥。生产环境只接受 HTTPS，测试构建允许本机回环 HTTP。

v1 清单是 JSON 数组。每项必含 `id`、`version`、`sha256`、`url`、`signature_url`，其中 `sha256` 是 `package.json` 字节的 SHA-256 十六进制值；后两项为相对清单所在目录的普通路径，各段仅允许 ASCII 字母、数字、`-`、`_`、`.`，不得为空、`.` 或 `..`。包和签名必须分别是对应的 `package.json` 与 minisign 文本，签名覆盖包原始字节。目录、包及签名请求均不跟随重定向。清单与包应先发布，再更新清单引用。

## 补充：平台数据全部插件化（2026-12-06）

编译期 registry（`src-tauri/defaults/registry/platforms/`）不再承载任何平台；原 56 个平台按厂商分入 `plugins/` 下 40 个新包，与既有 `zhipu`、`xai`、`aliyun` 共 43 个包。后续移除 `claude-code` 包（`claude_code` 订阅平台下线），现共 42 个包。包内容由原 `platform.json` 与 `models/*.json` 逐值转换（数字字面量原样保留），格式同 `aliyun`。

- 内置（随程序编译，启动验签安装，`install_source=builtin`）：`zhipu`、`anthropic`、`openai`、`google`、`deepseek`、`moonshot`、`minimax`、`magpie`、`passthrough`、`newapi`。清单在 `aidog_core/build.rs` 的 `BUILTIN_IDS`；内置包保留的 id 与平台 code 取自内置包字节，其他来源的包不得声明。
- 其余包只经市场安装。清单项新增可选字段 `codes`（该包声明的平台 code），解析器忽略未知字段，旧客户端不受影响。
- 老用户升级后不主动安装市场包。灌种 prune 保留「用户已有平台所用 code」的旧 bundled 预设与模型行；`plugin_missing_platforms` 命令按编进程序的 `plugins/index.json` 的 `codes` 返回缺插件的 code 与应装包 id，提醒界面另票实现。
- 编译期 registry 机制（`build.rs`、`registry.rs`、`check-registry.mjs`）保留，清单为空。`model_supported_protocols` 改读运行期索引，由 `refresh_presets_cache` 从 DB 镜像行重建。
