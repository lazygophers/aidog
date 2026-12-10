// 只读 CPU 采样器（spec 候选 3 修正版）：以监听端口所属 PID 为根、责任归属收编助手进程、
// proc_pid_rusage 微秒级 CPU、窗计数走 proxy_log_count_filtered 时间范围、分母用单调时钟差。
// 用法: node scripts/perf/cpusample.mjs --windows 60 --port 19890 --out <jsonl> [--pid-file <file>]
// 隔离桌面包可另传 --probe-socket <path>，只读取宿主报告的助手 PID。
import { execFile } from "node:child_process";
import { createConnection } from "node:net";
import { promisify } from "node:util";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const execFileP = promisify(execFile);
const MIN = 60_000;
const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "../..");
const PROCSNAP = path.join(REPO, "scripts/perf/procsnap.py");

// ---- 纯函数（可测）----

export function windowFilter(winStartMs) {
  // 两端含闭（build_filter_where 对 time_start/time_end 均含）；相邻窗不重叠。
  // 实证：/api/rpc 的嵌套 filter 键只反序列化 snake_case（camelCase timeStart
  // 被静默忽略、退化为整表计数），禁用票面原拟的 camelCase 键名。
  return { time_start: winStartMs, time_end: winStartMs + MIN - 1 };
}

export function inFlightFilter(nowMs) {
  // 近 5 分钟内创建且仍未完成（status_code=0，build_filter_where 对
  // status=0 走精确等值）；ProxyLogFilter 无 done 字段，状态未知窗不判
  // 空闲——在途数只记录，不做完成态推断
  return { time_start: nowMs - 5 * MIN, status: 0 };
}

export function computeWindow(prev, cur, monoPrevNs, monoCurNs) {
  const byId = (rows) => new Map(rows.map((p) => [p.pid, p]));
  const prevMap = byId(prev);
  const curMap = byId(cur);
  for (const [pid, p] of prevMap) {
    const c = curMap.get(pid);
    if (c && c.start_abstime_ns !== p.start_abstime_ns) {
      return { valid: false, reason: `pid-reuse: pid ${pid} start identity changed` };
    }
  }
  const gone = [...prevMap.keys()].filter((p) => !curMap.has(p));
  const born = [...curMap.keys()].filter((p) => !prevMap.has(p));
  if (gone.length > 0 || born.length > 0) {
    return { valid: false, reason: `process-set-changed gone=[${gone}] born=[${born}]` };
  }
  const sumUs = (rows) => rows.reduce((a, p) => a + p.cpu_us, 0);
  const deltaUs = sumUs(cur) - sumUs(prev);
  if (deltaUs < 0) {
    return { valid: false, reason: `negative-cpu-delta: ${deltaUs}µs` };
  }
  const windowMs = Number(monoCurNs - monoPrevNs) / 1e6;
  return {
    valid: true,
    windowMs: +windowMs.toFixed(3),
    cpuDeltaSec: +(deltaUs / 1e6).toFixed(6),
    // 保留原值供严格阈值比较，显示时再格式化。
    cpuPct: ((deltaUs / 1e6) / (windowMs / 1000)) * 100,
  };
}

export function findListenerPid(lsofOutput) {
  // lsof -Fp：'p' 开头行是 pid；无监听时输出为空
  const m = /^p(\d+)$/m.exec(lsofOutput);
  return m ? Number(m[1]) : null;
}

// ---- 采样主流程 ----

export function parseArgs(argv) {
  const a = { windows: 60, port: 19890 };
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--windows") a.windows = Number(argv[++i]);
    else if (argv[i] === "--port") a.port = Number(argv[++i]);
    else if (argv[i] === "--out") a.out = argv[++i];
    else if (argv[i] === "--pid-file") a.pidFile = argv[++i];
    else if (argv[i] === "--probe-socket") {
      a.probeSocket = argv[++i];
      if (!a.probeSocket || a.probeSocket.startsWith("--")) {
        throw new Error("--probe-socket requires a path");
      }
    }
  }
  if (a.probeSocket && (!Number.isInteger(a.port) || a.port <= 0 || a.port > 65_535 || a.port === 9890)) {
    throw new Error("--probe-socket requires an isolated port other than 9890");
  }
  return a;
}

export async function countRpc(port, filter) {
  const res = await fetch(`http://127.0.0.1:${port}/api/rpc/proxy_log_count_filtered`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ filter }),
  });
  const text = (await res.text()).trim();
  if (res.status !== 200) return { err: `HTTP ${res.status}: ${text.slice(0, 200)}` };
  const n = Number(text.replace(/^"|"$/g, ""));
  return Number.isFinite(n) ? { n } : { err: `unparsable: ${text.slice(0, 200)}` };
}

async function probeHelpers(probeSocket, rootPids) {
  const stat = fs.lstatSync(probeSocket);
  if (!stat.isSocket() || stat.uid !== process.getuid() || (stat.mode & 0o777) !== 0o600) {
    throw new Error("probe socket must belong to the current user and have mode 0600");
  }
  const socket = createConnection(probeSocket).setEncoding("utf8");
  socket.setTimeout(5_000, () => socket.destroy(new Error("probe socket timed out")));
  let data = "";
  for await (const chunk of socket) {
    data += chunk;
    if (data.length > 64_000) throw new Error("probe response exceeds 64000 characters");
  }
  const response = JSON.parse(data);
  if (response.error) throw new Error(`probe error: ${response.error}`);
  const helpers = new Set();
  for (const role of ["webcontent", "gpu", "networking"]) {
    const entry = response[role];
    if (!Array.isArray(entry?.pids) || entry.pids.length === 0 || !Array.isArray(entry.errors) || entry.errors.length > 0) {
      throw new Error(`missing or invalid WebKit process data: ${role}`);
    }
    for (const pid of entry.pids) {
      if (!Number.isSafeInteger(pid) || pid <= 0 || rootPids.has(pid)) {
        throw new Error(`invalid WebKit PID for ${role}`);
      }
      helpers.add(pid);
    }
  }
  return helpers;
}

export async function snapshot(rootPids, probeSocket) {
  const args = ["-I", PROCSNAP, [...rootPids].join(",")];
  const helpers = probeSocket ? await probeHelpers(probeSocket, rootPids) : null;
  if (helpers) args.push("--helpers", [...helpers].join(","));
  const { stdout } = await execFileP("/usr/bin/python3", args, { timeout: 20_000 });
  const parsed = JSON.parse(stdout);
  if (helpers && parsed.procs.length !== rootPids.size + helpers.size) {
    throw new Error("probe PID unavailable or failed responsibility check");
  }
  const monoNs = process.hrtime.bigint();
  // 单调时点取 procsnap 返回后立即读——procsnap 内部逐进程读数的耗时
  // 会让快照点滞后于调用发起，但对相邻差分是同一偏差，不影响分母口径。
  return { ...parsed, monoNs };
}

async function main() {
  const args = parseArgs(process.argv.slice(2));
  if (!args.out) {
    console.error("--out required");
    process.exit(2);
  }
  fs.mkdirSync(path.dirname(args.out), { recursive: true });
  if (args.pidFile) fs.writeFileSync(args.pidFile, String(process.pid));
  const emit = (obj) => fs.appendFileSync(args.out, JSON.stringify(obj) + "\n");

  const t0wall = Date.now();
  emit({ event: "start", t: new Date(t0wall).toISOString(), windows: args.windows, port: args.port });

  let rootPid = null;
  try {
    const { stdout } = await execFileP("lsof", ["-nP", "-iTCP:" + args.port, "-sTCP:LISTEN", "-Fp"], { timeout: 10_000 });
    rootPid = findListenerPid(stdout);
  } catch (error) {
    // lsof 以退出码 1 表示未找到匹配项。保留带诊断的执行错误。
    if (error.code !== 1 || error.stdout?.trim() !== "" || error.stderr?.trim() !== "") {
      throw error;
    }
  }
  if (!rootPid) {
    emit({ event: "fatal", reason: "no-listener", port: args.port });
    process.exitCode = 1;
    return;
  }
  emit({ event: "root", pid: rootPid });

  const takeSnapshot = () => snapshot(new Set([rootPid]), args.probeSocket);

  // 61 边界成 60 窗：t0 处先取基线快照，之后每窗边界各取一次
  let prev = await takeSnapshot();
  emit({ event: "baseline", t: new Date().toISOString(), procs: prev.procs });
  let samplerCpuMark = process.cpuUsage();
  for (let i = 1; i <= args.windows; i++) {
    const target = t0wall + i * MIN;
    const wait = target - Date.now();
    if (wait > 0) await new Promise((r) => setTimeout(r, wait));
    const snap = await takeSnapshot();
    const boundaryMs = t0wall + i * MIN;
    const rec = { event: "window", i, boundary: new Date(boundaryMs).toISOString() };

    const rootRow = snap.procs.find((p) => p.pid === rootPid);
    if (!rootRow) {
      emit({ ...rec, event: "fatal", reason: "root-gone", pid: rootPid });
      process.exitCode = 1;
      break;
    }
    Object.assign(rec, computeWindow(prev.procs, snap.procs, prev.monoNs, snap.monoNs));
    const cnt = await countRpc(args.port, windowFilter(t0wall + (i - 1) * MIN));
    if (cnt.err) rec.reqErr = cnt.err;
    else rec.reqDelta = cnt.n;
    const infl = await countRpc(args.port, inFlightFilter(boundaryMs));
    if (infl.err) rec.inFlightErr = infl.err;
    else rec.inFlight = infl.n;

    const cu = process.cpuUsage(samplerCpuMark);
    samplerCpuMark = process.cpuUsage();
    rec.samplerCpuMs = +((cu.user + cu.system) / 1000).toFixed(1);
    rec.procs = snap.procs;
    prev = snap;
    emit(rec);
  }
  emit({ event: "done", t: new Date().toISOString() });
}

if (process.argv[1] && import.meta.url === new URL(`file://${process.argv[1]}`).href) {
  main().catch((e) => {
    console.error(e);
    process.exit(1);
  });
}
