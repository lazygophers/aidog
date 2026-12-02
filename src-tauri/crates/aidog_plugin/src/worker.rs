//! 受管 worker 进程（issue #272 硬截止）。
//!
//! 进程形态 = 「仅执行该脚本」：stdin 读一份请求，跑一次 \`run_hook\`（空宿主
//! registry），stdout 回一行 JSON 信封后退出。父进程（\`run_in_worker\`）到墙钟
//! deadline 即 kill + wait 回收——预算拦不住的宿主挂死 / 原生执行由此终止。
//! 内核入口接线见 aidog_kernel main（\`--script-worker\`，初始化任何宿主状态之前）。

use std::io::{Read, Write};
use std::path::Path;
use std::time::{Duration, Instant};

use crate::runner::{
    HostRegistry, ScriptError, ScriptErrorKind, ScriptLimits, run_hook,
};

/// worker 请求（单行 JSON）。
#[derive(Debug, serde::Serialize, serde::Deserialize)]
pub struct WorkerRequest {
    pub script: String,
    #[serde(default)]
    pub input: serde_json::Value,
    #[serde(default)]
    pub instruction_budget: Option<usize>,
    /// 父进程墙钟 deadline（毫秒）。缺省 5s。
    #[serde(default)]
    pub wall_clock_ms: Option<u64>,
}

const DEFAULT_WALL_CLOCK_MS: u64 = 5_000;

/// worker 进程入口：stdin 一份请求，stdout 一行信封。永不 panic 出协议外输出。
pub fn worker_main() {
    let mut buf = String::new();
    let _ = std::io::stdin().read_to_string(&mut buf);
    let outcome: Result<serde_json::Value, ScriptError> = (|| {
        let req: WorkerRequest = serde_json::from_str(buf.trim())
            .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, format!("bad request: {e}")))?;
        let limits = ScriptLimits {
            instruction_budget: req.instruction_budget.unwrap_or(crate::runner::DEFAULT_INSTRUCTION_BUDGET),
            ..ScriptLimits::default()
        };
        run_hook(&req.input, &req.script, &HostRegistry::new(), &limits)
    })();
    let envelope = match outcome {
        Ok(result) => serde_json::json!({ "ok": true, "result": result }),
        Err(e) => serde_json::json!({ "ok": false, "error": { "code": e.code(), "message": e.message } }),
    };
    let _ = std::io::stdout().write_all(envelope.to_string().as_bytes());
    let _ = std::io::stdout().write_all(b"\n");
}

/// 父进程侧：spawn worker、写请求、墙钟 deadline 到点 kill 并回收，再解析信封。
/// deadline 后进程已终止，不存在继续执行的原生代码（硬截止）。
pub fn run_in_worker(worker_exe: &Path, req: &WorkerRequest) -> Result<serde_json::Value, ScriptError> {
    use std::process::{Command, Stdio};

    let deadline = Duration::from_millis(req.wall_clock_ms.unwrap_or(DEFAULT_WALL_CLOCK_MS));
    let mut child = Command::new(worker_exe)
        .arg("--script-worker")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null())
        .spawn()
        .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, format!("worker spawn failed: {e}")))?;
    // 请求体小（脚本 + JSON 输入），同步写管道、随即关闭——不存在写满阻塞。
    if let Some(mut stdin) = child.stdin.take() {
        let _ = stdin.write_all(serde_json::to_string(req).expect("request serializes").as_bytes());
    }
    // stdout 在子进程存活期间持续排空：信封超过管道缓冲（64KB）时，
    // 若等子进程退出后才读，worker 会阻塞在 write 永不退出，被假报超时。
    let stdout = child.stdout.take().map(|mut out| {
        std::thread::spawn(move || {
            let mut buf = String::new();
            let _ = out.read_to_string(&mut buf);
            buf
        })
    });
    let started = Instant::now();
    let mut timed_out = false;
    loop {
        match child.try_wait() {
            Ok(Some(_)) => break,
            Ok(None) => {
                if started.elapsed() >= deadline {
                    // kill + wait 回收：防止残留进程继续执行。
                    let _ = child.kill();
                    let _ = child.wait();
                    timed_out = true;
                    break;
                }
                std::thread::sleep(Duration::from_millis(10));
            }
            Err(e) => {
                let _ = child.kill();
                let _ = child.wait();
                return Err(ScriptError::new(ScriptErrorKind::ScriptRuntime, format!("worker wait failed: {e}")));
            }
        }
    }
    if timed_out {
        return Err(ScriptError::new(
            ScriptErrorKind::WallClockTimeout,
            format!("worker exceeded wall clock deadline {:?}", deadline),
        ));
    }
    let _ = child.wait();
    // kill/超时路径同样收割：子进程已死，管道关读端，线程必然结束。
    let stdout = stdout
        .and_then(|h| h.join().ok())
        .unwrap_or_default();
    let envelope: serde_json::Value = serde_json::from_str(stdout.trim()).map_err(|e| {
        ScriptError::new(ScriptErrorKind::ScriptRuntime, format!("worker envelope unparsable: {e}"))
    })?;
    if envelope.get("ok").and_then(|v| v.as_bool()) == Some(true) {
        Ok(envelope.get("result").cloned().unwrap_or(serde_json::Value::Null))
    } else {
        let err = envelope.get("error").cloned().unwrap_or_default();
        let code = err.get("code").and_then(|v| v.as_str()).unwrap_or("script_runtime");
        let message = err.get("message").and_then(|v| v.as_str()).unwrap_or("unknown worker error");
        let kind = match code {
            "budget_exhausted" => ScriptErrorKind::BudgetExhausted,
            "invalid_output" => ScriptErrorKind::InvalidOutput,
            "host_denied" => ScriptErrorKind::HostDenied,
            "host_timeout" => ScriptErrorKind::HostTimeout,
            "wall_clock_timeout" => ScriptErrorKind::WallClockTimeout,
            _ => ScriptErrorKind::ScriptRuntime,
        };
        Err(ScriptError::new(kind, message))
    }
}
