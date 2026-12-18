use std::collections::HashMap;
use std::sync::RwLock;

use crate::models::{Group, GroupDetail, GroupPlatformDetail, ModelEntry};

/// setting 缓存键的借用探测接口：让 `(&str, &str)` 与拥有所有权的 `(String, String)`
/// 共享同一套 `Hash`/`Eq` 语义，从而命中路径用借用键查 map，零 String 分配。
///
/// 标准 `HashMap<(String,String), _>::get` 要求 `Q: Borrow<(String,String)>`，
/// 而 `(String,String)` 并不 `Borrow<(&str,&str)>`，无法直接借用查找；stable Rust
/// 也没有 `raw_entry`。用 trait 对象作为 `Borrow` 目标是该场景的惯用解：owned key 与
/// borrowed key 都实现本 trait，`HashMap<(String,String)>` 借用为 `dyn KeyPair`，
/// `Hash`/`Eq` 委托到 `(scope, key)` 二元组，二者必然一致。
pub trait KeyPair {
    fn scope(&self) -> &str;
    fn key(&self) -> &str;
}

impl KeyPair for (String, String) {
    fn scope(&self) -> &str {
        &self.0
    }
    fn key(&self) -> &str {
        &self.1
    }
}

impl KeyPair for (&str, &str) {
    fn scope(&self) -> &str {
        self.0
    }
    fn key(&self) -> &str {
        self.1
    }
}

impl std::hash::Hash for dyn KeyPair + '_ {
    fn hash<H: std::hash::Hasher>(&self, state: &mut H) {
        // 必须与 `(String, String)` 的派生 Hash 字节序一致：依次 hash 两个 str。
        self.scope().hash(state);
        self.key().hash(state);
    }
}

impl PartialEq for dyn KeyPair + '_ {
    fn eq(&self, other: &Self) -> bool {
        self.scope() == other.scope() && self.key() == other.key()
    }
}

impl Eq for dyn KeyPair + '_ {}

impl<'a> std::borrow::Borrow<dyn KeyPair + 'a> for (String, String) {
    fn borrow(&self) -> &(dyn KeyPair + 'a) {
        self
    }
}

/// `model_entry_for_billing` 缓存条目：Arc 化（命中 clone 只拷指针）+ 预解析归一化
/// `price_data`（命中路径零 serde parse；票 01 性能优化）。
pub struct BillingEntry {
    pub entry: ModelEntry,
    /// 本平台无条目、借了官方条目（价格 `source` 据此改前缀）。
    pub cross_platform: bool,
    /// `parse_price_data(&entry.price_data)` 归一化产物，缓存填充时算一次。
    /// `max_output_tokens` 不在 legacy 归一化搬移键集中，顶层取值与 raw parse 等价。
    pub price_data: serde_json::Value,
}

/// `model_entry_for_billing` 缓存形状：key=(platform_code, model_id)，
/// value 外层 Option = 是否已缓存，内层 = DB+bundled 都没查到。
pub type BillingEntryCache = HashMap<(String, String), Option<std::sync::Arc<BillingEntry>>>;

/// 进程内热路径缓存（随 Db 实例生命周期，clone 共享同一份）。
///
/// 为什么挂在 `Db` 内而非全局 static：cargo test 单进程多线程跑，每个 test 各开一个
/// `:memory:` Db；全局缓存会跨 test 串味（test A 写 proxy/logging，test B 读到脏值）。
/// 内嵌 `Arc<RwLock<..>>` 保证「每个 Db 实例独立缓存 + clone 共享」两个性质同时成立。
#[derive(Default)]
pub struct DbCache {
    /// setting 表 (scope,key)→JSON 值缓存。`None` 槽位表示「已查过且不存在」，
    /// 用 `Option<Option<Value>>`：外层 = 是否缓存，内层 = 行是否存在。
    pub settings: RwLock<HashMap<(String, String), Option<serde_json::Value>>>,
    /// list_groups() 结果缓存（resolve_group 热路径用），写 group 表时整体失效。
    pub groups: RwLock<Option<Vec<Group>>>,
    /// list_group_details() 结果缓存（Groups 页一次拉全量用）。
    ///
    /// 内嵌完整 GroupDetail（含 platform 易变字段：est_balance_remaining / status /
    /// auto_disabled_until / last_real_query_at 等），故须**写时全失效**：任何 group /
    /// group_platform 结构写、platform create/update/delete、以及 estimate/breaker 对
    /// platform 易变列的写都失效（宁全勿漏，见 invalidate_group_details_cache 调用点）。
    ///
    /// 关键：list_group_details **不在代理 resolve 热路径**（proxy/router 走
    /// get_group_platforms 直查单组），故 estimate.rs 每请求级写带来的频繁失效只代价
    /// 「下次 Groups 页打开重建一次」，不影响代理吞吐。
    pub group_details: RwLock<Option<Vec<GroupDetail>>>,
    /// get_group_platforms(group_id) 结果缓存（代理转发热路径 candidates.rs 每请求查一次）。
    /// 按 group_id 分槽，None 视为「未缓存」；失效走 invalidate_group_details_cache 同一钩子
    /// （宁全勿漏——与 group_details 同源同失效时机，见该字段文档）。
    pub group_platforms: RwLock<HashMap<u64, Vec<GroupPlatformDetail>>>,
    /// model_entry_for_billing 结果缓存（计费热路径：同一请求内 forward / log / billing /
    /// estimate 各查一次）。key 借用探测复用 [`KeyPair`] 惯用，命中零分配。
    /// 外层 Option = 是否已缓存，内层 = DB+bundled 都没查到（miss 也缓存，fallback 单价
    /// 的模型每次白查两遍 DB 更亏）。model_entry 任何写入（upsert / prune）整体失效。
    /// 硬上限（内存泄露扫描 2026-10-18）：key 含请求可控的 model_id（客户端可刷唯一
    /// 模型名），无上限只涨不缩；超限整表清空（同步重建代价低，宁全勿漏）。
    pub model_entry_billing: RwLock<BillingEntryCache>,
    /// list_passthrough_extras 结果缓存（直通通道每请求查询 → Arc 共享，票 01）。
    /// None = 未缓存；platform 增删改 / extra 改动经 invalidate_group_details_cache
    /// 失效（同源失效时机，宁全勿漏）。
    pub passthrough_extras: RwLock<Option<std::sync::Arc<Vec<String>>>>,
    /// disabled_package_platform_codes 结果缓存（路由 RouteInputs::load 每请求读一次）。
    /// None = 未缓存；插件包安装 / 升级 / 卸载 / 启停写路径后经
    /// [`Db::invalidate_disabled_package_codes_cache`] 失效。
    pub disabled_package_codes: RwLock<Option<Vec<String>>>,
}
