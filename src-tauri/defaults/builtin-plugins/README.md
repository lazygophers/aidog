# 内置官方插件包

每个子目录是一个官方内置包：`package.json`（清单）+ `package.sig`（minisign 签名文本，用应用更新器发布密钥签）。

## zhipu

- 真值源：`zhipu/package.json`（编译期 registry 已不含 `glm` / `glm_coding` / `glm_en` / `glm_coding_en`）。改平台预设或模型条目就直接编辑它，递增 `version`，然后重新签名。
- 不要手改后忘记重签：安装会拒绝验签失败的内置包，`package.json` 与 `package.sig` 必须成对提交。
- 签名内容是 `package.json` 的字节；任何改动（含换行）后都必须重签，否则验签失败。

## 签名步骤（持私钥者执行）

```sh
# 1. 签名（密码在提示处手输；产出 package.json.sig，为 minisign 文本的 base64）
yarn tauri signer sign -f ~/.tauri/aidog.key /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.json

# 2. 转成 aidog_plugin 验签用的 minisign 文本
node /Users/luoxin/persons/lyxamour/aidog/scripts/convert-tauri-signature.mjs \
  /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.json.sig \
  /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.sig

# 3. 用官方公钥（signature.rs::UPDATER_RPK_B64）验签，输出 OK 即通过
node /Users/luoxin/persons/lyxamour/aidog/scripts/verify-plugin-signature.mjs \
  /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.json \
  /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.sig official

# 4. 删中间产物，保留 package.sig
rm /Users/luoxin/persons/lyxamour/aidog/src-tauri/defaults/builtin-plugins/zhipu/package.json.sig
```
