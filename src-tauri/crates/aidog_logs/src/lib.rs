//! aidog_logs：proxy_log 表读写 crate（拆自 aidog_core::gateway::db::proxy_log）。
//! aidog_core 直接以 `aidog_logs::upsert_proxy_log` 等路径消费。

mod mitm_log;
mod proxy_log;
mod request_log;
#[cfg(test)]
mod test_request_log;
mod test_proxy_log;
mod test_column_lock;
mod test_attempt_error_retention;

pub use mitm_log::*;
pub use proxy_log::*;
pub use request_log::*;

