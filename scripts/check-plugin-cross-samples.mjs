#!/usr/bin/env node
// issue #262 双客户端语义等价样本复核：读取样本目录（默认
// .tmp/issue-262/samples/，env PLUGIN_CROSS_SAMPLES_DIR 可覆盖）下的
// dual-client-equivalence.json，断言 anthropic_client / openai_client 两客户端的
// 工具调用 id / 名称 / 参数、停止原因、usage 逐字段等价。CI 在 e2e 测试后调用。
import { readFileSync } from "node:fs";
import { join } from "node:path";

const dir = process.env.PLUGIN_CROSS_SAMPLES_DIR ?? join(process.cwd(), ".tmp/issue-262/samples");
const file = join(dir, "dual-client-equivalence.json");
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
