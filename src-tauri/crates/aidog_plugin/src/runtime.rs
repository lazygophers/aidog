use std::time::Duration;
use wasmtime::{Config, Engine, Instance, Module, ResourceLimiter, Store, StoreLimits, StoreLimitsBuilder, Trap};

static CALL_ADMISSION: std::sync::Mutex<()> = std::sync::Mutex::new(());

struct LimitedStore {
    limits: StoreLimits,
    denied: bool,
}

impl ResourceLimiter for LimitedStore {
    fn memory_growing(&mut self, current: usize, desired: usize, maximum: Option<usize>) -> wasmtime::Result<bool> {
        let result = self.limits.memory_growing(current, desired, maximum);
        if !matches!(result, Ok(true)) { self.denied = true; }
        result
    }

    fn table_growing(&mut self, current: usize, desired: usize, maximum: Option<usize>) -> wasmtime::Result<bool> {
        let result = self.limits.table_growing(current, desired, maximum);
        if !matches!(result, Ok(true)) { self.denied = true; }
        result
    }
}

#[derive(Debug, Clone, Copy)]
pub struct RuntimeLimits {
    pub memory_bytes: usize,
    pub timeout: Duration,
}

#[derive(Debug, PartialEq, Eq)]
pub enum AdaptError {
    Timeout,
    ResourceLimit,
    Trap(String),
    InvalidModule(String),
    Unsupported(String),
}

pub struct Runtime {
    engine: Engine,
    module: Module,
    limits: RuntimeLimits,
}

impl Runtime {
    pub fn new(bytes: &[u8], required_exports: &[&str], limits: RuntimeLimits) -> Result<Self, AdaptError> {
        let mut config = Config::new();
        config.epoch_interruption(true);
        let engine = Engine::new(&config).map_err(|e| AdaptError::InvalidModule(e.to_string()))?;
        let module = Module::new(&engine, bytes).map_err(|e| AdaptError::InvalidModule(e.to_string()))?;
        if module.imports().next().is_some() {
            return Err(AdaptError::InvalidModule("imports are not supported".into()));
        }
        if module.resources_required().num_memories > 1 {
            return Err(AdaptError::InvalidModule("at most one linear memory is supported".into()));
        }
        for name in required_exports {
            if !module.exports().any(|export| export.name() == *name && matches!(export.ty(), wasmtime::ExternType::Func(_))) {
                return Err(AdaptError::InvalidModule(format!("missing function export {name}")));
            }
        }
        Ok(Self { engine, module, limits })
    }

    pub fn validate_abi(&self, bindings: &[&str]) -> Result<(), AdaptError> {
        use wasmtime::{ExternType, ValType};
        if !matches!(self.module.get_export("memory"), Some(ExternType::Memory(_))) {
            return Err(AdaptError::InvalidModule("missing memory export".into()));
        }
        let check = |name: &str, params: usize, result_i64: bool| {
            let Some(ExternType::Func(ty)) = self.module.get_export(name) else {
                return Err(AdaptError::InvalidModule(format!("missing function export {name}")));
            };
            let args: Vec<_> = ty.params().collect();
            let results: Vec<_> = ty.results().collect();
            if args.len() != params || !args.iter().all(|arg| matches!(arg, ValType::I32)) || results.len() != 1
                || if result_i64 { !matches!(results[0], ValType::I64) } else { !matches!(results[0], ValType::I32) } {
                return Err(AdaptError::InvalidModule(format!("invalid ABI signature for {name}")));
            }
            Ok(())
        };
        check("alloc", 1, false)?;
        for binding in bindings { check(binding, 2, true)?; }
        Ok(())
    }

    /// ABI 1: `memory`, `alloc(i32)->i32`, binding `(i32,i32)->i64`.
    /// The result packs the output pointer in the high 32 bits and length in the low 32 bits.
    pub fn adapt(&self, contract: &[crate::EndpointContract], endpoint: &str, operation: &str, client_format: &str, input: &serde_json::Value) -> Result<serde_json::Value, AdaptError> {
        crate::ensure_supported(contract, endpoint, operation, client_format).map_err(AdaptError::Unsupported)?;
        let entry = contract.iter().find(|item| item.endpoint == endpoint && item.operation == operation && item.client_format == client_format)
            .and_then(|item| item.binding.as_deref()).ok_or_else(|| AdaptError::InvalidModule("missing binding".into()))?;
        let input = serde_json::to_vec(input).map_err(|e| AdaptError::Trap(e.to_string()))?;
        let output = self.invoke(entry, &input, self.limits.memory_bytes)?;
        serde_json::from_slice(&output).map_err(|e| AdaptError::Trap(format!("invalid adapter JSON: {e}")))
    }

    /// Invoke an ABI 1 binding with an input and output ceiling independent of guest memory.
    pub fn invoke(&self, entry: &str, input: &[u8], max_io_bytes: usize) -> Result<Vec<u8>, AdaptError> {
        let io_limit = max_io_bytes.min(self.limits.memory_bytes);
        if input.len() > io_limit || input.len() > i32::MAX as usize {
            return Err(AdaptError::ResourceLimit);
        }
        let _guard = CALL_ADMISSION.lock().map_err(|e| AdaptError::Trap(e.to_string()))?;
        let limits = StoreLimitsBuilder::new().memory_size(self.limits.memory_bytes).trap_on_grow_failure(true).build();
        let mut store = Store::new(&self.engine, LimitedStore { limits, denied: false });
        store.limiter(|state| state);
        store.set_epoch_deadline(1);
        let engine = self.engine.clone();
        let (cancel, receiver) = std::sync::mpsc::channel();
        let timeout = self.limits.timeout;
        let timer = std::thread::spawn(move || { if receiver.recv_timeout(timeout).is_err() { engine.increment_epoch(); } });
        let result: Result<Vec<u8>, wasmtime::Error> = (|| {
            let instance = Instance::new(&mut store, &self.module, &[])?;
            let memory = instance.get_memory(&mut store, "memory").ok_or_else(|| wasmtime::Error::msg("missing memory"))?;
            let alloc = instance.get_typed_func::<i32, i32>(&mut store, "alloc")?;
            let binding = instance.get_typed_func::<(i32, i32), i64>(&mut store, entry)?;
            let ptr = alloc.call(&mut store, input.len() as i32)? as u32 as usize;
            memory.write(&mut store, ptr, input)?;
            let output = binding.call(&mut store, (ptr as i32, input.len() as i32))? as u64;
            let out_ptr = (output >> 32) as usize;
            let out_len = (output as u32) as usize;
            if out_len > io_limit {
                store.data_mut().denied = true;
                return Err(wasmtime::Error::msg("output exceeds resource limit"));
            }
            let mut result = vec![0; out_len];
            memory.read(&store, out_ptr, &mut result)?;
            Ok(result)
        })();
        let _ = cancel.send(());
        let _ = timer.join();
        result.map_err(|error| {
            if matches!(error.downcast_ref::<Trap>(), Some(Trap::Interrupt)) { AdaptError::Timeout }
            else if store.data().denied { AdaptError::ResourceLimit }
            else { AdaptError::Trap(format!("{error:#}")) }
        })
    }

    #[cfg(test)]
    fn call(&self, entry: &str) -> Result<i32, AdaptError> {
        let _guard = CALL_ADMISSION.lock().map_err(|e| AdaptError::Trap(e.to_string()))?;
        let limits: StoreLimits = StoreLimitsBuilder::new().memory_size(self.limits.memory_bytes).trap_on_grow_failure(true).build();
        let mut store = Store::new(&self.engine, limits);
        store.limiter(|limits| limits);
        store.set_epoch_deadline(1);
        let engine = self.engine.clone();
        let (cancel, receiver) = std::sync::mpsc::channel();
        let timeout = self.limits.timeout;
        let timer = std::thread::spawn(move || {
            if receiver.recv_timeout(timeout).is_err() {
                engine.increment_epoch();
            }
        });
        let result = (|| {
            let instance = Instance::new(&mut store, &self.module, &[])?;
            let function = instance.get_typed_func::<(), i32>(&mut store, entry)?;
            function.call(&mut store, ())
        })();
        let _ = cancel.send(());
        let _ = timer.join();
        result.map_err(|error| {
            if matches!(error.downcast_ref::<Trap>(), Some(Trap::Interrupt)) {
                AdaptError::Timeout
            } else if error.to_string().contains("memory growth") || error.to_string().contains("memory size") {
                AdaptError::ResourceLimit
            } else {
                AdaptError::Trap(format!("{error:#}"))
            }
        })
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    // A module exporting `run` that returns 42.
    const MODULE: &[u8] = &[
        0, 97, 115, 109, 1, 0, 0, 0, 1, 5, 1, 96, 0, 1, 127, 3, 2, 1, 0, 7, 7, 1, 3,
        114, 117, 110, 0, 0, 10, 6, 1, 4, 0, 65, 42, 11,
    ];

    const JSON_MODULE: &[u8] = &[
        0,97,115,109,1,0,0,0,
        1,12,2,96,1,127,1,127,96,2,127,127,1,126,
        3,3,2,0,1,
        5,3,1,0,1,
        7,24,3,6,109,101,109,111,114,121,2,0,5,97,108,108,111,99,0,0,3,114,117,110,0,1,
        10,12,2,4,0,65,0,11,5,0,32,1,173,11,
    ];

    #[test]
    fn concurrent_calls_use_process_wide_admission() {
        let guard = CALL_ADMISSION.lock().unwrap();
        let runtime = Runtime::new(JSON_MODULE, &["run", "alloc"], limits()).unwrap();
        let contract = vec![crate::EndpointContract { endpoint: "default/0".into(), operation: "convert_request".into(), client_format: "default".into(), state: "supported".into(), binding: Some("run".into()), extra_fields: None, upstream_format: None }];
        let (started_tx, started_rx) = std::sync::mpsc::channel();
        let (done_tx, done_rx) = std::sync::mpsc::channel();
        let worker = std::thread::spawn(move || {
            started_tx.send(()).unwrap();
            let result = runtime.adapt(&contract, "default/0", "convert_request", "default", &serde_json::json!({}));
            done_tx.send(result).unwrap();
        });
        started_rx.recv().unwrap();
        assert!(done_rx.recv_timeout(Duration::from_millis(50)).is_err());
        drop(guard);
        assert_eq!(done_rx.recv_timeout(Duration::from_secs(1)).unwrap(), Ok(serde_json::json!({})));
        worker.join().unwrap();
    }

    #[test]
    fn rejects_unlinked_imports_and_multiple_memories() {
        let imported = &[0,97,115,109,1,0,0,0,1,4,1,96,0,0,2,7,1,1,109,1,102,0,0];
        let memories = &[0,97,115,109,1,0,0,0,5,5,2,0,1,0,1];
        assert!(matches!(Runtime::new(imported, &[], limits()), Err(AdaptError::InvalidModule(_))));
        assert!(matches!(Runtime::new(memories, &[], limits()), Err(AdaptError::InvalidModule(_))));
    }

    #[test]
    fn json_abi_enforces_contract_and_limits() {
        let runtime = Runtime::new(JSON_MODULE, &["run", "alloc"], limits()).unwrap();
        assert!(runtime.validate_abi(&["run"]).is_ok());
        assert!(runtime.validate_abi(&["alloc"]).is_err());
        let mut contract = vec![crate::EndpointContract { endpoint: "default/0".into(), operation: "convert_request".into(), client_format: "default".into(), state: "supported".into(), binding: Some("run".into()), extra_fields: None, upstream_format: None }];
        let input = serde_json::json!({"ok": true});
        assert_eq!(runtime.adapt(&contract, "default/0", "convert_request", "default", &input), Ok(input));
        contract[0].state = "unsupported".into();
        assert!(matches!(runtime.adapt(&contract, "default/0", "convert_request", "default", &serde_json::json!({})), Err(AdaptError::Unsupported(_))));
        contract[0].state = "supported".into();
        let large = serde_json::json!("a".repeat(65536));
        assert_eq!(runtime.adapt(&contract, "default/0", "convert_request", "default", &large), Err(AdaptError::ResourceLimit));
        let constrained = Runtime::new(JSON_MODULE, &["run", "alloc"], RuntimeLimits { memory_bytes: 32768, timeout: Duration::from_secs(1) }).unwrap();
        assert_eq!(constrained.adapt(&contract, "default/0", "convert_request", "default", &serde_json::json!({})), Err(AdaptError::ResourceLimit));
    }

    #[test]
    fn binding_io_ceiling_is_independent_of_guest_memory() {
        let echo = Runtime::new(JSON_MODULE, &["run"], limits()).unwrap();
        assert_eq!(echo.invoke("run", b"{}", 2).unwrap(), b"{}");
        assert_eq!(echo.invoke("run", b"{}", 1), Err(AdaptError::ResourceLimit));

        // Return a fixed-length buffer, independent of input length.
        let mut module = JSON_MODULE.to_vec();
        let body = module.len() - 4;
        module[body..body + 3].copy_from_slice(&[65, 2, 173]);
        let fixed = Runtime::new(&module, &["run"], limits()).unwrap();
        assert_eq!(fixed.invoke("run", b"", 1), Err(AdaptError::ResourceLimit));
    }

    #[test]
    fn trapped_call_is_followed_by_fresh_instance() {
        let mut module = JSON_MODULE[..JSON_MODULE.len() - 14].to_vec();
        module.extend_from_slice(&[10,21,2,4,0,65,0,11,14,0,32,1,65,4,70,4,64,0,11,32,1,173,11]);
        let runtime = Runtime::new(&module, &["run", "alloc"], limits()).unwrap();
        let contract = vec![crate::EndpointContract { endpoint: "default/0".into(), operation: "convert_request".into(), client_format: "default".into(), state: "supported".into(), binding: Some("run".into()), extra_fields: None, upstream_format: None }];
        assert!(matches!(runtime.adapt(&contract, "default/0", "convert_request", "default", &serde_json::Value::Null), Err(AdaptError::Trap(_))));
        let input = serde_json::json!({});
        assert_eq!(runtime.adapt(&contract, "default/0", "convert_request", "default", &input), Ok(input));
    }

    #[test]
    fn bounded_workload_respects_timeout() {
        let mut module = JSON_MODULE[..JSON_MODULE.len() - 14].to_vec();
        let body: &[u8] = &[1,1,127,65,128,194,215,47,33,2,3,64,32,2,65,1,107,34,2,13,0,11,32,1,173,11];
        module.extend_from_slice(&[10, (7 + body.len()) as u8, 2,4,0,65,0,11,body.len() as u8]);
        module.extend_from_slice(body);
        let runtime = Runtime::new(&module, &["run", "alloc"], RuntimeLimits { memory_bytes: 65536, timeout: Duration::from_millis(1) }).unwrap();
        let contract = vec![crate::EndpointContract { endpoint: "default/0".into(), operation: "convert_request".into(), client_format: "default".into(), state: "supported".into(), binding: Some("run".into()), extra_fields: None, upstream_format: None }];
        assert_eq!(runtime.adapt(&contract, "default/0", "convert_request", "default", &serde_json::json!({})), Err(AdaptError::Timeout));
    }

    fn limits() -> RuntimeLimits {
        RuntimeLimits { memory_bytes: 65536, timeout: Duration::from_secs(1) }
    }

    #[test]
    fn calls_exported_function() {
        let runtime = Runtime::new(MODULE, &["run"], limits()).unwrap();
        assert_eq!(runtime.call("run"), Ok(42));
        assert!(matches!(Runtime::new(MODULE, &["missing"], limits()), Err(AdaptError::InvalidModule(_))));
    }
}
