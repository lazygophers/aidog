"""run.sh 的主体：构建两边 -> 验符号 -> 灌配置 -> 两边交替实测 -> results.md。只用标准库。"""
import json, os, re, shutil, signal, socket, statistics, subprocess, sys, time, traceback, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(HERE + "/../../..")
OUT, SMOKE = sys.argv[1], "--smoke" in sys.argv[2:]
TMP = REPO + "/.tmp/go-24"
RUST_REF, GO_REF = "v0.1.22", "16a3d170c"
PROXY, MOCK = 19894, 18904
assert 9890 not in (PROXY, MOCK), "port 9890 belongs to the user's live AiDog"
DEADLINE_S = int(os.environ.get("GO24_DEADLINE_S") or (900 if SMOKE else 3 * 3600))
ISO = f"/tmp/aidog-perf-go24-{int(time.time())}"
# 只放行回环（同 tools/parity 的 loopbackOnly）
SANDBOX = '(version 1)(allow default)(deny network-outbound)(allow network-outbound (remote ip "localhost:*"))(allow network-outbound (remote unix-socket))'
PATHS = {"pass": ("perf-pass", "messages", "anthropic -> anthropic 透传"), "conv": ("perf-conv", "chat", "anthropic -> openai 协议转换")}
if SMOKE:
    P = dict(rounds=1, idle=3, settle=2, warm=1, cpu_n=4, cpu_c=4, lat_n=2, wave_n=3, wave_c=3, ramp="100ms", delay=200, after=3)
else:
    P = dict(rounds=3, idle=60, settle=5, warm=50, cpu_n=2000, cpu_c=4, lat_n=500, wave_n=1000, wave_c=1000, ramp="3s", delay=1000, after=60)
ENV = {k: v for k, v in os.environ.items() if not k.lower().endswith("_proxy")}
ENV.update(MISE_OFFLINE="1", MISE_EXEC_AUTO_INSTALL="0")  # mise shim 不联网、不自动装
HTTP = urllib.request.build_opener(urllib.request.ProxyHandler({}))
LIVE, NOTES, RAW, BUILD = {}, [], [], {}


class Timeout(BaseException):
    pass


def on_signal(sig, _):
    raise Timeout(f"墙钟 deadline {DEADLINE_S}s 到" if sig == signal.SIGALRM else f"收到信号 {sig}")


def log(msg):
    line = f"{time.strftime('%F %T')} {msg}"
    print(line, flush=True)
    with open(OUT + "/run.log", "a") as f:
        f.write(line + "\n")


def ps(*args):
    return subprocess.run(["/bin/ps", *args], capture_output=True, text=True).stdout.strip()


def start(name, cmd, token, logfile, env=ENV, cwd=None, home=None):
    with open(logfile, "a") as f:
        p = subprocess.Popen(cmd, env=env, cwd=cwd, stdout=f, stderr=f, start_new_session=True)
    pidfile = f"{OUT}/pids/{name}.pid"
    with open(pidfile, "w") as f:
        f.write(str(p.pid))
    LIVE[name] = (p, token, home, pidfile)
    return p


def stop(name):
    p, token, home, pidfile = LIVE.pop(name)
    if p.poll() is None:
        cmd = ps("-o", "command=", "-p", str(p.pid))
        ok = token in cmd and (home is None or f"HOME={home}" in ps("eww", "-o", "command=", "-p", str(p.pid)).split())
        if not ok and p.poll() is None:
            log(f"WARN 不停 {name} pid {p.pid}：身份核对不过 cmd={cmd!r}")
            return
        for sig in (signal.SIGTERM, signal.SIGKILL):
            try:
                os.killpg(p.pid, sig)
                p.wait(20)
                break
            except ProcessLookupError:
                break
            except subprocess.TimeoutExpired:
                log(f"WARN {name} 未响应 {sig.name}")
    os.remove(pidfile)


def run(name, cmd, token, logfile, **kw):
    """前台跑一条命令（独立进程组，超时可整组停掉），返回耗时秒。"""
    log(f"{name}: {' '.join(cmd)}  (log {logfile})")
    t0 = time.monotonic()
    p = start(name, cmd, token, logfile, **kw)
    rc = p.wait()
    took = time.monotonic() - t0
    stop(name)
    log(f"{name}: EXIT={rc} {took:.2f}s")
    if rc:
        raise RuntimeError(f"{name} EXIT={rc}，见 {logfile}")
    return took


def export(ref, dst):
    shutil.rmtree(dst, ignore_errors=True)
    os.makedirs(dst)
    run("export", ["bash", "-c", 'set -o pipefail; git -C "$1" archive "$2" | tar -x -C "$3"', "export", REPO, ref, dst], "export", OUT + "/logs/export.log")


def build():
    bins = OUT + "/bin"
    os.makedirs(bins, exist_ok=True)
    gosrc = TMP + ("/smoke/go-src" if SMOKE else "/go-src")
    export(GO_REF, gosrc)
    genv = dict(ENV, CGO_ENABLED="1", GOPROXY="off", GOSUMDB="off", GOTOOLCHAIN="local", GOFLAGS="-mod=readonly")
    if not SMOKE:
        genv["GOCACHE"] = TMP + "/gocache"
        shutil.rmtree(genv["GOCACHE"], ignore_errors=True)
    took = run("build-go", ["go", "build", "-p", "1", "-ldflags=-w", "-o", bins + "/go-kernel", "./cmd/aidog-kernel"], "go", OUT + "/logs/build-go.log", env=genv, cwd=gosrc)
    BUILD["go_s"] = took
    BUILD["go_full"] = not SMOKE
    # 压测客户端与读库工具放进导出树里编（verify 要 import internal/db），不计编译耗时
    os.makedirs(gosrc + "/perfcmd")
    for tool in ("load", "verify"):
        shutil.copy(f"{HERE}/{tool}.go", f"{gosrc}/perfcmd/{tool}.go")
        run("build-" + tool, ["go", "build", "-o", f"{bins}/{tool}", f"perfcmd/{tool}.go"], "go", OUT + "/logs/build-tools.log", env=genv, cwd=gosrc)

    if SMOKE:
        shutil.copy(REPO + "/.worktrees/.target/debug/aidog-kernel", bins + "/rust-kernel")
        NOTES.append("冒烟模式：Rust 用现有 debug 内核，未做 release 构建，编译耗时与性能数字都不作数")
        return
    src = TMP + "/rust-src"
    export(RUST_REF, src)
    target = REPO + "/.worktrees/.target"
    if os.path.exists(target + "/release"):
        target = TMP + "/rust-target"
        shutil.rmtree(target, ignore_errors=True)
        NOTES.append(f".worktrees/.target/release 已存在，为保证完整编译改用全新目录 {target}")
    lock = "/tmp/aidog-cargo.lock"
    while True:
        try:
            os.mkdir(lock)
            break
        except FileExistsError:
            log(f"等 {lock}")
            time.sleep(30)
    try:
        # 绕过 mise shim，直接用 rustup 的工具链目录
        cargo = subprocess.run([os.path.expanduser("~/.cargo/bin/rustup"), "which", "cargo"], capture_output=True, text=True, check=True, env=ENV).stdout.strip()
        log(f"cargo: {cargo}")
        renv = dict(ENV, CARGO_TARGET_DIR=target, CARGO_BUILD_JOBS="1", PATH=os.path.dirname(cargo) + os.pathsep + ENV["PATH"])
        BUILD["rust_s"] = run("build-rust", ["cargo", "build", "--release", "--locked", "--offline", "-p", "aidog_kernel"], "cargo", OUT + "/logs/build-rust.log", env=renv, cwd=src + "/src-tauri")
        shutil.copy(target + "/release/aidog-kernel", bins + "/rust-kernel")
    finally:
        os.rmdir(lock)


def check_symbols():
    # ponytail: 直接在二进制字节里找串，等价于 strings | grep
    want = {"go": [b"main.applyDefaultMemLimit", b"GOMEMLIMIT"], "rust": [b"AIDOG_DB_MASTER_KEY_FILE"]}
    for t, needles in want.items():
        with open(f"{OUT}/bin/{t}-kernel", "rb") as f:
            data = f.read()
        for n in needles:
            c = data.count(n)
            log(f"符号 {t}-kernel {n.decode()!r}: {c} 处")
            if not c:
                raise RuntimeError(f"{t}-kernel 缺符号 {n.decode()}，构建来源不对")
    if not SMOKE:
        v = subprocess.run([OUT + "/bin/rust-kernel", "--version"], capture_output=True, text=True, env=dict(ENV, HOME=ISO), timeout=30).stdout.strip()
        log(f"rust-kernel --version: {v}")
        if RUST_REF[1:] not in v:
            raise RuntimeError(f"rust-kernel 版本不是 {RUST_REF}: {v}")


def port_open(port):
    with socket.socket() as s:
        return s.connect_ex(("127.0.0.1", port)) == 0


def wait_port(port, name, t=120):
    end = time.monotonic() + t
    while not port_open(port):
        if LIVE[name][0].poll() is not None or time.monotonic() > end:
            raise RuntimeError(f"{name} 未监听 {port}")
        time.sleep(0.2)


def mock_up(delay):
    assert not port_open(MOCK), f"端口 {MOCK} 被占用"
    start("mock", ["node", REPO + "/scripts/perf/mock_upstream.mjs"], "mock_upstream.mjs", OUT + "/logs/mock.log", env=dict(ENV, MOCK_PORT=str(MOCK), CHUNKS="20", DELAY_MS=str(delay)))
    wait_port(MOCK, "mock")


def kernel_up(target, home, extra=()):
    assert not port_open(PROXY), f"端口 {PROXY} 被占用"
    exe = f"{OUT}/bin/{target}-kernel"
    env = dict(ENV, HOME=home, AIDOG_DB_MASTER_KEY_FILE=home + "/.aidog/master.key", AIDOG_UI_DIR=home)
    env.pop("GOMEMLIMIT", None)  # 复测按内置默认 150MiB
    env.pop("GOGC", None)
    p = start("kernel", ["/usr/bin/sandbox-exec", "-p", SANDBOX, exe, *extra], exe, f"{OUT}/logs/kernel-{target}.log", env=env, cwd=home, home=home)
    wait_port(PROXY, "kernel")
    return p.pid


def seed():
    """用 Rust 内核灌一份配置，停掉后整个 .aidog 当模板，两边各拷一份。"""
    home = ISO + "/seed"
    os.makedirs(home + "/.aidog")
    with open(home + "/.aidog/proxy_settings.json", "w") as f:
        json.dump({"port": PROXY, "autostart": True, "bind_lan": False}, f)
    mock_up(0)
    kernel_up("rust", home, ["--ui"])
    run("seed", ["bash", REPO + "/scripts/perf/seed.sh"], "seed.sh", OUT + "/logs/seed.log",
        env=dict(ENV, PERF_ID="go24", PROXY_PORT=str(PROXY), MOCK_PORT=str(MOCK), LOG_BODIES="1"))
    time.sleep(P["settle"])
    stop("kernel")
    stop("mock")


def footprint(pid):
    s = subprocess.run(["/usr/bin/footprint", "-p", str(pid), "-f", "bytes"], capture_output=True, text=True).stdout
    m = re.search(r"phys_footprint:\s*(\d+)\s*B\b", s) or re.search(r"Footprint:\s*(\d+)\s*B\b", s)
    if not m:
        raise RuntimeError("footprint 输出解析失败:\n" + s[:600])
    return round(int(m[1]) / 1024**2, 2)


def cpu_s(text):
    v = 0.0
    for part in text.replace("-", ":").split(":"):
        v = v * 60 + float(part)
    return v


assert cpu_s("1:02.50") == 62.5 and cpu_s("0:00.07") == 0.07


def load(url, key, n, c, ramp="0s", pid=None):
    cmd = [OUT + "/bin/load", "-url", url, "-key", key, "-body", OUT + "/bodies/body-280k.json", "-n", str(n), "-c", str(c), "-ramp", ramp]
    out = OUT + "/logs/load.json"
    open(out, "w").close()
    p = start("load", cmd, OUT + "/bin/load", out)
    peak = 0.0
    while p.poll() is None:
        if pid:
            peak = max(peak, footprint(pid))
        time.sleep(0.2)
    stop("load")
    with open(out) as f:
        r = json.loads(f.read().strip().splitlines()[-1])
    if r["ok"] != n:
        log(f"WARN 压测 {key} n={n} ok={r['ok']} errors={r['errors']}")
        NOTES.append(f"请求失败：{key} n={n} ok={r['ok']} errors={r['errors']}")
    return (r, peak) if pid else r


def mock_stats(reset=False):
    if reset:
        HTTP.open(urllib.request.Request(f"http://127.0.0.1:{MOCK}/stats/reset", method="POST"), timeout=5).read()
        return None
    return json.load(HTTP.open(f"http://127.0.0.1:{MOCK}/stats", timeout=5))


def measure(target, path, rnd):
    key, counter, _ = PATHS[path]
    home = f"{ISO}/{target}-{path}-{rnd}"
    shutil.copytree(ISO + "/seed/.aidog", home + "/.aidog")
    via, direct = f"http://127.0.0.1:{PROXY}/v1/messages", f"http://127.0.0.1:{MOCK}/v1/messages"
    r = {"target": target, "path": path, "round": rnd}
    log(f"实测 {target} {path} 第 {rnd + 1} 轮")
    mock_up(0)
    pid = kernel_up(target, home)
    time.sleep(P["idle"])
    r["idle_mb"] = footprint(pid)
    load(via, key, P["warm"], min(P["cpu_c"], P["warm"]))
    time.sleep(P["settle"])
    c0 = cpu_s(ps("-o", "time=", "-p", str(pid)))
    r["cpu_load"] = load(via, key, P["cpu_n"], P["cpu_c"])
    time.sleep(P["settle"])  # 日志异步写库的 CPU 也计入
    r["cpu_ms_per_req"] = round((cpu_s(ps("-o", "time=", "-p", str(pid))) - c0) * 1000 / P["cpu_n"], 3)
    r["direct"] = load(direct, key, P["lat_n"], 1)
    r["via"] = load(via, key, P["lat_n"], 1)
    r["added_first_ms"] = round(r["via"]["first_ms"]["p50"] - r["direct"]["first_ms"]["p50"], 3)
    st = mock_stats()
    other = "chat" if counter == "messages" else "messages"
    # direct 直打假上游的 /v1/messages，记在 messages 里
    r["mock_fast"] = {"got": st[counter] - (P["lat_n"] if counter == "messages" else 0), "want": P["warm"] + P["cpu_n"] + P["lat_n"],
                      "other": st[other] - (P["lat_n"] if other == "messages" else 0)}
    stop("mock")
    mock_up(P["delay"])
    mock_stats(reset=True)
    r["wave"], peak = load(via, key, P["wave_n"], P["wave_c"], P["ramp"], pid)
    r["wave_peak_mb"] = max(peak, footprint(pid))
    r["mock_wave"] = {"got": mock_stats()[counter], "want": P["wave_n"]}
    time.sleep(P["after"])
    r["after_mb"] = footprint(pid)
    stop("kernel")
    stop("mock")
    v = subprocess.run([OUT + "/bin/verify", key], capture_output=True, text=True, timeout=300,
                       env=dict(ENV, HOME=home, AIDOG_DB_MASTER_KEY_FILE=home + "/.aidog/master.key"))
    if v.returncode:
        raise RuntimeError("读 log.db 失败: " + v.stderr)
    r["db"] = json.loads(v.stdout)
    want_rows = P["warm"] + P["cpu_n"] + P["lat_n"] + P["wave_n"]
    log(f"核对 {target} {path}: 假上游 {r['mock_fast']} {r['mock_wave']}  log.db {r['db']} (应 {want_rows} 行)")
    for k in ("mock_fast", "mock_wave"):
        if r[k]["got"] != r[k]["want"] or r[k].get("other"):
            NOTES.append(f"假上游计数不符 {target} {path} 第{rnd + 1}轮 {k}: {r[k]}")
    if r["db"]["ok_rows"] != want_rows:
        NOTES.append(f"log.db 成功行数不符 {target} {path} 第{rnd + 1}轮: {r['db']['ok_rows']} != {want_rows}")
    if not r["db"]["latest"].get("input_tokens"):
        NOTES.append(f"log.db 最新行没有 token 计数 {target} {path} 第{rnd + 1}轮")
    RAW.append(r)
    with open(OUT + "/raw.jsonl", "a") as f:
        f.write(json.dumps(r, ensure_ascii=False) + "\n")
    shutil.rmtree(home)


def med(target, field, path=None):
    v = [r[field] for r in RAW if r["target"] == target and (path is None or r["path"] == path)]
    return statistics.median(v) if v else None


def row(name, rust, go, limit, met):
    if rust is None or go is None:
        return f"| {name} | {rust} | {go} | - | {limit} | 无数据 |"
    ratio = f"{go / rust:.2f}" if rust > 0 else "不可比 (Rust <= 0)"
    verdict = ("是" if met(rust, go) else "否") if rust > 0 else "无法判定"
    return f"| {name} | {rust:.3f} | {go:.3f} | {ratio} | {limit} | {verdict} |"


def report(error):
    le = lambda k: (lambda r, g: g <= r * k)
    lines = ["# 转发整块性能复测结果" + ("（冒烟，数字不作数）" if SMOKE else ""), "",
             f"状态：{'完成' if not error else '未完成：' + error}",
             f"被测：Rust {'现有 debug 内核' if SMOKE else RUST_REF + ' release'}；Go {GO_REF}（-ldflags=-w，GOMEMLIMIT 未设，内置 150MiB）", "",
             "## 逐条比较（多轮取中位数）", "", "| 项 | Rust | Go | Go/Rust | 达标线 | 满足 |", "|---|---|---|---|---|---|",
             row("空闲内存 MiB", med("rust", "idle_mb"), med("go", "idle_mb"), "Go <= Rust", le(1))]
    for p, (_, _, label) in PATHS.items():
        lines += [
            row(f"{P['wave_c']} 并发峰值内存 MiB（{label}）", med("rust", "wave_peak_mb", p), med("go", "wave_peak_mb", p), "Go <= Rust", le(1)),
            row(f"每请求 CPU ms（{label}）", med("rust", "cpu_ms_per_req", p), med("go", "cpu_ms_per_req", p), "<= 150%", le(1.5)),
            row(f"首字延迟增量 p50 ms（{label}）", med("rust", "added_first_ms", p), med("go", "added_first_ms", p), "<= 150%", le(1.5))]
    lines.append(row("完整编译时间 s（单任务）", BUILD.get("rust_s"), BUILD.get("go_s"), "Go < Rust", lambda r, g: g < r))
    lines += ["", "忙完后回落内存（记录项，无达标线）：" + "；".join(
        f"{p} Rust {med('rust', 'after_mb', p)} MiB / Go {med('go', 'after_mb', p)} MiB" for p in PATHS) + f"（压测结束后 {P['after']}s）",
        "", "## 异常与说明", ""] + ([f"- {n}" for n in NOTES] or ["- 无"])
    lines += ["", "## 负载参数", "",
              f"- 轮数 {P['rounds']}，Rust 与 Go 交替先后，不同时跑；每轮每条路径各起一个全新内核与数据副本",
              "- 请求体 280 KB Claude Code 形状（scripts/perf/gen_bodies.mjs），全部流式；上游 20 个增量块；请求/上游原始日志开启，库加密",
              f"- 空闲：启动后 {P['idle']}s 取 phys_footprint",
              f"- CPU：预热 {P['warm']}，再 {P['cpu_n']} 个请求、并发 {P['cpu_c']}，上游块间隔 0",
              f"- 首字延迟增量：并发 1，直连与经内核各 {P['lat_n']} 个请求的首字节 p50 之差",
              f"- 并发：{P['wave_n']} 个请求、并发 {P['wave_c']}、{P['ramp']} 内放出、块间隔 {P['delay']}ms",
              "- 预计总时长约 55 分钟（deadline 3 小时）；整机内存峰值估计 <= 6 GiB（Rust release 链接阶段，未实测）",
              "", f"原始数据：{OUT}/raw.jsonl；日志：{OUT}/run.log、{OUT}/logs/", ""]
    with open(OUT + "/results.md", "w") as f:
        f.write("\n".join(lines))


def main():
    for d in ("logs", "pids", "bodies"):
        shutil.rmtree(f"{OUT}/{d}", ignore_errors=True)
        os.makedirs(f"{OUT}/{d}")
    open(OUT + "/raw.jsonl", "w").close()
    os.makedirs(ISO)
    for s in (signal.SIGALRM, signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(s, on_signal)
    signal.alarm(DEADLINE_S)
    error = ""
    try:
        log(f"开始 smoke={SMOKE} deadline={DEADLINE_S}s ISO={ISO} 参数={P}")
        build()
        check_symbols()
        run("bodies", ["node", REPO + "/scripts/perf/gen_bodies.mjs", OUT + "/bodies"], "gen_bodies", OUT + "/logs/bodies.log")
        seed()
        for rnd in range(P["rounds"]):
            for path in PATHS:
                for target in ("rust", "go") if rnd % 2 == 0 else ("go", "rust"):
                    measure(target, path, rnd)
    except BaseException as e:
        error = f"{'超时/中断' if isinstance(e, Timeout) else type(e).__name__}: {e}"
        log("FAILED " + error)
        log(traceback.format_exc())
    finally:
        signal.alarm(0)
        for name in list(LIVE):
            stop(name)
        shutil.rmtree(ISO, ignore_errors=True)
        report(error)
        log(f"结果 {OUT}/results.md")
    sys.exit(1 if error else 0)


main()
