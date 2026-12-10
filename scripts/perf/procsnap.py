#!/usr/bin/env python3
"""进程快照：责任归属 + proc_pid_rusage 微秒级 CPU + 启动标识。

用法: procsnap.py <根pid>[,<根pid>...] [--helpers <助手pid>[,<助手pid>...]]
输出: 单个 JSON 对象 {"procs": [{pid, cpu_us, start_abstime_ns, comm, role}, ...]}
收编规则（收紧版，spec 候选 3）：
  - 根 = 监听端口所属 PID（由调用方经 lsof 取得，自带启动标识防 PID 复用）
  - 计入 = 根自身 + responsibility_get_pid_responsible_for_pid(pid) ∈ 根集合
  - 不按进程名匹配、不做后代扩散——避免误抓无关系统进程
"""
import ctypes, json, subprocess, sys

libc = ctypes.CDLL("/usr/lib/libSystem.B.dylib")
libc.responsibility_get_pid_responsible_for_pid.restype = ctypes.c_int
libc.responsibility_get_pid_responsible_for_pid.argtypes = [ctypes.c_int]
libc.proc_pid_rusage.restype = ctypes.c_int
libc.proc_pid_rusage.argtypes = [ctypes.c_int, ctypes.c_int, ctypes.c_void_p]
libc.mach_timebase_info.restype = ctypes.c_int
libc.mach_timebase_info.argtypes = [ctypes.c_void_p]


class Timebase(ctypes.Structure):
    _fields_ = [("numer", ctypes.c_uint32), ("denom", ctypes.c_uint32)]


class RusageInfoV2(ctypes.Structure):
    _fields_ = [("uuid", ctypes.c_uint8 * 16)] + [(n, ctypes.c_uint64) for n in (
        "user_time", "system_time", "pkg_idle_wkups", "interrupt_wkups", "pageins",
        "wired_size", "resident_size", "phys_footprint", "proc_start_abstime",
        "proc_exit_abstime", "child_user_time", "child_system_time",
        "child_pkg_idle_wkups", "child_interrupt_wkups", "child_pageins",
        "child_elapsed_abstime", "diskio_bytesread", "diskio_byteswritten")]


def main():
    argv = sys.argv[1:]
    if len(argv) != 1 and not (len(argv) == 3 and argv[1] == "--helpers"):
        sys.exit("用法: procsnap.py ROOT_PIDS [--helpers HELPER_PIDS]")
    roots = {int(pid) for pid in argv[0].split(",") if pid}
    if not roots or any(pid <= 0 for pid in roots):
        sys.exit("根 PID 必须为正整数")
    targets = None
    if len(argv) == 3:
        helpers = {int(pid) for pid in argv[2].split(",") if pid}
        if any(pid <= 0 for pid in helpers):
            sys.exit("助手 PID 必须为正整数")
        targets = roots | helpers
        rows = subprocess.run(
            ["/bin/ps", "-p", ",".join(map(str, sorted(targets))), "-o", "pid=,comm="],
            capture_output=True, text=True,
        )
        if rows.returncode != 0 and (rows.returncode != 1 or rows.stderr):
            sys.exit(rows.stderr or f"ps exited {rows.returncode}")
        rows = rows.stdout
    else:
        rows = subprocess.check_output(["/bin/ps", "-axo", "pid=,comm="], text=True)
    tb = Timebase()
    libc.mach_timebase_info(ctypes.byref(tb))
    procs = []
    ru = RusageInfoV2()
    for line in rows.splitlines():
        pid_str, _, comm = line.strip().partition(" ")
        if not pid_str.isdigit():
            continue
        pid = int(pid_str)
        if targets is not None and pid not in targets:
            continue
        resp = libc.responsibility_get_pid_responsible_for_pid(pid)
        if pid not in roots and resp not in roots:
            continue
        role = "root" if pid in roots else "resp"
        if libc.proc_pid_rusage(pid, 2, ctypes.byref(ru)) != 0:
            continue  # 刚退出的进程：下一窗按集合变化作废处理
        start_ns = ru.proc_start_abstime * tb.numer / tb.denom
        cpu_us = (ru.user_time + ru.system_time) * tb.numer / tb.denom / 1000
        procs.append({"pid": pid, "cpu_us": round(cpu_us, 3),
                      "start_abstime_ns": round(start_ns, 3),
                      "comm": comm.strip(), "role": role})
    procs.sort(key=lambda p: p["pid"])
    print(json.dumps({"procs": procs}))


if __name__ == "__main__":
    main()
