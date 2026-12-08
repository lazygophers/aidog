# 前端文案的字符检查

`make lint` 会运行 `yarn check:no-cjk-literal`。脚本检查 `src/` 下 TS 和 TSX 字面量中的汉字、假名、韩文和指定标点（U+3000–U+303F、U+FF01–U+FF5E），包括 `t()` 的第二个参数。

## 翻译范围

- 只翻译应用文案。保留用户输入及模拟用户输入的演示数据，例如状态行里的 `glm/GLM-main`。
- `t()` 的备用文案用英文。通知模板、状态行前缀和托盘文字等由前后端共同使用的文案，两处一起加翻译，确保预览与实际输出一致。

## 默认值与已有设置

随语言变化的默认值在显示时按当前语言读取。用户未修改时在设置或数据库中存空值。保留已存的旧中文值，因为无法区分用户自写内容和旧默认值。审查时核对默认值未被写入存储。实现见 `src/components/settings/editors/StatusLineSection/` 下的 `useStatusLinePanel.ts` 和 `SegmentEditModal.tsx`。

## 允许的例外（`ALLOWLIST`）

- 条目形状为 `{file, match, reason}`。`match` 与字面量范围重叠即跳过检查，所以写完整字面量和引号，例如 ` '"简体（通用）"' `。只写开头会同时跳过同文件内相同开头的新文案。
- 只允许语言自称名、须与 Rust 逐字一致的内部名或预设值、非界面文案的匹配规则。须与 Rust 一致时写明对应位置。
- 检查范围排除语言文件中的 JSON 值及其中的全角标点。

## 修改检查脚本

- 根包 TypeScript 7.x 无 `createSourceFile` 等 JavaScript API。需要编译器 API 时，按 `scripts/check-no-cjk-literal.mjs` 用 `createRequire(join(ROOT, "docs/package.json"))("typescript")` 加载文档子包的 TypeScript 6。按字面量的 `start/end` 替换文本，保留文件其余内容。
- 扩大检查字符范围前，扫描已有命中并在任务说明中设上限。超过上限时列出清单，由用户决定同批处理或另开任务。要保留全角标点时为整句加翻译键，占位部分用插值，交付时说明界面文案变化。
