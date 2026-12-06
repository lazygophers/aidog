// node --test scripts/check-registry-ratelimit.test.mjs（yarn test:registry-ratelimit）
// platform.json 的 rate_limit_policies / rate_limit_error_codes：喂坏输入 → check-registry 必须
// 非零退出且报出对应原因（断言消息，不只看退出码，避免被无关错误蒙混）。
import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { mkdtempSync as __mk, rmSync as __rm } from "node:fs";
import { tmpdir as __tmp } from "node:os";
import { explodePluginRegistry } from "./plugin-registry.mjs";

// 平台数据在插件包里：把包展开成 registry 目录当「真 registry」夹具。
const __fixture = explodePluginRegistry(__mk(join(__tmp(), "aidog-plugin-fixture-")));
process.on("exit", () => __rm(__fixture, { recursive: true, force: true }));

const here = dirname(fileURLToPath(import.meta.url));
const realDir = __fixture;
const TARGET = "kimi"; // 带 models 目录（kimi-k3 存在）

/** 临时 registry 仅包含被测平台，避免其他平台的存量问题影响限频测试。 */
function run(mutate) {
  const dir = mkdtempSync(join(tmpdir(), "aidog-reg-"));
  try {
    symlinkSync(join(realDir, "schema"), join(dir, "schema"));
    const index = JSON.parse(readFileSync(join(realDir, "index.json"), "utf8"));
    index.platforms = index.platforms.filter(({ code }) => code === TARGET);
    index.pricing_only = [];
    writeFileSync(join(dir, "index.json"), JSON.stringify(index, null, 2));
    mkdirSync(join(dir, "platforms", TARGET), { recursive: true });
    symlinkSync(join(realDir, "platforms", TARGET, "models"), join(dir, "platforms", TARGET, "models"));
    const doc = JSON.parse(readFileSync(join(realDir, "platforms", TARGET, "platform.json"), "utf8"));
    mutate(doc);
    writeFileSync(join(dir, "platforms", TARGET, "platform.json"), JSON.stringify(doc, null, 2));
    const r = spawnSync("node", [join(here, "check-registry.mjs")], {
      env: { ...process.env, AIDOG_REGISTRY_DIR: dir },
      encoding: "utf8",
    });
    return { code: r.status, out: r.stdout + r.stderr };
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

const policy = (over = {}) => ({
  id: "t1",
  label: "T1",
  source_url: "https://docs.bigmodel.cn/cn/guide/platform/equity-explain.md",
  concurrency: 5,
  rpm: 60,
  rps: 5,
  tpm: 100000,
  rules: [
    { models: ["kimi-k3"], concurrency: 20, rps: 2 },
    { start_hour: 0, end_hour: 8, timezone: "Asia/Shanghai", days_of_week: [1, 2], concurrency: 10 },
    { models: ["kimi-k3"], start_hour: 9, end_hour: 18, rpm: 5 },
  ],
  ...over,
});
const rules = (...rs) => policy({ rules: rs });
const withPolicies = (...ps) => (d) => { d.rate_limit_policies = ps; };
const bad = (mutate, re) => {
  const r = run(mutate);
  assert.notEqual(r.code, 0, r.out);
  assert.match(r.out, re);
};

test("合法策略（全字段 + 三类规则）与骨架策略（仅 id/label/source_url）通过", () => {
  const r = run(withPolicies(policy(), { id: "skeleton", label: "S", source_url: "https://docs.z.ai/x" }));
  assert.equal(r.code, 0, r.out);
});
test("peak day_type 必须互斥并显式指定官方日历", () => {
  const valid = run((d) => { d.peak = [{ start_hour: 9, end_hour: 12, multiplier: 2, day_type: "workday", holiday_calendar: "CN" }]; });
  assert.equal(valid.code, 0, valid.out);
  bad((d) => { d.peak = [{ start_hour: 9, end_hour: 12, multiplier: 2, day_type: "workday" }]; }, /必须显式指定 holiday_calendar/);
  bad((d) => { d.peak = [{ start_hour: 9, end_hour: 12, multiplier: 2, day_type: "workday", holiday_calendar: "CN", days_of_week: [1] }]; }, /day_type|days_of_week/);
});
test("缺 source_url 硬错", () => {
  const p = policy(); delete p.source_url;
  bad(withPolicies(p), /source_url/);
});
test("数字非正整数硬错（0 / 负数 / 小数 / 字符串）", () => {
  for (const v of [0, -1, 1.5, "5"]) bad(withPolicies(policy({ concurrency: v })), /rate_limit_policies.*concurrency/);
});
test("每秒调用上限在平台和模型规则中必须为正整数", () => {
  bad(withPolicies(policy({ rps: 0 })), /rate_limit_policies.*rps.*>= 1/);
  bad(withPolicies(rules({ models: ["kimi-k3"], rps: 1.5 })), /rate_limit_policies.*rps.*integer/);
});
test("策略 id 重复硬错", () => {
  bad(withPolicies(policy(), policy()), /id 重复/);
});
test("旧键 models（对象）/ windows 不再合法", () => {
  bad(withPolicies(policy({ models: { "kimi-k3": { concurrency: 1 } } })), /rate_limit_policies.*additional properties/);
  bad(withPolicies(policy({ windows: [{ start_hour: 0, end_hour: 8 }] })), /rate_limit_policies.*additional properties/);
});
test("规则没有任何条件硬错（无 models、无时段）", () => {
  bad(withPolicies(rules({ rpm: 5 })), /至少一个条件/);
  bad(withPolicies(rules({ models: [], rpm: 5 })), /至少一个条件|models/);
});
test("规则 day_type 支持工作日/节假日，且与 days_of_week 互斥", () => {
  const valid = run(withPolicies(rules({ day_type: "workday", holiday_calendar: "CN", rpm: 5 })));
  assert.equal(valid.code, 0, valid.out);
  bad(withPolicies(rules({ day_type: "workday", days_of_week: [1], rpm: 5 })), /day_type.*days_of_week|day_type/);
  bad(withPolicies(rules({ day_type: "weekend", rpm: 5 })), /day_type/);
});
test("规则时段小时越界硬错", () => {
  bad(withPolicies(rules({ start_hour: 24, end_hour: 8 })), /start_hour/);
  bad(withPolicies(rules({ start_hour: 0, end_hour: 25 })), /end_hour/);
  bad(withPolicies(rules({ start_hour: 0, end_hour: -1 })), /end_hour/);
});
test("规则 start_hour / end_hour 不成对硬错", () => {
  bad(withPolicies(rules({ start_hour: 1 })), /成对/);
  bad(withPolicies(rules({ end_hour: 8 })), /成对/);
});
test("规则 end_hour=24（当日结束）合法；只选星期合法", () => {
  const r = run(withPolicies(rules({ start_hour: 0, end_hour: 24 }, { days_of_week: [0, 6], rpm: 1 })));
  assert.equal(r.code, 0, r.out);
});
test("规则 days_of_week 越界硬错", () => {
  bad(withPolicies(rules({ start_hour: 0, end_hour: 8, days_of_week: [7] })), /days_of_week/);
});
test("规则 timezone 非法 IANA 硬错", () => {
  bad(withPolicies(rules({ start_hour: 0, end_hour: 8, timezone: "Mars/Base" })), /timezone/);
});
test("规则 models 项不在 models 目录硬错", () => {
  bad(withPolicies(rules({ models: ["zz-not-a-model"], concurrency: 1 })), /不在 models 目录/);
});
test("规则 models 通配 prefix* 命中至少一个模型合法，零命中 / 单星号硬错", () => {
  const ok = run(withPolicies(rules({ models: ["kimi-k*"], concurrency: 1 })));
  assert.equal(ok.code, 0, ok.out);
  bad(withPolicies(rules({ models: ["zz-nothing*"], concurrency: 1 })), /通配.*零命中|不在 models 目录/);
  bad(withPolicies(rules({ models: ["*"], concurrency: 1 })), /通配/);
});
test("error_codes 值不在词表硬错", () => {
  bad((d) => { d.rate_limit_error_codes = { "1302": "banana" }; }, /rate_limit_error_codes/);
});
test("error_codes 键非纯数字硬错", () => {
  bad((d) => { d.rate_limit_error_codes = { "13x2": "rate_limit" }; }, /rate_limit_error_codes/);
});
test("error_codes 合法值通过", () => {
  const r = run((d) => { d.rate_limit_error_codes = { "1302": "rate_limit", "1305": "overloaded" }; });
  assert.equal(r.code, 0, r.out);
});
