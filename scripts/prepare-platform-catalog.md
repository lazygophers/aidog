# 平台包目录候选工件

先用 `scripts/migrate-platform-packages.mjs` 的 `generate` 生成迁出包，并用其 `check` 核对来源。再执行：

```sh
node scripts/prepare-platform-catalog.mjs <迁出包目录> <空的候选目录>
```

候选目录包含 `index.json` 和 `packages/<id>/<version>/package.json`。索引的 URL 相对于 `index.json`，SHA-256 按输出的清单原始字节计算。将来发布时，目录整体应落在默认目录 URL 的 `v1/` 下；实际默认索引当前为 `src-tauri/defaults/plugin-catalog/v1/index.json`。此命令不修改它。

候选不含签名，不能发布。发布流程须对每个清单的原始字节使用与 Tauri updater 相同的受信发布密钥生成签名，并把 Tauri signer 输出转换为目录消费者接受的 minisign 签名文本，放在对应的 `package.sig`。不得修改签名后的清单字节。

签名完成后，发布前必须运行验签门禁：

```sh
CARGO_BUILD_JOBS=1 cargo run --manifest-path src-tauri/Cargo.toml -p aidog_plugin --example verify_platform_catalog -- <候选目录>
```

门禁使用 `aidog_plugin::official_pubkey` 和 `aidog_plugin::verify_signature`，逐项检查索引路径、SHA-256、包 ID 和版本。缺签名、不受信签名或任何检查失败均返回非零。Tauri CLI 输出形态与验证器的兼容性须在受控签名环境中实测；CI 未接入真实签名工件时，发布人员仍须运行此门禁。
