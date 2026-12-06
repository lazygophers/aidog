# 官方插件包与市场清单

本目录是官方插件的唯一来源，也是官方插件市场的发布位置。

- `index.json`：市场清单（条目数组），应用从 `https://raw.githubusercontent.com/lazygophers/aidog/master/plugins/index.json` 读取，GitHub 不可达时回退 jsDelivr 镜像。条目里的 `url` / `signature_url` 是相对本目录的路径。
- 每个子目录是一个包：`package.json`（清单）+ `package.sig`（minisign 签名文本，用应用更新器发布密钥签）。

| 包 | 平台 | 是否随程序内置 |
|---|---|---|
| `zhipu` | `glm` `glm_coding` `glm_en` `glm_coding_en` | 是：构建时编进程序，启动时验签安装（`install_source=builtin`，可停用不可卸载） |
| `xai` | `xai` | 否：只能从市场安装 |
| `aliyun` | `bailian` `bailian_coding` `bailian_coding_en` `bailian_en` `bailian_hk_global` `bailian_hk_local` `bailian_us_global` `bailian_us_local` | 否：只能从市场安装 |

这些平台都不在编译期 registry（`src-tauri/defaults/registry/`）里。Protocol 枚举（`aidog_db/src/models/protocol.rs` 与 `src/services/api/types/manual.ts`）仍保留它们的 code。

## 改包

1. 直接编辑 `<id>/package.json`（它是平台预设与模型条目的真值源），递增 `version`。
2. 重新签名（下节）。`package.json` 与 `package.sig` 必须成对提交：签名内容是 `package.json` 的字节，任何改动（含换行）都要重签，否则验签失败。
3. 更新 `index.json` 对应条目的 `version` 与 `sha256`：

   ```sh
   shasum -a 256 /Users/luoxin/persons/lyxamour/aidog/plugins/<id>/package.json
   ```

4. 内置的 `zhipu` 还会被 `aidog_core/src/plugin_cmd/builtin.rs` 与 `aidog_core/build.rs` 在编译期读入，改后重新构建才生效。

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
