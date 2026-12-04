//! 受管脚本 worker 与父进程之间的有界消息通道。

use std::io::{BufRead, BufReader, Read, Write};
use std::path::Path;
use std::time::{Duration, Instant};

use crate::runner::{HostRegistry, ScriptError, ScriptErrorKind, ScriptLimits, run_hook};

#[derive(Debug, serde::Serialize, serde::Deserialize)]
pub struct WorkerRequest {
    pub script: String,
    #[serde(default)]
    pub input: serde_json::Value,
    #[serde(default)]
    pub instruction_budget: Option<usize>,
    #[serde(default)]
    pub wall_clock_ms: Option<u64>,
}

const DEFAULT_WALL_CLOCK_MS: u64 = 5_000;
const MAX_MESSAGE: u64 = 1024 * 1024;

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn messages_are_bounded_and_require_complete_json_lines() {
        let mut bytes = Vec::new();
        let value = serde_json::json!({"result": {"answer": 42}});
        write_message(&mut bytes, &value).unwrap();
        assert_eq!(read_message(&mut BufReader::new(bytes.as_slice())).unwrap(), value);
        assert!(read_message(&mut BufReader::new(b"{}".as_slice())).is_err());
        assert!(write_message(&mut Vec::new(), &serde_json::json!("x".repeat(MAX_MESSAGE as usize))).is_err());
    }
}

fn read_message(reader: &mut impl BufRead) -> Result<serde_json::Value, String> {
    let mut bytes = Vec::new();
    reader.take(MAX_MESSAGE + 1).read_until(b'\n', &mut bytes).map_err(|e| e.to_string())?;
    if bytes.len() as u64 > MAX_MESSAGE || bytes.last() != Some(&b'\n') {
        return Err("worker message exceeds limit or is incomplete".into());
    }
    serde_json::from_slice(&bytes).map_err(|e| e.to_string())
}

fn write_message(writer: &mut impl Write, value: &serde_json::Value) -> Result<(), String> {
    let mut bytes = serde_json::to_vec(value).map_err(|e| e.to_string())?;
    bytes.push(b'\n');
    if bytes.len() as u64 > MAX_MESSAGE {
        return Err("worker message exceeds limit".into());
    }
    writer.write_all(&bytes).and_then(|_| writer.flush()).map_err(|e| e.to_string())
}

/// worker 入口；仅父进程显式提供的名称可以调用。
pub fn worker_main() {
    let stdin = std::io::stdin();
    let mut input = BufReader::new(stdin.lock());
    let initial = match read_message(&mut input) {
        Ok(value) => value,
        Err(_) => return,
    };
    let req: WorkerRequest = match serde_json::from_value(initial.get("request").cloned().unwrap_or_default()) {
        Ok(req) => req,
        Err(_) => return,
    };
    let names: Vec<String> = match serde_json::from_value(initial.get("names").cloned().unwrap_or_default()) {
        Ok(names) => names,
        Err(_) => return,
    };
    // The worker executes one script on one thread; the callback channel is serialized.
    drop(input);
    let mut registry = HostRegistry::new();
    for name in names {
        let call_name = name.clone();
        registry = registry.register(name, move |args: &[serde_json::Value], _cancel: &crate::runner::CancelToken| {
            let mut stdout = std::io::stdout().lock();
            write_message(&mut stdout, &serde_json::json!({"type":"call", "name":call_name, "args":args}))?;
            drop(stdout);
            let stdin = std::io::stdin();
            let mut reader = BufReader::new(stdin.lock());
            let response = read_message(&mut reader)?;
            match response.get("ok").and_then(|v| v.as_bool()) {
                Some(true) => response.get("result").cloned().ok_or_else(|| "missing callback result".into()),
                Some(false) => Err(response.get("error").and_then(|v| v.as_str()).unwrap_or("callback failed").to_owned()),
                None => Err("invalid callback response".into()),
            }
        });
    }
    let limits = ScriptLimits {
        instruction_budget: req.instruction_budget.unwrap_or(crate::runner::DEFAULT_INSTRUCTION_BUDGET),
        ..ScriptLimits::default()
    };
    let result = run_hook(&req.input, &req.script, &registry, &limits);
    let envelope = match result {
        Ok(result) => serde_json::json!({"type":"result", "ok":true, "result":result}),
        Err(e) => serde_json::json!({"type":"result", "ok":false, "error":{"code":e.code(), "message":e.message}}),
    };
    let _ = write_message(&mut std::io::stdout().lock(), &envelope);
}

/// 以空权限运行 worker。
pub fn run_in_worker(worker_exe: &Path, req: &WorkerRequest) -> Result<serde_json::Value, ScriptError> {
    run_in_worker_with_host(worker_exe, req, &HostRegistry::new())
}

/// 以显式注册的宿主函数运行 worker。宿主函数须按 HostFn 契约及时返回。
pub fn run_in_worker_with_host(worker_exe: &Path, req: &WorkerRequest, host: &HostRegistry) -> Result<serde_json::Value, ScriptError> {
    use std::process::{Command, Stdio};
    use std::sync::Arc;
    use std::sync::atomic::{AtomicBool, Ordering};

    let runtime_error = |message: String| ScriptError::new(ScriptErrorKind::ScriptRuntime, message);
    let initial = serde_json::json!({"request": req, "names": host.names()});
    if serde_json::to_vec(&initial).map_err(|e| runtime_error(e.to_string()))?.len() as u64 >= MAX_MESSAGE {
        return Err(runtime_error("worker request exceeds limit".into()));
    }
    let mut child = Command::new(worker_exe).arg("--script-worker")
        .stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::null()).spawn()
        .map_err(|e| runtime_error(format!("worker spawn failed: {e}")))?;
    let mut stdin = child.stdin.take().expect("piped stdin");
    let stdout = child.stdout.take().expect("piped stdout");
    let host = host.clone();
    let (sender, receiver) = std::sync::mpsc::sync_channel(1);
    let deadline = Duration::from_millis(req.wall_clock_ms.unwrap_or(DEFAULT_WALL_CLOCK_MS));
    let started = Instant::now();
    let closed = Arc::new(AtomicBool::new(false));
    let callback_closed = Arc::clone(&closed);
    // 回调取消令牌：deadline 绑定令牌，回调自查 is_cancelled / remaining 尽快中断
    // 在途操作（如额度 HTTP 出站），超时后不再继续持有凭据发请求。
    let cancel = crate::runner::CancelToken::with_deadline(started + deadline);
    let callback_cancel = cancel.clone();
    std::thread::spawn(move || {
        let result = (|| -> Result<serde_json::Value, String> {
            write_message(&mut stdin, &initial)?;
            let mut reader = BufReader::new(stdout);
            loop {
                let message = read_message(&mut reader)?;
                match message.get("type").and_then(|v| v.as_str()) {
                    Some("result") => return Ok(message),
                    Some("call") => {
                        let name = message.get("name").and_then(|v| v.as_str()).ok_or("invalid callback name")?;
                        let args = message.get("args").and_then(|v| v.as_array()).ok_or("invalid callback arguments")?;
                        if callback_closed.load(Ordering::Acquire) || started.elapsed() >= deadline || callback_cancel.is_cancelled() {
                            return Err("worker callback attempted after shutdown".into());
                        }
                        let response = match host.invoke(name, args, &callback_cancel).ok_or("unregistered callback")? {
                            Ok(result) => serde_json::json!({"ok":true, "result":result}),
                            Err(error) => serde_json::json!({"ok":false, "error":error}),
                        };
                        write_message(&mut stdin, &response)?;
                    }
                    _ => return Err("invalid worker message".into()),
                }
            }
        })();
        let _ = sender.send(result);
    });
    let envelope = loop {
        match receiver.try_recv() {
            Ok(result) => break result.map_err(runtime_error),
            Err(std::sync::mpsc::TryRecvError::Disconnected) => break Err(runtime_error("worker channel closed".into())),
            Err(std::sync::mpsc::TryRecvError::Empty) => {}
        }
        match child.try_wait() {
            Ok(Some(_)) => {
                closed.store(true, Ordering::Release);
                break match receiver.recv_timeout(Duration::from_millis(100)) {
                    Ok(result) => result.map_err(runtime_error),
                    Err(e) => Err(runtime_error(format!("worker channel: {e}"))),
                };
            }
            Err(e) => break Err(runtime_error(format!("worker wait failed: {e}"))),
            Ok(None) => {}
        }
        if started.elapsed() >= deadline {
            cancel.cancel();
            break Err(ScriptError::new(ScriptErrorKind::WallClockTimeout, format!("worker exceeded wall clock deadline {:?}", deadline)));
        }
        std::thread::sleep(Duration::from_millis(10));
    };
    closed.store(true, Ordering::Release);
    cancel.cancel();
    let _ = child.kill();
    let _ = child.wait();
    let envelope = envelope?;
    match envelope.get("ok").and_then(|v| v.as_bool()) {
        Some(true) => envelope.get("result").cloned().ok_or_else(|| runtime_error("missing worker result".into())),
        Some(false) => {
            let err = envelope.get("error").ok_or_else(|| runtime_error("missing worker error".into()))?;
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
        None => Err(runtime_error("invalid worker result".into())),
    }
}
