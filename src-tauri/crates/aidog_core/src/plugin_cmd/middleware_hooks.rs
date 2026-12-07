use std::{
    io::Read,
    path::Path,
    sync::{Arc, LazyLock, RwLock},
    time::Duration,
};

use aidog_plugin::{MiddlewarePhase, Runtime, RuntimeLimits};
use serde::{Deserialize, Serialize};
use serde_json::{Value, value::RawValue};
use sha2::{Digest, Sha256};

const MAX_MODULE_BYTES: usize = 16 * 1024 * 1024;
const MAX_IO_BYTES: usize = 1024 * 1024;
const MAX_HOOKS_PER_PHASE: usize = 8;
const CALL_TIMEOUT: Duration = Duration::from_millis(10);
const PHASE_TIMEOUT: Duration = Duration::from_millis(30);

struct Hook {
    package: String,
    phase: MiddlewarePhase,
    binding: String,
    runtime: Arc<Runtime>,
}

static HOOKS: LazyLock<RwLock<Arc<[Hook]>>> = LazyLock::new(|| RwLock::new(Arc::from([])));
static ADMISSION: tokio::sync::Semaphore = tokio::sync::Semaphore::const_new(1);

#[derive(Serialize)]
struct Input<'a> {
    phase: MiddlewarePhase,
    model: &'a str,
    status: Option<u16>,
    body: BodyView<'a>,
}

#[derive(Serialize)]
#[serde(untagged)]
enum BodyView<'a> {
    Raw(&'a RawValue),
    Parsed(&'a Value),
}

#[derive(Debug, Deserialize)]
#[serde(tag = "action", rename_all = "snake_case", deny_unknown_fields)]
pub(crate) enum Verdict {
    Continue,
    Block,
    Rewrite {
        pointer: String,
        replacement: String,
    },
    Classify {
        retryable: bool,
    },
}

/// Build the snapshot off the request path. Runtime state is pinned to verified module bytes.
pub(super) async fn reload(db: &aidog_db::Db, root: &Path) -> Result<(), String> {
    let mut packages = aidog_db::list_plugin_packages(db).await?;
    packages.retain(|package| package.enabled);
    packages.sort_by(|a, b| a.id.cmp(&b.id));
    let root = root.to_path_buf();
    let hooks = tokio::task::spawn_blocking(move || {
        let mut hooks = Vec::new();
        for package in packages {
            let Ok(manifest) = aidog_plugin::parse_package_manifest(&package.manifest_json) else {
                continue;
            };
            for entry in &manifest.entries {
                let (Some(declarations), Some(module)) = (entry.middleware_hooks(), &entry.wasm)
                else {
                    continue;
                };
                let runtime =
                    load_runtime(&root, &package.id, &package.version, module, &declarations);
                let Ok(runtime) = runtime else {
                    tracing::warn!(package = %package.id, "middleware WASM module unavailable");
                    continue;
                };
                let runtime = Arc::new(runtime);
                hooks.extend(declarations.hooks.into_iter().map(|hook| Hook {
                    package: package.id.clone(),
                    phase: hook.phase,
                    binding: hook.binding,
                    runtime: Arc::clone(&runtime),
                }));
            }
        }
        hooks
    })
    .await
    .map_err(|error| error.to_string())?;
    *HOOKS.write().map_err(|error| error.to_string())? = hooks.into();
    Ok(())
}

fn load_runtime(
    root: &Path,
    id: &str,
    version: &str,
    module: &aidog_plugin::WasmModule,
    declarations: &aidog_plugin::MiddlewareHooks,
) -> Result<Runtime, String> {
    let path = super::version_store::find_version(root, id, version)?.join(&module.path);
    if !std::fs::symlink_metadata(&path)
        .map_err(|error| error.to_string())?
        .is_file()
    {
        return Err("WASM module must be a regular file".into());
    }
    let mut bytes = Vec::new();
    std::fs::File::open(path)
        .map_err(|error| error.to_string())?
        .take((MAX_MODULE_BYTES + 1) as u64)
        .read_to_end(&mut bytes)
        .map_err(|error| error.to_string())?;
    let digest: String = Sha256::digest(&bytes)
        .iter()
        .map(|byte| format!("{byte:02x}"))
        .collect();
    if bytes.len() > MAX_MODULE_BYTES || digest != module.sha256 {
        return Err("invalid WASM size or digest".into());
    }
    let bindings: Vec<_> = declarations
        .hooks
        .iter()
        .map(|hook| hook.binding.as_str())
        .collect();
    let runtime = Runtime::new(
        &bytes,
        &bindings,
        RuntimeLimits {
            memory_bytes: MAX_MODULE_BYTES,
            timeout: CALL_TIMEOUT,
        },
    )
    .map_err(|error| format!("{error:?}"))?;
    runtime
        .validate_abi(&bindings)
        .map_err(|error| format!("{error:?}"))?;
    Ok(runtime)
}

pub(crate) fn has_phase(phase: MiddlewarePhase) -> bool {
    HOOKS
        .read()
        .is_ok_and(|hooks| hooks.iter().any(|hook| hook.phase == phase))
}

/// Apply text rewrites in package order and return the first verdict allowed in the phase.
async fn apply(
    phase: MiddlewarePhase,
    model: &str,
    status: Option<u16>,
    body: &mut Value,
    raw_body: Option<&[u8]>,
    changed: &mut bool,
) -> Option<Verdict> {
    let hooks = HOOKS.read().ok()?.clone();
    if !hooks.iter().any(|hook| hook.phase == phase) {
        return None;
    }
    if raw_body.is_some_and(|bytes| bytes.len() > MAX_IO_BYTES) {
        tracing::warn!(?phase, "middleware WASM input exceeds limit");
        return None;
    }
    let raw = raw_body.and_then(|bytes| serde_json::from_slice(bytes).ok());
    apply_hooks(&hooks, phase, model, status, body, raw, changed).await
}

async fn apply_hooks(
    hooks: &[Hook],
    phase: MiddlewarePhase,
    model: &str,
    status: Option<u16>,
    body: &mut Value,
    mut raw_body: Option<&RawValue>,
    changed: &mut bool,
) -> Option<Verdict> {
    let deadline = tokio::time::Instant::now() + PHASE_TIMEOUT;
    let mut encoded: Option<Arc<Vec<u8>>> = None;
    for hook in hooks
        .iter()
        .filter(|hook| hook.phase == phase)
        .take(MAX_HOOKS_PER_PHASE)
    {
        let Ok(Ok(permit)) = tokio::time::timeout_at(deadline, ADMISSION.acquire()).await else {
            tracing::warn!(package = %hook.package, ?phase, "middleware WASM admission timed out");
            return None;
        };
        let input = if let Some(input) = &encoded {
            Arc::clone(input)
        } else {
            let mut buffer = LimitedBuffer(Vec::new());
            let view = Input {
                phase,
                model,
                status,
                body: raw_body.map_or(BodyView::Parsed(body), BodyView::Raw),
            };
            if serde_json::to_writer(&mut buffer, &view).is_err() {
                tracing::warn!(package = %hook.package, "middleware WASM input exceeds limit");
                return None;
            }
            let input = Arc::new(buffer.0);
            encoded = Some(Arc::clone(&input));
            input
        };
        let (runtime, binding) = (Arc::clone(&hook.runtime), hook.binding.clone());
        // Keep the permit in the worker even if the caller times out.
        let worker = tokio::task::spawn_blocking(move || {
            let _permit = permit;
            let bytes = runtime.invoke(&binding, &input, MAX_IO_BYTES).ok()?;
            serde_json::from_slice::<Verdict>(&bytes).ok()
        });
        match tokio::time::timeout_at(deadline, worker).await {
            Ok(Ok(Some(Verdict::Continue))) => {}
            Ok(Ok(Some(Verdict::Rewrite {
                pointer,
                replacement,
            }))) if phase != MiddlewarePhase::Classify => {
                if matches!(pointer.rsplit('/').next(), Some("content" | "text"))
                    && let Some(value @ Value::String(_)) = body.pointer_mut(&pointer)
                {
                    *value = Value::String(replacement);
                    *changed = true;
                    encoded = None;
                    raw_body = None;
                }
            }
            Ok(Ok(Some(verdict @ Verdict::Block)))
                if matches!(
                    phase,
                    MiddlewarePhase::InboundGroup | MiddlewarePhase::InboundPlatform
                ) =>
            {
                return Some(verdict);
            }
            Ok(Ok(Some(verdict @ Verdict::Classify { .. })))
                if phase == MiddlewarePhase::Classify =>
            {
                return Some(verdict);
            }
            Ok(_) => tracing::warn!(package = %hook.package, "invalid middleware WASM verdict"),
            Err(_) => {
                tracing::warn!(package = %hook.package, "middleware WASM phase timed out");
                return None;
            }
        }
    }
    None
}

pub(crate) async fn apply_request(
    phase: MiddlewarePhase,
    model: &str,
    request: &mut Value,
    raw_body: Option<&[u8]>,
) -> (bool, bool) {
    let mut changed = false;
    let blocked = matches!(
        apply(phase, model, None, request, raw_body, &mut changed).await,
        Some(Verdict::Block)
    );
    (blocked, changed)
}

pub(crate) async fn apply_request_bytes(
    phase: MiddlewarePhase,
    model: &str,
    bytes: &mut axum::body::Bytes,
) -> bool {
    if bytes.len() > MAX_IO_BYTES {
        tracing::warn!(?phase, "middleware WASM request exceeds limit");
        return false;
    }
    let Ok(mut body) = serde_json::from_slice(bytes) else {
        return false;
    };
    let (blocked, changed) = apply_request(phase, model, &mut body, Some(bytes.as_ref())).await;
    if changed
        && !blocked
        && let Ok(replacement) = serde_json::to_vec(&body)
    {
        *bytes = replacement.into();
    }
    blocked
}

pub(crate) async fn rewrite_response(model: &str, body: &[u8]) -> Option<String> {
    if body.len() > MAX_IO_BYTES || !has_phase(MiddlewarePhase::Outbound) {
        return None;
    }
    let mut value = serde_json::from_slice(body).ok()?;
    let mut changed = false;
    apply(
        MiddlewarePhase::Outbound,
        model,
        None,
        &mut value,
        Some(body),
        &mut changed,
    )
    .await;
    if changed {
        serde_json::to_string(&value).ok()
    } else {
        None
    }
}

pub(crate) async fn classify_error(model: &str, status: u16, body: &str) -> Option<bool> {
    if body.len() > MAX_IO_BYTES || !has_phase(MiddlewarePhase::Classify) {
        return None;
    }
    let mut value = serde_json::from_str(body).unwrap_or_else(|_| Value::String(body.into()));
    let mut changed = false;
    match apply(
        MiddlewarePhase::Classify,
        model,
        Some(status),
        &mut value,
        Some(body.as_bytes()),
        &mut changed,
    )
    .await?
    {
        Verdict::Classify { retryable } => Some(retryable),
        _ => None,
    }
}

struct LimitedBuffer(Vec<u8>);

impl std::io::Write for LimitedBuffer {
    fn write(&mut self, bytes: &[u8]) -> std::io::Result<usize> {
        if bytes.len() > MAX_IO_BYTES - self.0.len() {
            return Err(std::io::Error::other("middleware input exceeds limit"));
        }
        self.0.extend_from_slice(bytes);
        Ok(bytes.len())
    }

    fn flush(&mut self) -> std::io::Result<()> {
        Ok(())
    }
}

#[cfg(test)]
pub(crate) mod tests {
    use super::*;
    use std::io::Write;

    #[test]
    fn raw_body_and_structured_body_keep_the_same_guest_contract() {
        let raw = br#"{ "messages": [{"content":"text & JSON"}] }"#;
        let raw_body: &RawValue = serde_json::from_slice(raw).unwrap();
        let structured: Value = serde_json::from_slice(raw).unwrap();
        let encode = |body| {
            serde_json::to_value(Input {
                phase: MiddlewarePhase::InboundGroup,
                model: "demo",
                status: None,
                body,
            })
            .unwrap()
        };
        assert_eq!(
            encode(BodyView::Raw(raw_body)),
            encode(BodyView::Parsed(&structured))
        );
    }

    #[test]
    fn limited_buffer_rejects_writes_before_allocating_more_than_the_ceiling() {
        let mut buffer = LimitedBuffer(Vec::new());
        buffer.write_all(&vec![b'x'; MAX_IO_BYTES]).unwrap();
        assert!(buffer.write_all(b"x").is_err());
        assert_eq!(buffer.0.len(), MAX_IO_BYTES);
    }

    pub(crate) fn fixed_verdict_module(verdict: &[u8]) -> Vec<u8> {
        let len = u8::try_from(verdict.len()).unwrap();
        assert!(len < 64);
        // ABI 1 guest: alloc returns 4096, run returns a verdict stored at offset 0.
        let mut module = vec![
            0,
            97,
            115,
            109,
            1,
            0,
            0,
            0,
            1,
            12,
            2,
            96,
            1,
            127,
            1,
            127,
            96,
            2,
            127,
            127,
            1,
            126,
            3,
            3,
            2,
            0,
            1,
            5,
            3,
            1,
            0,
            1,
            7,
            24,
            3,
            6,
            109,
            101,
            109,
            111,
            114,
            121,
            2,
            0,
            5,
            97,
            108,
            108,
            111,
            99,
            0,
            0,
            3,
            114,
            117,
            110,
            0,
            1,
            10,
            12,
            2,
            5,
            0,
            65,
            128,
            32,
            11,
            4,
            0,
            66,
            len,
            11,
            11,
            6 + len,
            1,
            0,
            65,
            0,
            11,
            len,
        ];
        module.extend_from_slice(verdict);
        module
    }

    #[tokio::test]
    async fn executes_the_requested_phase_and_rewrites_only_text() {
        let runtime = Runtime::new(
            &fixed_verdict_module(
                br#"{"action":"rewrite","pointer":"/text","replacement":"masked"}"#,
            ),
            &["run"],
            RuntimeLimits {
                memory_bytes: 65536,
                timeout: CALL_TIMEOUT,
            },
        )
        .unwrap();
        let hooks = [Hook {
            package: "test-rule".into(),
            phase: MiddlewarePhase::Outbound,
            binding: "run".into(),
            runtime: Arc::new(runtime),
        }];
        let mut body = serde_json::json!({"model": "demo", "text": "original"});
        let mut changed = false;
        apply_hooks(
            &hooks,
            MiddlewarePhase::InboundGroup,
            "demo",
            None,
            &mut body,
            None,
            &mut changed,
        )
        .await;
        assert!(!changed);
        {
            let occupied = ADMISSION.acquire().await.unwrap();
            let call = apply_hooks(
                &hooks,
                MiddlewarePhase::Outbound,
                "demo",
                None,
                &mut body,
                None,
                &mut changed,
            );
            tokio::pin!(call);
            tokio::select! {
                biased;
                _ = &mut call => panic!("occupied middleware slot must wait"),
                _ = std::future::ready(()) => {}
            }
            drop(occupied);
            call.await;
        }
        assert!(changed);
        assert_eq!(body, serde_json::json!({"model": "demo", "text": "masked"}));
    }

    #[test]
    fn rejects_verdicts_with_undeclared_effects() {
        let output =
            br#"{"action":"rewrite","pointer":"/content","replacement":"ok","header_set":{}}"#;
        assert!(serde_json::from_slice::<Verdict>(output).is_err());
        let output = br#"{"action":"classify","retryable":false}"#;
        assert!(matches!(
            serde_json::from_slice::<Verdict>(output),
            Ok(Verdict::Classify { retryable: false })
        ));
    }
}
