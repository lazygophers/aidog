# 官方插件包与市场清单

本目录是官方插件的唯一来源，也是官方插件市场的发布位置。

- `index.json`：市场清单（条目数组），应用从 `https://raw.githubusercontent.com/lazygophers/aidog/master/plugins/index.json` 读取，GitHub 不可达时回退 jsDelivr 镜像。条目里的 `url` / `signature_url` 是相对本目录的路径。
- 每个子目录是一个包，包含 `package.json` 和 minisign 签名 `package.sig`。平台包声明平台预设、模型及可选配额脚本，中间件包声明规则或 WASM 管线段。
- 截至 2026-12-07，仓库内的插件包均未声明 WASM。官方目录和自定义市场的安装流程可按清单下载并校验 WASM，本地目录侧载可读取包内 WASM。内置安装只嵌入清单和签名，尚未嵌入 WASM。CI 编译的 `plugin-cross-guest` 用于跨协议测试。

| 包 | 平台 | 是否随程序内置 |
|---|---|---|
| `aihubmix` | `aihubmix` | 否：只能从市场安装 |
| `aliyun` | `bailian` `bailian_coding` `bailian_coding_en` `bailian_en` `bailian_hk_global` `bailian_hk_local` `bailian_us_global` `bailian_us_local` | 否：只能从市场安装 |
| `anthropic` | `anthropic` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `atlascloud` | `atlascloud` | 否：只能从市场安装 |
| `baidu` | `qianfan` `qianfan_coding` | 否：只能从市场安装 |
| `bytedance` | `byteplus` `doubao` | 否：只能从市场安装 |
| `cline` | `cline` `cline_pass` | 否：只能从市场安装 |
| `codex` | `codex` | 否：只能从市场安装 |
| `commandcode` | `commandcode` | 否：只能从市场安装 |
| `compshare` | `compshare` `compshare_coding` | 否：只能从市场安装 |
| `crazyrouter` | `crazyrouter` | 否：只能从市场安装 |
| `deepseek` | `deepseek` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `devin` | `devin` | 否：只能从市场安装 |
| `google` | `gemini` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `intern` | `intern_inkstone` | 否：只能从市场安装 |
| `litellm` | `litellm` | 否：只能从市场安装 |
| `longcat` | `longcat` | 否：只能从市场安装 |
| `magpie` | `magpie` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `meta` | `meta` | 否：只能从市场安装 |
| `minimax` | `minimax` `minimax_coding` `minimax_en` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `mistral` | `mistral` | 否：只能从市场安装 |
| `modelscope` | `modelscope` | 否：只能从市场安装 |
| `moonshot` | `kimi` `kimi_coding` `kimi_en` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `newapi` | `newapi` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `novita` | `novita` | 否：只能从市场安装 |
| `nvidia` | `nvidia` | 否：只能从市场安装 |
| `openai` | `openai` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `opencode` | `opencode` `opencode_zen` | 否：只能从市场安装 |
| `openrouter` | `openrouter` | 否：只能从市场安装 |
| `passthrough` | `passthrough` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `pipellm` | `pipellm` | 否：只能从市场安装 |
| `sensenova` | `sensenova` `sensenova_en` | 否：只能从市场安装 |
| `shengsuanyun` | `shengsuanyun` | 否：只能从市场安装 |
| `siliconflow` | `siliconflow` `siliconflow_en` | 否：只能从市场安装 |
| `stepfun` | `stepfun` `stepfun_en` | 否：只能从市场安装 |
| `tencent` | `tencent_coding` `tencent_tokenhub` `tencent_tokenhub_intl` | 否：只能从市场安装 |
| `therouter` | `therouter` | 否：只能从市场安装 |
| `tokenrhythm` | `tokenrhythm` | 否：只能从市场安装 |
| `typesafe` | `typesafe` | 否：只能从市场安装 |
| `xai` | `xai` | 否：只能从市场安装 |
| `xiaomi` | `xiaomi_mimo` `xiaomi_mimo_coding` `xiaomi_mimo_coding_en` | 否：只能从市场安装 |
| `zhipu` | `glm` `glm_coding` `glm_en` `glm_coding_en` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |

全部平台预设与模型条目都只存在于这些包里，编译期 registry（`src-tauri/defaults/registry/`）已为空（`platforms/` 只留 `.gitkeep`，`index.json` 的清单为空，机制保留）。内置包列表在 `aidog_core/build.rs` 的 `BUILTIN_IDS`，新增内置包 = 加 id 并签名。`index.json` 每项带 `codes`（该包声明的平台 code），供「缺插件清单」命令（`plugin_missing_platforms`）映射 code → 包 id。老用户升级后不会自动安装市场包，灌种也不会清掉他们已有平台所用 code 的旧预设行。Protocol 枚举（`aidog_db/src/models/protocol.rs` 与 `src/services/api/types/manual.ts`）仍保留它们的 code。

## 中间件包

中间件条目使用 `kind: "middleware"`，市场清单的 `codes` 为空。`type: "rules"` 的 `config.rules` 每项包含稳定规则 `id`、名称、条件树和动作链，可附应用范围、优先级和默认启用状态。插件规则可查看和启停，内容随包升级，规则启停选择保留。

| 包 | 规则 | 随程序内置 |
|---|---|---|
| `mw-secrets` | API 密钥、私钥、连接串和其他凭据脱敏 | 是 |
| `mw-contact-pii` | 邮箱和网络标识脱敏 | 是 |
| `mw-phone` | 电话号码脱敏 | 是 |
| `mw-date-rewrite` | 请求文本中斜杠日期改写为横杠（仅 Go 版内置，Rust 版仍由宿主播种） | 是 |
| `mw-id-cn` | 中国大陆身份证号脱敏 | 是 |
| `mw-content-filter` | 上游内容审查错误分类 | 是 |
| `mw-error-classify` | 其他上游错误分类 | 是 |
| `mw-fin-intl` | 信用卡号和 IBAN 脱敏 | 否 |
| `mw-id-us` | 美国社保号脱敏 | 否 |

`type: "hooks"` 条目在 `config.hooks` 以 `{phase, binding}` 声明管线阶段及 WASM 导出名，并在条目 `wasm` 声明模块路径、接口版本和摘要。支持 `inbound_group`、`inbound_platform`、`outbound` 和 `classify`。调用接口沿用 ABI 1。输入是 JSON 对象，字段为 `phase`、`model`、`status` 和 `body`。模块返回带 `action` 的对象。`continue` 继续处理，入站 `block` 返回 403，`rewrite` 用 `pointer` 和 `replacement` 替换现有 `content` 或 `text` 字符串，`classify` 的 `retryable` 交给现有重试规则处理。每次输入和输出上限为 1 MiB，模块只接收正文和上述上下文。流式逐块处理由宿主执行。第三方可用 `src-tauri/crates/aidog_middleware_sdk` 编译匹配、固定脱敏及校验位函数。

## 改包

1. 直接编辑 `<id>/package.json`（它是平台预设与模型条目的真值源）。版本 4 级点分 `major.minor.patch.fix`（`aidog_plugin::PluginVersion`）：第 4 级随每次 bug 修复递增并分发；第 3 级只在确认没问题的大版本发布时递增，平时改内容不动第 3 级。存量 3 级字符串按第 4 级 = 0 解析。顶层 `kind` 必填（`platform` / `middleware`，互斥）：平台包不能混装中间件条目，反之亦然；同类型条目可多个（校验在 `aidog_plugin::package::parse_package_manifest` 与 `scripts/check-plugin-registry.mjs` 两处）。
2. 重新签名（下节）。`package.json` 与 `package.sig` 必须成对提交：签名内容是 `package.json` 的字节，任何改动（含换行）都要重签，否则验签失败。
3. 更新 `index.json` 对应条目的 `version` 与 `sha256`：

   ```sh
   shasum -a 256 /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json
   ```

4. 内置包（上表「是」）还会被 `aidog_core/src/plugin_cmd/builtin.rs` 与 `aidog_core/build.rs` 在编译期读入，改后重新构建才生效。
5. 包内容变更后，`index.json` 的 `codes` 与包内平台 code 必须一致（测试 `official_catalog_matches_repo_packages` 校验）。

## 签名步骤（持私钥者执行，把 `<id>` 换成包目录名）

```sh
# 1. 签名（本仓密钥无密码，可加 -p "" 非交互执行；产出 package.json.sig，为 minisign 文本的 base64）
yarn tauri signer sign -f ~/.tauri/aidog.key /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json

# 2. 转成 aidog_plugin 验签用的 minisign 文本
node /Users/luoxin/persons/lyxamour/aidog/scripts/convert-tauri-signature.mjs \
  /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json.sig \
  /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.sig

# 3. 用官方公钥（signature.rs::UPDATER_RPK_B64）验签，输出 OK 即通过
node /Users/luoxin/persons/lyxamour/aidog/scripts/verify-plugin-signature.mjs \
  /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json \
  /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.sig official

# 4. 删中间产物，保留 package.sig
rm /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json.sig
```
