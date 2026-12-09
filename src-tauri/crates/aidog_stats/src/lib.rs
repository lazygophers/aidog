//! aidog_stats：统计读写 crate（query_stats / stats_agg / stats_today / usage_stats，
//! 拆自 aidog_core::gateway::db）。aidog_core 经 `gateway::db` re-export 保持旧路径。

mod budget;
mod query_stats;
mod quota_snapshot;
mod scatter_hist;
mod session_stats;
mod stats_agg;
mod stats_log_enrich;
mod stats_today;
mod tier_snapshot;
#[cfg(test)]
mod test_query_stats;
#[cfg(test)]
mod test_quota_snapshot;
#[cfg(test)]
mod test_scatter_hist;
#[cfg(test)]
mod test_session_stats;
#[cfg(test)]
mod test_stats_agg;
#[cfg(test)]
mod test_stats_log_enrich;
#[cfg(test)]
mod test_stats_today;
#[cfg(test)]
mod test_usage_stats;
mod usage_stats;

pub use budget::*;
pub use query_stats::*;
pub use quota_snapshot::*;
pub use scatter_hist::*;
pub use session_stats::*;
pub use stats_agg::*;
use aidog_db::Db;
pub use stats_today::*;
pub use tier_snapshot::*;
pub use usage_stats::*;

/// `db.init_tables()` 便捷封装。跨 crate 禁止给 `Db` 加 inherent impl（E0116），
/// 用 extension trait 复刻旧调用形态；backfill 注入 aidog_stats 自身的
/// `backfill_stats_agg_if_empty`（aidog_db 反向依赖会成环，故走函数注入）。
pub trait DbInitTables {
    fn init_tables(&self) -> impl std::future::Future<Output = Result<(), String>> + '_;
}

impl DbInitTables for aidog_db::Db {
    fn init_tables(&self) -> impl std::future::Future<Output = Result<(), String>> + '_ {
        aidog_db::schema::init_tables_raw(self, std::sync::Arc::new(backfill_stats_agg_if_empty))
    }
}
