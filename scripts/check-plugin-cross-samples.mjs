#!/usr/bin/env node
// issue #262 双客户端语义等价样本复核：读取样本目录（默认
// .tmp/issue-262/samples/，env PLUGIN_CROSS_SAMPLES_DIR 可覆盖）下的
// dual-client-equivalence.json，断言 anthropic_client / openai_client 两客户端的
// 工具调用 id / 名称 / 参数、停止原因、usage 逐字段等价。CI 在 e2e 测试后调用。
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

// 默认按脚本自身位置定位仓库根的 .tmp/issue-262/samples/（与测试落盘路径
// CARGO_MANIFEST_DIR/../.tmp/issue-262/samples 同一目录）；env 可覆盖，CI 显式传参不受影响。
const repoRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const dir = process.env.PLUGIN_CROSS_SAMPLES_DIR ?? join(repoRoot, ".tmp/issue-262/samples");
for (const scenario of ["first", "second"]) {
const file = join(dir, `dual-client-equivalence-${scenario}.json`);
let samples;
try {
  samples = JSON.parse(readFileSync(file, "utf8"));
} catch (error) {
  console.error(`check-plugin-cross-samples: 无法读取样本 ${file}: ${error.message}`);
  process.exit(1);
}

const FIELDS = ["tool_call_id", "tool_call_name", "tool_call_arguments", "stop_reason", "usage"];
const a = samples.anthropic_client;
const b = samples.openai_client;
if (!a || !b) {
  console.error("check-plugin-cross-samples: 样本缺 anthropic_client / openai_client 之一");
  process.exit(1);
}
const failures = [];
for (const [name, sample] of [["anthropic_client", a], ["openai_client", b]]) {
  for (const field of FIELDS) {
    if (!Object.hasOwn(sample, field) || sample[field] == null) {
      failures.push(`${name}: 缺少 ${field}`);
    }
  }
  for (const field of ["tool_call_id", "tool_call_name", "stop_reason"]) {
    if (typeof sample[field] !== "string" || sample[field].length === 0) failures.push(`${name}: ${field} 无效`);
  }
  if (!sample.tool_call_arguments || typeof sample.tool_call_arguments !== "object" || Array.isArray(sample.tool_call_arguments) || typeof sample.tool_call_arguments.city !== "string" || !sample.tool_call_arguments.city) {
    failures.push(`${name}: tool_call_arguments 无效`);
  }
  for (const field of ["input_tokens", "output_tokens"]) {
    if (!Number.isSafeInteger(sample.usage?.[field]) || sample.usage[field] < 0) failures.push(`${name}: usage.${field} 无效`);
  }
}
for (const field of FIELDS) {
  const left = JSON.stringify(a[field]);
  const right = JSON.stringify(b[field]);
  if (left !== right) failures.push(`${field}: anthropic=${left} openai=${right}`);
}
if (failures.length > 0) {
  console.error(`check-plugin-cross-samples: ${failures.length} 个字段不等价`);
  for (const line of failures) console.error(`  ${line}`);
  process.exit(1);
}
console.log(`check-plugin-cross-samples: ${FIELDS.length} 类字段双客户端逐字段等价 (${file})`);
}
