#!/usr/bin/env node
// 比较两组样本中 Claude Code 与 Codex 的工具调用、停止原因和用量。
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";

const repoRoot = dirname(dirname(fileURLToPath(import.meta.url)));
const dir = process.env.PLUGIN_CROSS_SAMPLES_DIR ?? join(repoRoot, ".tmp/issue-262/samples");
const fields = ["tool_call_id", "tool_call_name", "tool_call_arguments", "stop_reason", "usage"];

for (const scenario of ["first", "second"]) {
  const file = join(dir, `dual-client-equivalence-${scenario}.json`);
  let samples;
  try {
    samples = JSON.parse(readFileSync(file, "utf8"));
  } catch (error) {
    console.error(`check-plugin-cross-samples: 无法读取样本 ${file}: ${error.message}`);
    process.exit(1);
  }

  const a = samples.anthropic_client;
  const b = samples.openai_client;
  if (!a || !b) {
    console.error(`${file}: 样本缺 anthropic_client / openai_client 之一`);
    process.exit(1);
  }
  const failures = [];
  for (const [name, sample] of [["anthropic_client", a], ["openai_client", b]]) {
    for (const field of fields) {
      if (!Object.hasOwn(sample, field) || sample[field] == null) {
        failures.push(`${name}: 缺少 ${field}`);
      }
    }
    for (const field of ["tool_call_id", "tool_call_name", "stop_reason"]) {
      if (typeof sample[field] !== "string" || sample[field].length === 0) {
        failures.push(`${name}: ${field} 无效`);
      }
    }
    const args = sample.tool_call_arguments;
    if (!args || typeof args !== "object" || Array.isArray(args) || typeof args.city !== "string" || !args.city) {
      failures.push(`${name}: tool_call_arguments 无效`);
    }
    for (const field of ["input_tokens", "output_tokens"]) {
      if (!Number.isSafeInteger(sample.usage?.[field]) || sample.usage[field] < 0) {
        failures.push(`${name}: usage.${field} 无效`);
      }
    }
  }
  for (const field of fields) {
    const left = JSON.stringify(a[field]);
    const right = JSON.stringify(b[field]);
    if (left !== right) failures.push(`${field}: anthropic=${left} openai=${right}`);
  }
  if (failures.length > 0) {
    console.error(`${file}: ${failures.length} 个字段校验失败`);
    for (const line of failures) console.error(`  ${line}`);
    process.exit(1);
  }
  console.log(`check-plugin-cross-samples: ${fields.length} 类字段双客户端逐字段等价 (${file})`);
}
