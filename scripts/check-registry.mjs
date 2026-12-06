#!/usr/bin/env node
// registry JSON Schema 校验：index.json + platforms/*/platform.json + platforms/*/models/**/*.json
// 逐文件对照 src-tauri/defaults/registry/schema/ 的三个 schema（draft-07）。
// 另检查 models 目录/文件缺失（见下方「models 完整性检查」）。
// 用法：node scripts/check-registry.mjs   （AIDOG_REGISTRY_DIR 可指 fixture 目录；AIDOG_REGISTRY_STRICT=1 开严格模式）
// 与 Rust 侧 test_registry.rs 的漂移断言互补：那边锁清单一致性，这边锁字段形状。

import { readFileSync, readdirSync, statSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import Ajv from "ajv";

const scriptDir = dirname(fileURLToPath(import.meta.url));
const registryDir = process.env.AIDOG_REGISTRY_DIR ?? join(scriptDir, "..", "src-tauri", "defaults", "registry");
const schemaDir = join(registryDir, "schema");

const ajv = new Ajv({ allErrors: true, strict: false });
const schemas = {
  index: ajv.compile(JSON.parse(readFileSync(join(schemaDir, "index.schema.json"), "utf8"))),
  platform: ajv.compile(JSON.parse(readFileSync(join(schemaDir, "platform.schema.json"), "utf8"))),
  model: ajv.compile(JSON.parse(readFileSync(join(schemaDir, "model.schema.json"), "utf8"))),
};

const failures = [];
const warnings = [];
const semanticWarnings = [];
const semanticStrict = process.env.AIDOG_REGISTRY_SEMANTIC_STRICT === "1";
let checked = 0;

// wire 协议词表（与 platform.schema.json endpoint protocol enum 对称）
const PROTOCOL_VOCAB = new Set([
  "anthropic",
  "openai",
  "openai_responses",
  "openai_completions",
  "gemini",
  "typesafe",
  "devin",
]);

// price.currency 值域（与 model.schema.json price.currency enum 同步，票 17）
const CURRENCY_VOCAB = new Set(["CNY", "USD", "EUR", "JPY"]);
// reasoning_effort 档位词表（supported_reasoning_efforts；与 model.schema.json enum 同步）。
// 现网观测值全集：OpenAI 官方 none/minimal/low/medium/high + 上游声明扩展 xhigh/max。
const EFFORT_VOCAB = new Set(["none", "minimal", "low", "medium", "high", "xhigh", "max"]);

// rate_limit_error_codes 码义词表（与 platform.schema.json enum 对称）
const RATE_LIMIT_CODE_VOCAB = new Set(["rate_limit", "overloaded"]);

function validate(kind, rel, raw) {
  let doc;
  try {
    doc = JSON.parse(raw);
  } catch (e) {
    failures.push([rel, `JSON 解析失败: ${e.message}`]);
    return;
  }
  checked++;
  if (!schemas[kind](doc)) {
    for (const err of schemas[kind].errors) {
      failures.push([rel, `${err.instancePath || "/"} ${err.message}`]);
    }
  }
  if (kind === "model" && doc.context_window != null && doc.max_input_tokens != null && doc.context_window < doc.max_input_tokens) {
    const message = `context_window ${doc.context_window} 小于 max_input_tokens ${doc.max_input_tokens}`;
    if (semanticStrict) failures.push([rel, message]);
    else semanticWarnings.push(`${rel}: ${message}`);
  }
}

// out = 相对路径（index.json 登记用），ids = 文件内 model_id（platform.json 引用用）。
// 两者通常相同；macOS 文件系统不分大小写，装不下只差大小写的两个 id（如 atlascloud
// `Qwen/...` 与 `qwen/...`），这种条目路径退化成小写、真值仍是文件内的 model_id。
// modelMeta 收集全库 canonical / predecessor，供 ⑥⑦ 跨文件不变量检查。
const modelMeta = [];
function walkModels(dir, baseRel, rel, out, ids) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name);
    if (statSync(p).isDirectory()) {
      walkModels(p, baseRel, rel === "" ? name : `${rel}/${name}`, out, ids);
    } else if (name.endsWith(".json")) {
      const raw = readFileSync(p, "utf8");
      const relFile = `${baseRel}/${rel === "" ? name : `${rel}/${name}`}`;
      validate("model", relFile, raw);
      out.push(rel === "" ? name.replace(/\.json$/, "") : `${rel}/${name.replace(/\.json$/, "")}`);
      if (ids) {
        try {
          const doc = JSON.parse(raw);
          // supported_protocols 必填（票 commandcode-goat/03，2026-10-01 用户需求）：
          // 每模型 ≥1 个 wire 协议，值域与 endpoint protocol 词表一致。
          const sp = doc.supported_protocols;
          if (!Array.isArray(sp) || sp.length === 0) {
            failures.push([relFile, "supported_protocols 缺失或为空（每模型必填 ≥1 个协议）"]);
          } else {
            const badSp = sp.filter((v) => !PROTOCOL_VOCAB.has(v));
            if (badSp.length) failures.push([relFile, `supported_protocols 含词表外值: ${badSp.join(", ")}`]);
          }
          // price.currency 可选标注字段（票 17）：缺失不算错，值域外 = failure（词表与 model.schema.json enum 同步四值）。
          const cur = doc.price?.currency;
          if (cur != null && !CURRENCY_VOCAB.has(cur)) {
            failures.push([relFile, `price.currency 含词表外值: ${cur}`]);
          }
          // supported_reasoning_efforts 可选闸门字段（2026-11-25）：缺失不算错，出现时必须是
          // 非空字符串数组且值在 effort 词表内（与 model.schema.json enum 同步）。
          const sre = doc.supported_reasoning_efforts;
          if (sre !== undefined) {
            if (!Array.isArray(sre) || sre.length === 0) {
              failures.push([relFile, "supported_reasoning_efforts 出现时必须是非空数组"]);
            } else {
              const badSre = sre.filter((v) => !EFFORT_VOCAB.has(v));
              if (badSre.length) {
                failures.push([relFile, `supported_reasoning_efforts 含词表外值: ${badSre.join(", ")}`]);
              }
            }
          }
          ids.push(doc.model_id);
          modelMeta.push({
            file: relFile,
            platform: baseRel.split("/")[1],
            canon: doc.canonical_model ?? null,
            pred: doc.predecessor ?? null,
            family: doc.family ?? null,
            version: doc.version ?? null,
            capabilities: Array.isArray(doc.capabilities) && doc.capabilities.length > 0,
            maxInputTokens: doc.max_input_tokens ?? null,
            maxOutputTokens: doc.max_output_tokens ?? null,
            contextWindow: doc.context_window ?? null,
            thinking: typeof doc.thinking_supported === "boolean",
            thinkingToggle: typeof doc.thinking_toggleable === "boolean",
            displayName: typeof doc.display_name === "string" && doc.display_name.trim() !== ""
          });
        } catch {
          /* schema 校验已经报过错，这里不重复 */
        }
      }
    }
  }
}

validate("index", "index.json", readFileSync(join(registryDir, "index.json"), "utf8"));

// models 完整性检查（make lint 门禁）：
// ① index.json 声明的 models[] 与磁盘零差集：声明了文件但目录/文件缺失、磁盘多出未登记文件，均为错。
// ② platform.json 引用的 model id（models.* 分支值 + model_list.* 条目）必须有对应 models/<id>.json：
//    平台已带 models 目录（自建价目）时为错；完全没目录的中转平台仅 warning
//    （AIDOG_REGISTRY_STRICT=1 把 warning 也升级为错）。
const strict = process.env.AIDOG_REGISTRY_STRICT === "1";
// 无 models 目录豁免：协议/订阅/自部署类平台，计费不走 per-token 价目
// （用户决策 2026-08-27：除这些外所有引用了 model id 的平台都必须有 models 目录）。
// 豁免平台缺文件仍报 warning，strict 模式升级为错。
const EXEMPT_NO_MODELS = new Set([
  "mock", // 假协议
  "claude_code", "codex", "devin", // 订阅/虚拟映射，无 per-token 价
  "newapi", // 自部署中转，价目随部署方
  "kimi_coding", "qianfan_coding", "xiaomi_mimo_coding", "xiaomi_mimo_coding_en", "bailian_coding",
  "bailian_coding_en",
  "compshare_coding", "minimax_coding", // coding 订阅套餐
]);
const indexDoc = JSON.parse(readFileSync(join(registryDir, "index.json"), "utf8"));

// ③ 目录注册完整性（2026-08-28 补洞；2026-08-31 收紧）：
// platforms/ 下每个目录必须被 index.json 的 platforms 或 pricing_only 之一登记；
// platforms 条目必须有 platform.json（缺了此前被静默 continue 跳过，lint 漏检）；
// pricing_only 是纯协议豁免清单（无 platform.json），禁止登记非纯协议平台——
// 2026-08-31 用户决策：litellm/mistral 已升级正式平台，清单现应为空。
const pricingOnly = new Set((indexDoc.pricing_only ?? []).map((e) => e.code));
const registered = new Set([...indexDoc.platforms.map((e) => e.code), ...pricingOnly]);
for (const name of readdirSync(join(registryDir, "platforms"))) {
  if (name === ".DS_Store" || name.startsWith(".")) continue;
  if (!registered.has(name)) failures.push([`platforms/${name}`, "目录未登记进 index.json（platforms / pricing_only 都没有）"]);
}
for (const code of pricingOnly) {
  if (statSync(join(registryDir, "platforms", code, "platform.json"), { throwIfNoEntry: false })) {
    failures.push([`index.json[pricing_only:${code}]`, "pricing_only 条目不应有 platform.json"]);
  }
}

for (const entry of indexDoc.platforms) {
  const code = entry.code;
  const modelsDir = join(registryDir, "platforms", code, "models");
  const disk = [];
  const diskIds = [];
  if (statSync(modelsDir, { throwIfNoEntry: false })?.isDirectory()) {
    walkModels(modelsDir, `platforms/${code}/models`, "", disk, diskIds);
  }
  const diskSet = new Set(disk);
  const idSet = new Set(diskIds);
  const declared = new Set((entry.models ?? []).map((f) => f.replace(/\.json$/, "")));

  if (declared.size > 0 && diskSet.size === 0) {
    failures.push([`index.json[${code}]`, `声明了 ${declared.size} 个 models 文件但目录 ${entry.models_dir} 不存在`]);
  }
  for (const f of declared) {
    if (!diskSet.has(f)) failures.push([`index.json[${code}]`, `声明的 ${f}.json 磁盘上不存在`]);
  }
  for (const f of diskSet) {
    if (!declared.has(f)) failures.push([`platforms/${code}/models`, `${f}.json 未登记进 index.json`]);
  }

  const platformPath = join(registryDir, "platforms", code, "platform.json");
  if (!statSync(platformPath, { throwIfNoEntry: false })) {
    failures.push([`platforms/${code}`, "platform.json 缺失（index.json platforms 条目必须带 platform.json）"]);
    continue;
  }
  // platform.json 现承载可执行 JS（quota_scripts.script）与 quota_scripts/quota_url_match
  // 约束，须与 models 同级过 platform.schema.json 校验（此前只编译了 schema 从未跑过）。
  const platformRaw = readFileSync(platformPath, "utf8");
  validate("platform", "platforms/" + code + "/platform.json", platformRaw);
  const platformDoc = JSON.parse(platformRaw);
  // tools_endpoints 形状 + 跨容器键对称（票 18）：键 → 绝对 https URL（带 host）；
  // 与 tools_pricing 键同名对称——两容器都在场才校验键集相等，单容器在场不红。
  if (platformDoc.tools_endpoints !== undefined) {
    const te = platformDoc.tools_endpoints;
    const relP = `platforms/${code}/platform.json`;
    if (typeof te !== "object" || te === null || Array.isArray(te) || Object.keys(te).length === 0) {
      failures.push([relP, "tools_endpoints 必须是非空对象"]);
    } else {
      const badUrl = Object.entries(te).filter(([, u]) => typeof u !== "string" || !/^https:\/\/[^/]+\//.test(u));
      if (badUrl.length) failures.push([relP, `tools_endpoints 值必须是绝对 https URL（带 host 与 path）: ${badUrl.map(([k]) => k).join(", ")}`]);
      if (platformDoc.tools_pricing !== undefined) {
        const a = new Set(Object.keys(te));
        const b = new Set(Object.keys(platformDoc.tools_pricing));
        const onlyTe = [...a].filter((k) => !b.has(k));
        const onlyTp = [...b].filter((k) => !a.has(k));
        if (onlyTe.length || onlyTp.length) {
          failures.push([relP, `tools_endpoints 与 tools_pricing 键不对称${onlyTe.length ? ` 仅 tools_endpoints 有: ${onlyTe.join(", ")}` : ""}${onlyTp.length ? ` 仅 tools_pricing 有: ${onlyTp.join(", ")}` : ""}`]);
        }
      }
    }
  }
  // 节假日日历窗口校验（day_type 与 days_of_week 互斥；内置 peak 必须固定官方日历）。
  {
    const relP = `platforms/${code}/platform.json`;
    for (const [i, w] of (platformDoc.peak ?? []).entries()) {
      if (w?.day_type !== undefined && w?.days_of_week !== undefined) failures.push([relP, `peak[${i}] day_type 与 days_of_week 互斥`]);
      if (w?.day_type && !w?.holiday_calendar) failures.push([relP, `peak[${i}] 使用 day_type 时必须显式指定 holiday_calendar`]);
    }
  }
  // 限频策略语义校验（形状由 schema 管；这里管 schema 表达不了的 + 与词表对称）：
  // id 平台内唯一、规则至少一个条件、start/end_hour 成对、timezone 合法 IANA、
  // 规则 models 项须在本平台 models 目录（或 `前缀*` 通配且至少命中一个）、错误码语义词表。
  {
    const relP = `platforms/${code}/platform.json`;
    const seenIds = new Set();
    (platformDoc.rate_limit_policies ?? []).forEach((p, i) => {
      const at = `rate_limit_policies[${i}]`;
      if (seenIds.has(p?.id)) failures.push([relP, `${at}.id 重复: ${p.id}`]);
      seenIds.add(p?.id);
      (p?.rules ?? []).forEach((r, j) => {
        const rat = `${at}.rules[${j}]`;
        const models = Array.isArray(r?.models) ? r.models : [];
        const hasTime = r?.start_hour !== undefined || r?.end_hour !== undefined || r?.days_of_week !== undefined || r?.day_type !== undefined;
        if (r?.day_type !== undefined && r?.days_of_week !== undefined) failures.push([relP, `${rat} day_type 与 days_of_week 互斥`]);
        if (models.length === 0 && !hasTime) failures.push([relP, `${rat} 至少一个条件（models 非空，或带 start_hour/end_hour/days_of_week/day_type）`]);
        if ((r?.start_hour === undefined) !== (r?.end_hour === undefined)) failures.push([relP, `${rat} start_hour / end_hour 须成对出现`]);
        for (const m of models) {
          if (typeof m !== "string") continue;
          if (m.endsWith("*")) {
            const prefix = m.slice(0, -1);
            if (prefix === "" || prefix.includes("*")) failures.push([relP, `${rat}.models 通配只允许 \`前缀*\`（前缀非空、仅末尾一个 *）: ${m}`]);
            else if (![...idSet].some((id) => id.startsWith(prefix))) failures.push([relP, `${rat}.models 通配 ${m} 零命中（models 目录无此前缀的模型）`]);
          } else if (!idSet.has(m)) failures.push([relP, `${rat}.models 项 ${m} 不在 models 目录`]);
        }
        if (r?.timezone !== undefined) {
          try { new Intl.DateTimeFormat("en-US", { timeZone: r.timezone }); }
          catch { failures.push([relP, `${rat} timezone 不是合法 IANA 名: ${r.timezone}`]); }
        }
      });
    });
    for (const [k, v] of Object.entries(platformDoc.rate_limit_error_codes ?? {})) {
      if (!RATE_LIMIT_CODE_VOCAB.has(v)) failures.push([relP, `rate_limit_error_codes[${k}] 码义词表外: ${v}`]);
    }
  }
  const refs = new Set();
  // 槽位值是有序列表（形状由 schema 硬错）；非数组旧形态已被 schema 报，这里只展平数组。
  const slotIds = new Set();
  for (const branch of Object.values(platformDoc.models ?? {})) {
    for (const v of Object.values(branch ?? {})) {
      for (const id of Array.isArray(v) ? v : []) { refs.add(id); slotIds.add(id); }
    }
  }
  // 不变量：model_list.default ⊇ models 各分支展平后的值集
  const listed = new Set(platformDoc.model_list?.default ?? []);
  const notListed = [...slotIds].filter((id) => !listed.has(id));
  if (notListed.length) {
    failures.push([`platforms/${code}/platform.json`, `models 槽位值不在 model_list.default 内: ${notListed.join(", ")}`]);
  }
  // 其他平台的历史缺口暂为警告，修齐后应升级为硬错误。
  const unlistedModels = [...idSet].filter((id) => !listed.has(id)).sort();
  if (unlistedModels.length) {
    const msg = `models 目录有 ${unlistedModels.length} 个 model id 不在 model_list.default: ${unlistedModels.join(", ")}`;
    if (code === "opencode_zen") failures.push([`platforms/${code}/platform.json`, msg]);
    else warnings.push(`platforms/${code}: ${msg}`);
  }
  for (const branch of Object.values(platformDoc.model_list ?? {})) {
    for (const id of branch ?? []) refs.add(id);
  }
  const missing = [...refs].filter((id) => !idSet.has(id));
  if (missing.length) {
    const msg = `引用 ${missing.length} 个 model id 无对应文件: ${missing.slice(0, 5).join(", ")}${missing.length > 5 ? " …" : ""}`;
    // 豁免平台且整个平台没有 models 目录 → warning；有目录缺文件、或非豁免平台缺目录 → 硬错
    if (EXEMPT_NO_MODELS.has(code) && diskSet.size === 0 && !strict) warnings.push(`platforms/${code}: ${msg}`);
    else failures.push([`platforms/${code}/platform.json`, msg]);
  }
}

// ④ pricing_only 条目（纯协议豁免，现应为空）：模型文件 schema 校验 + 盘上/声明零差集。
// 2026-08-28 前这批文件完全绕过 models 完整性检查。
for (const entry of indexDoc.pricing_only ?? []) {
  const code = entry.code;
  const modelsDir = join(registryDir, "platforms", code, "models");
  const disk = [];
  if (statSync(modelsDir, { throwIfNoEntry: false })?.isDirectory()) {
    walkModels(modelsDir, `platforms/${code}/models`, "", disk);
  }
  const diskSet = new Set(disk);
  const declared = new Set((entry.models ?? []).map((f) => f.replace(/\.json$/, "")));
  for (const f of declared) {
    if (!diskSet.has(f)) failures.push([`index.json[pricing_only:${code}]`, `声明的 ${f}.json 磁盘上不存在`]);
  }
  for (const f of diskSet) {
    if (!declared.has(f)) failures.push([`platforms/${code}/models`, `${f}.json 未登记进 index.json pricing_only 清单`]);
  }
}

// ⑤ schema 自检：schema/ 三个文件的每个字段（properties 下每个子 schema）都必须带 description，
// 且首 token 必须是【必填】/【可选】，与所在对象的 required 数组一致（票 #18）。
// schema 是 registry 的字段说明书（CLAUDE.md 引用），漏 description 或前缀错标对新维护者是黑盒。
// walk 递归嵌套 object properties + items + additionalProperties（旧版漏嵌套 object，endpoints.default
// 等字段的 description 检查从未生效——2026-08-29 票 #18 修复）。
const REQUIRED_PREFIX = "【必填】";
const OPTIONAL_PREFIX = "【可选】";
const PREFIX_RE = /^(【必填】|【可选】)/;
for (const f of ["index.schema.json", "platform.schema.json", "model.schema.json"]) {
  const doc = JSON.parse(readFileSync(join(schemaDir, f), "utf8"));
  const miss = [];
  const walk = (node, path) => {
    if (!node || typeof node !== "object" || Array.isArray(node)) return;
    const props = node.properties;
    if (props) {
      const req = new Set(node.required || []);
      for (const [k, v] of Object.entries(props)) {
        if (v && typeof v === "object") {
          if (v.description === undefined) miss.push([path + k, "缺 description（每个字段必须存在 description）"]);
          else if (typeof v.description === "string") {
            const want = req.has(k) ? REQUIRED_PREFIX : OPTIONAL_PREFIX;
            if (!v.description.startsWith(want)) {
              miss.push([path + k, `description 前缀应为 ${want}，实际是 ${v.description.slice(0, 12)}`]);
            }
          }
        }
        walk(v, `${path}${k}.`);
      }
    }
    walk(node.items, `${path}items.`);
    walk(node.additionalProperties, `${path}ap.`);
  };
  walk(doc, "");
  for (const [m, msg] of miss) failures.push([`schema/${f}`, `字段 ${m} ${msg}`]);
}

// ⑥ canonical 身份折叠组唯一（2026-09-22 registry-data-governance 票 02/03）：
// 折叠键 = 去 vendor 前缀（`/` 后主体）+ 小写 + `.`/`_` 折叠成 `-`。
// 同一折叠组内出现多个不同字面 canonical = 身份冲突（如 glm-5.2 / GLM-5.2），
// 硬错；修冲突时全组统一取官方拼写（规范见 schema/README.md「canonical_model 归一规范」）。
const foldKey = (c) => c.slice(c.lastIndexOf("/") + 1).toLowerCase().replaceAll(".", "-").replaceAll("_", "-");
const foldGroups = new Map();
for (const m of modelMeta) {
  if (!m.canon) continue;
  const k = foldKey(m.canon);
  if (!foldGroups.has(k)) foldGroups.set(k, new Map());
  const g = foldGroups.get(k);
  g.set(m.canon, (g.get(m.canon) ?? 0) + 1);
}
for (const [k, g] of foldGroups) {
  if (g.size > 1) {
    failures.push([`canonical:${k}`, `身份冲突：${g.size} 种拼写并存 ${[...g.keys()].join(" | ")}，应统一为官方拼写`]);
  }
}

// ⑦ 同 canonical 的 family/version 必须一致（票 04）：canonical 是跨平台聚合键，
// 同一 canonical 的元数据分裂即身份漂移（如 glm 条目一处 family=glm、另一处 family=zhipu）。
const metaByCanon = new Map();
for (const m of modelMeta) {
  if (!m.canon) continue;
  if (!metaByCanon.has(m.canon)) metaByCanon.set(m.canon, new Map());
  const g = metaByCanon.get(m.canon);
  for (const key of ["family", "version"]) {
    const v = m[key];
    if (v === null) continue;
    if (!g.has(key)) g.set(key, v);
    else if (g.get(key) !== v) {
      failures.push([
        m.file,
        `canonical "${m.canon}" 的 ${key} 分裂：${JSON.stringify(g.get(key))} vs ${JSON.stringify(v)}`
      ]);
    }
  }
}

// ⑧ predecessor 指向 canonical_model（票 03）：必须全库可解析，且链不得成环。
const canonSet = new Set(modelMeta.filter((m) => m.canon).map((m) => m.canon));
const predByCanon = new Map();
for (const m of modelMeta) {
  if (m.canon && m.pred && !predByCanon.has(m.canon)) predByCanon.set(m.canon, m.pred);
}
for (const m of modelMeta) {
  if (m.pred && !canonSet.has(m.pred)) failures.push([m.file, `predecessor "${m.pred}" 不是全库任何 canonical_model`]);
}
for (const start of predByCanon.keys()) {
  const seen = new Set([start]);
  let cur = predByCanon.get(start);
  while (cur && predByCanon.has(cur)) {
    if (seen.has(cur)) {
      failures.push([`predecessor:${start}`, `版本链成环：${start} → … → ${cur}`]);
      break;
    }
    seen.add(cur);
    cur = predByCanon.get(cur);
  }
}

// ⑨ 数值字面保真（2026-09-23 复盘）：对工作区有改动的 registry JSON，数值集合与 HEAD 完全相等
// 但字面写法不同 = JSON round-trip 指纹（2e-06 被重写成 0.000002，值等字面漂移），硬错。
// 批量改数据必须文本级插入/替换（同 bump-registry-last-updated.mjs 约束）。无 diff / 非 git 环境跳过。
const NUMBER_RE = /-?\d+(?:\.\d+)?(?:[eE][-+]?\d+)?/g;
// 字符串值内也含数字（version "1"→"001"、快照日期），合法文本级编辑会命中
// NUMBER_RE——比对前剥掉字符串字面，只看数值位置的 token（真指纹 2e-06→0.000002 仍能抓）。
const stripStrings = (text) => text.replace(/"(?:[^"\\]|\\.)*"/g, '""');
function numericMultiset(text) {
  return JSON.stringify((stripStrings(text).match(NUMBER_RE) ?? []).map(Number).sort((a, b) => a - b));
}
function literalMultiset(text) {
  return JSON.stringify((stripStrings(text).match(NUMBER_RE) ?? []).sort());
}
try {
  const changed = execFileSync("git", ["diff", "--name-only", "--", registryDir], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] })
    .trim()
    .split("\n")
    .filter((f) => f && f.endsWith(".json"));
  for (const rel of changed) {
    const p = join(registryDir, rel.slice("src-tauri/defaults/registry/".length));
    let head;
    try {
      head = execFileSync("git", ["show", `HEAD:${rel}`], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] });
    } catch {
      continue; // 新文件无基线
    }
    // 2026-09-25 修正误报：纯字符串字段插入（family/version 字符串含数字）也会让全文不等，
    // 旧条件（值集合相等 && 全文不同）把所有合法文本级插入都判成指纹。真指纹是
    // 「值集合相等 && 数字字面 token 集合变化」（1e-06 被重写成 0.000002）。
    if (numericMultiset(readFileSync(p, "utf8")) === numericMultiset(head) && literalMultiset(readFileSync(p, "utf8")) !== literalMultiset(head)) {
      failures.push([rel, "数值与 HEAD 完全相等但字面不同：JSON round-trip 指纹（科学计数法漂移），批量改数据须文本级编辑"]);
    }
  }
} catch {
  /* 非 git 环境（fixture 目录）跳过 */
}

// ⑩ 覆盖率统计（2026-09-23 registry 数据对齐循环门禁基建）：只报数不拦截——
// 硬阈值随补数轮次逐步挂（AIDOG_REGISTRY_COVERAGE_MIN=90 表示四必补字段覆盖率
// 全部 ≥90% 才算过，低于则按缺最低的字段报错）。必补四字段 family/version/
// capabilities/context_window；thinking_*/predecessor/display_name 仅尽力，不进门禁。
const MUST_FIELDS = {
  family: (m) => typeof m.family === "string" && m.family !== "",
  version: (m) => typeof m.version === "string" && m.version !== "",
  capabilities: (m) => m.capabilities,
  context_window: (m) => typeof m.contextWindow === "number",
};
const BONUS_FIELDS = {
  thinking_supported: (m) => m.thinking,
  thinking_toggleable: (m) => m.thinkingToggle,
  predecessor: (m) => typeof m.pred === "string" && m.pred !== "",
  display_name: (m) => m.displayName,
};
const total = modelMeta.length;
const covLine = (name, ok) =>
  `  ${name}: ${(((modelMeta.filter(ok).length) / total) * 100).toFixed(1)}%`;
console.log(`覆盖率统计：${total} 条模型条目`);
for (const [name, ok] of Object.entries(MUST_FIELDS)) console.log(covLine(name, ok));
for (const [name, ok] of Object.entries(BONUS_FIELDS)) console.log(covLine(name, ok));
// per-platform 缺失数（必补四字段合计），降序——补数循环按这张表选下一平台
const missByPlatform = new Map();
for (const m of modelMeta) {
  const missing = Object.values(MUST_FIELDS).filter((ok) => !ok(m)).length;
  if (missing > 0) missByPlatform.set(m.platform, (missByPlatform.get(m.platform) ?? 0) + missing);
}
const ranked = [...missByPlatform.entries()].sort((a, b) => b[1] - a[1]);
if (ranked.length) {
  console.log(`平台缺失排名（必补字段缺失格子数，降序，前 20）：`);
  for (const [code, n] of ranked.slice(0, 20)) console.log(`  ${code}: ${n}`);
}
const covMin = Number(process.env.AIDOG_REGISTRY_COVERAGE_MIN);
if (Number.isFinite(covMin) && covMin > 0) {
  for (const [name, ok] of Object.entries(MUST_FIELDS)) {
    const pct = (modelMeta.filter(ok).length / total) * 100;
    if (pct < covMin) failures.push(["coverage", `必补字段 ${name} 覆盖率 ${pct.toFixed(1)}% < 门禁 ${covMin}%`]);
  }
}

// ⑪ token 语义护栏：context_window 不得小于 max_input_tokens；默认 warning，
// AIDOG_REGISTRY_SEMANTIC_STRICT=1 升级为失败。历史镜像存在平台实际限制差异，
// 先提示再逐平台取证，避免把合法平台限制误判成全局硬错。
if (warnings.length) {
  console.log(`registry warning：${warnings.length} 项`);
  for (const w of warnings) console.log(`  ${w}`);
}
if (failures.length) {
  console.error(`registry 校验失败：${failures.length} 处 / ${checked} 个文件`);
  for (const [file, msg] of failures) console.error(`  ${file}: ${msg}`);
  process.exit(1);
}
console.log(`registry schema 校验通过：${checked} 个文件（1 index + platforms + models）`);
if (semanticWarnings.length) {
  console.log(`registry semantic warning：${semanticWarnings.length} 个模型的 context_window 小于 max_input_tokens（AIDOG_REGISTRY_SEMANTIC_STRICT=1 时报错）`);
  for (const warning of semanticWarnings) console.log(`  ${warning}`);
}
