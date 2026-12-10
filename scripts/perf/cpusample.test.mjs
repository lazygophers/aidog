// 采样器测试：node --test scripts/perf/cpusample.test.mjs
import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { delimiter, join } from "node:path";
import { fileURLToPath } from "node:url";
import { windowFilter, inFlightFilter, computeWindow, findListenerPid, parseArgs } from "./cpusample.mjs";

const MIN = 60_000;

test("定向探针只允许隔离端口", () => {
  const args = ["--probe-socket", "/tmp/fixture.sock", "--port"];
  assert.throws(() => parseArgs([...args, "9890"]), /requires an isolated port/);
  assert.throws(() => parseArgs([...args, "0"]), /requires an isolated port/);
  assert.equal(parseArgs([...args, "29890"]).probeSocket, "/tmp/fixture.sock");
});

test("窗口过滤：snake_case 键、两端含闭且相邻窗不重叠", () => {
  const f1 = windowFilter(1000);
  assert.deepEqual(f1, { time_start: 1000, time_end: 1000 + MIN - 1 });
  const f2 = windowFilter(1000 + MIN);
  assert.equal(f2.time_start, f1.time_end + 1, "下一窗起点必须紧接上一窗终点+1ms");
});

test("在途过滤：近 5 分钟内创建、未完成状态(status=0)", () => {
  const f = inFlightFilter(10 * MIN);
  assert.equal(f.time_start, 10 * MIN - 5 * MIN);
  assert.equal(f.status, 0);
  assert.equal(f.time_end, undefined, "在途不设上界（判的是当下仍未完成）");
});

test("CPU 增量：分母用单调时钟差，60s 窗 0.6s CPU = 1%", () => {
  const prev = [{ pid: 1, cpu_us: 1_000_000, start_abstime_ns: 100 }];
  const cur = [{ pid: 1, cpu_us: 1_600_000, start_abstime_ns: 100 }];
  const r = computeWindow(prev, cur, 0n, 60n * 1_000_000_000n);
  assert.equal(r.valid, true);
  assert.equal(r.windowMs, 60_000);
  assert.equal(r.cpuDeltaSec, 0.6);
  assert.equal(r.cpuPct, 1);
});

test("CPU 略低于 0.01% 时保留原值供严格比较", () => {
  const prev = [{ pid: 1, cpu_us: 0, start_abstime_ns: 100 }];
  const cur = [{ pid: 1, cpu_us: 6_000, start_abstime_ns: 100 }];
  const result = computeWindow(prev, cur, 0n, 60_000_001_000n);
  assert.ok(result.cpuPct < 0.01, `实际值：${result.cpuPct}`);
});

test("PID 复用：同 pid 启动标识变化 → 窗口作废", () => {
  const prev = [{ pid: 7, cpu_us: 1, start_abstime_ns: 100 }];
  const cur = [{ pid: 7, cpu_us: 5, start_abstime_ns: 999 }];
  const r = computeWindow(prev, cur, 0n, BigInt(MIN) * 1_000_000n);
  assert.equal(r.valid, false);
  assert.match(r.reason, /pid-reuse/);
});

test("进程集合变化 → 窗口作废，注明 gone/born", () => {
  const prev = [{ pid: 1, cpu_us: 1, start_abstime_ns: 1 }];
  const cur = [
    { pid: 1, cpu_us: 2, start_abstime_ns: 1 },
    { pid: 2, cpu_us: 0, start_abstime_ns: 2 },
  ];
  const r = computeWindow(prev, cur, 0n, BigInt(MIN) * 1_000_000n);
  assert.equal(r.valid, false);
  assert.match(r.reason, /process-set-changed/);
  assert.match(r.reason, /born=\[2\]/);
});

test("lsof -Fp 解析：取 LISTEN 行的 pid", () => {
  const out = "p4242\nq19890\nn127.0.0.1:19890\n";
  assert.equal(findListenerPid(out), 4242);
  assert.equal(findListenerPid(""), null);
});

test("lsof 无匹配退出 1 时，CLI 记录 no-listener 并失败退出", (t) => {
  const dir = mkdtempSync(join(tmpdir(), "aidog-cpusample-"));
  t.after(() => {
    rmSync(join(dir, "lsof"), { force: true });
    rmSync(join(dir, "sample.jsonl"), { force: true });
    rmdirSync(dir);
  });
  writeFileSync(join(dir, "lsof"), "#!/bin/sh\nexit 1\n", { mode: 0o700 });
  const output = join(dir, "sample.jsonl");
  const script = fileURLToPath(new URL("./cpusample.mjs", import.meta.url));
  const result = spawnSync(process.execPath, [script, "--port", "39892", "--out", output], {
    env: { ...process.env, PATH: `${dir}${delimiter}${process.env.PATH}` },
    timeout: 5_000,
  });
  assert.ifError(result.error);
  assert.equal(result.status, 1);
  const events = readFileSync(output, "utf8").trim().split("\n").map(JSON.parse);
  assert.deepEqual(events.at(-1), { event: "fatal", reason: "no-listener", port: 39892 });
});
