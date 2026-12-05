//! 插件低频脚本执行器（issue #272）。
//!
//! Boa 只用于低频钩子（主票 #258 执行边界）。脚本来源不可信，两道限制必选：
//! 1. **解释器限制**：Boa VM 指令预算（\`fuzz\` feature 的 instruction budget），
//!    超限即错（\`EngineError::NoInstructionsRemain\`）——纯计算死循环可停。
//! 2. **宿主 wrapper 超时**：每次宿主调用带时限，超时丢弃结果返回类别化错误；
//!    不返回的宿主调用由 worker 进程硬截止兜底（\`worker.rs\`）。
//!
//! 宿主能力白名单（主票 #258「插件权限」）：脚本只拿结构化输入（全局 \`input\`）
//! 和显式登记的宿主调用；未登记的 \`host.call(name, ...)\` 一律 \`host_denied\`。
//! 本执行器不注入 http / db / 文件 / 凭据——白名单外宿主调用在原生层直接拒绝。

use std::collections::BTreeMap;
use std::sync::Arc;
use std::time::{Duration, Instant};

use boa_engine::{
    Context, JsError, JsNativeError, JsResult, JsValue, NativeFunction, Source,
    gc::{Finalize, Trace, empty_trace},
    js_string,
    object::{JsData, ObjectInitializer},
    property::Attribute,
    error::EngineError,
};

/// 默认指令预算。纯计算上限：超出即 \`budget_exhausted\`，量级取「低频钩子
/// 千倍余量」，实测不够再调（只影响插件脚本，quota 路径显式恢复无限制）。
pub const DEFAULT_INSTRUCTION_BUDGET: usize = 1_000_000;
/// 单次宿主调用时限缺省。
pub const DEFAULT_HOST_CALL_TIMEOUT: Duration = Duration::from_millis(1_000);

/// 执行限制（低频钩子缺省即可，测试可收紧）。
#[derive(Debug, Clone)]
pub struct ScriptLimits {
    pub instruction_budget: usize,
    pub host_call_timeout: Duration,
}
impl Default for ScriptLimits {
    fn default() -> Self {
        Self {
            instruction_budget: DEFAULT_INSTRUCTION_BUDGET,
            host_call_timeout: DEFAULT_HOST_CALL_TIMEOUT,
        }
    }
}

/// 错误类别码。类别码是契约：调用方（含 worker 协议）按 code 分派处理，禁改既有值。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ScriptErrorKind {
    /// Boa 指令预算耗尽（解释器限制）。
    BudgetExhausted,
    /// 返回值不是对象（受限结果契约：必须是 JSON 对象）。
    InvalidOutput,
    /// 调用了白名单外的宿主能力。
    HostDenied,
    /// 宿主调用超时（结果已丢弃，不留迟到副作用）。
    HostTimeout,
    /// 脚本运行期错误（throw / 语法错误 / 序列化失败等）。
    ScriptRuntime,
    /// worker 硬截止：父进程到墙钟 deadline 终止子进程。
    WallClockTimeout,
}

#[derive(Debug, Clone)]
pub struct ScriptError {
    pub kind: ScriptErrorKind,
    pub message: String,
}
impl ScriptError {
    pub(crate) fn new(kind: ScriptErrorKind, message: impl Into<String>) -> Self {
        Self { kind, message: message.into() }
    }
    /// 协议层类别码。
    pub fn code(&self) -> &'static str {
        match self.kind {
            ScriptErrorKind::BudgetExhausted => "budget_exhausted",
            ScriptErrorKind::InvalidOutput => "invalid_output",
            ScriptErrorKind::HostDenied => "host_denied",
            ScriptErrorKind::HostTimeout => "host_timeout",
            ScriptErrorKind::ScriptRuntime => "script_runtime",
            ScriptErrorKind::WallClockTimeout => "wall_clock_timeout",
        }
    }
}
impl std::fmt::Display for ScriptError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{}: {}", self.code(), self.message)
    }
}
impl std::error::Error for ScriptError {}

/// 取消令牌：worker 墙钟 deadline 到点即置位。宿主回调须先查
/// [`CancelToken::is_cancelled`]，并用 [`CancelToken::remaining`] 把自己的执行窗口
/// 限制在总 deadline 内——超时后在途回调（如额度 HTTP 出站）据此尽快中断，
/// 不再继续持有凭据发请求。
#[derive(Clone, Default)]
pub struct CancelToken {
    cancelled: Arc<std::sync::atomic::AtomicBool>,
    deadline: Option<Instant>,
}

impl CancelToken {
    /// 绑定绝对 deadline 的令牌（worker 墙钟截止用）。
    pub(crate) fn with_deadline(deadline: Instant) -> Self {
        Self { cancelled: Arc::new(std::sync::atomic::AtomicBool::new(false)), deadline: Some(deadline) }
    }

    pub fn is_cancelled(&self) -> bool {
        self.cancelled.load(std::sync::atomic::Ordering::Acquire)
    }

    pub fn cancel(&self) {
        self.cancelled.store(true, std::sync::atomic::Ordering::Release);
    }

    /// 距总 deadline 的剩余时间；未设 deadline 时返回 None。
    pub fn remaining(&self) -> Option<Duration> {
        self.deadline.map(|d| d.checked_duration_since(Instant::now()).unwrap_or(Duration::ZERO))
    }
}

/// 宿主调用：入参 JSON 数组（\`host.call(name, a, b)\` 各参 to_json）+ 取消令牌，
/// 返回 JSON 值。只接受纯操作（同线程同步返回）；会挂死且不理会取消令牌的
/// 宿主能力禁止登记——worker 硬截止只是兜底，登记即承诺可停。
pub trait HostFn: Fn(&[serde_json::Value], &CancelToken) -> Result<serde_json::Value, String> + Send + Sync {}
impl<T> HostFn for T where T: Fn(&[serde_json::Value], &CancelToken) -> Result<serde_json::Value, String> + Send + Sync {}

/// 宿主能力白名单：键 = JS 侧 \`host.call(name, ...)\` 的 name。
#[derive(Default, Clone)]
pub struct HostRegistry {
    calls: Arc<BTreeMap<String, Arc<dyn HostFn>>>,
}
impl HostRegistry {
    pub fn new() -> Self {
        Self::default()
    }
    pub(crate) fn names(&self) -> Vec<String> {
        self.calls.keys().cloned().collect()
    }

    pub(crate) fn invoke(&self, name: &str, args: &[serde_json::Value], cancel: &CancelToken) -> Option<Result<serde_json::Value, String>> {
        self.calls.get(name).map(|f| f(args, cancel))
    }

    pub fn register(
        mut self,
        name: impl Into<String>,
        f: impl HostFn + 'static,
    ) -> Self {
        Arc::get_mut(&mut self.calls)
            .expect("registry cloned into a running script")
            .insert(name.into(), Arc::new(f));
        self
    }
}

/// 注入 Boa 的宿主状态（本次执行的 registry + 计时 + 取消令牌），经 insert_data 取用。
#[derive(Clone)]
struct HostState {
    registry: HostRegistry,
    timeout: Duration,
    cancel: CancelToken,
}
impl Finalize for HostState {}
// SAFETY: 字段均非 boa Gc 可追踪类型。
unsafe impl Trace for HostState {
    empty_trace!();
}
impl JsData for HostState {}

/// 原生层错误标记：宿主拒绝/超时经 JsError 消息携带，eval 后按前缀还原类别
/// （脚本 try/catch 吞掉时按运行期错误处理，不再外抛——捕获即脚本自治）。
const HOST_ERR_PREFIX: &str = "AIDOG_HOST_ERR:";

fn host_call(_this: &JsValue, args: &[JsValue], ctx: &mut Context) -> JsResult<JsValue> {
    let HostState { registry, timeout, cancel } = ctx.get_data::<HostState>().cloned().ok_or_else(|| {
        JsError::from(JsNativeError::error().with_message("host state missing"))
    })?;
    // 计时按单次宿主调用起算（非整个脚本累计）。
    let started = Instant::now();
    let name = args
        .first()
        .and_then(|v| v.as_string())
        .map(|s| s.to_std_string_escaped())
        .ok_or_else(|| {
            JsError::from(JsNativeError::typ().with_message("host.call(name, ...) needs a string name"))
        })?;
    let mut json_args = Vec::with_capacity(args.len().saturating_sub(1));
    for a in &args[1..] {
        json_args.push(a.to_json(ctx)?.unwrap_or(serde_json::Value::Null));
    }
    let f = registry.calls.get(&name).ok_or_else(|| {
        JsError::from(JsNativeError::error().with_message(format!("{HOST_ERR_PREFIX}host_denied: host call \"{name}\" is not whitelisted"))
        )
            
    })?;
    let out = f(&json_args, &cancel);
    // 宿主 wrapper 超时：结果（含迟到结果）一律丢弃，返回类别化错误。
    if started.elapsed() > timeout {
        return Err(JsError::from(JsNativeError::error()
            .with_message(format!(
                "{HOST_ERR_PREFIX}host_timeout: host call \"{name}\" exceeded {:?}",
                timeout
            ))
            ));
    }
    let value = out.map_err(|msg| {
        JsError::from(JsNativeError::error()
            .with_message(format!("{HOST_ERR_PREFIX}script_runtime: host call \"{name}\" failed: {msg}"))
            )
    })?;
    JsValue::from_json(&value, ctx)
}

fn map_js_error(err: JsError) -> ScriptError {
    if err.as_engine() == Some(&EngineError::NoInstructionsRemain) {
        return ScriptError::new(
            ScriptErrorKind::BudgetExhausted,
            "instruction budget exhausted",
        );
    }
    // 宿主错误经 JS 重抛后前缀可能不在 Display 开头（如 "Error: " 前缀），全文定位。
    let msg = err.to_string();
    if let Some(pos) = msg.find(HOST_ERR_PREFIX) {
        let rest = &msg[pos + HOST_ERR_PREFIX.len()..];
    if let Some((code, detail)) = rest.split_once(": ") {
            let kind = match code {
                "host_denied" => ScriptErrorKind::HostDenied,
                "host_timeout" => ScriptErrorKind::HostTimeout,
                _ => ScriptErrorKind::ScriptRuntime,
            };
            return ScriptError::new(kind, detail.trim().to_string());
        }
    }
    ScriptError::new(ScriptErrorKind::ScriptRuntime, msg)
}

/// 执行低频插件脚本：注入全局 \`input\`（结构化输入）与 \`host\`（白名单宿主调用），
/// 脚本顶层 \`return\` 的值必须是 JSON 对象（受限结果契约）。
pub fn run_hook(
    input: &serde_json::Value,
    script: &str,
    host: &HostRegistry,
    limits: &ScriptLimits,
) -> Result<serde_json::Value, ScriptError> {
    let mut ctx = Context::builder()
        .instructions_remaining(limits.instruction_budget)
        .build()
        .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, e.to_string()))?;

    ctx.insert_data(HostState {
        registry: host.clone(),
        timeout: limits.host_call_timeout,
        cancel: CancelToken::default(),
    });

    let input_js = JsValue::from_json(input, &mut ctx)
        .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, format!("input not JSON: {e}")))?;
    ctx.register_global_property(js_string!("input"), input_js, Attribute::all())
        .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, e.to_string()))?;

    let host_obj = ObjectInitializer::new(&mut ctx)
        .function(NativeFunction::from_fn_ptr(host_call), js_string!("call"), 1)
        .build();
    ctx.register_global_property(js_string!("host"), host_obj, Attribute::all())
        .map_err(|e| ScriptError::new(ScriptErrorKind::ScriptRuntime, e.to_string()))?;

    // 顶层 return 合法：IIFE 包裹（与 quota script.rs 同 idiom）。
    let wrapped = format!("(function() {{\n{script}\n}})()");
    let result = ctx
        .eval(Source::from_bytes(wrapped.as_bytes()))
        .map_err(map_js_error)?;
    let json = result
        .to_json(&mut ctx)
        .map_err(|e| ScriptError::new(ScriptErrorKind::InvalidOutput, format!("result not JSON-serializable: {e}")))?
        .unwrap_or(serde_json::Value::Null);
    if !json.is_object() {
        return Err(ScriptError::new(
            ScriptErrorKind::InvalidOutput,
            format!("script must return an object, got: {json}"),
        ));
    }
    Ok(json)
}
