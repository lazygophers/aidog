//! 中间件规则引擎核心（统一引擎，ADR 0003）。
//!
//! 一条规则 = 嵌套条件树 + 有序动作链 + Applies To 过滤器。职责：
//! 内存缓存（enabled 且非 failed 规则，priority 升序）+ regex 预编译（ReDoS 防护，
//! 编译失败 fail-open 跳过）+ 条件树求值 + 动作链执行（block/classify 终止一切）。
//!
//! 不负责：CRUD 落库（aidog_db）、内置 seed（aidog_db::schema）、UI。
//! 熔断器不在中间件层（归 group 功能块）。
//!
//! 集成方式：MiddlewareEngine 独立单例，Tauri `app.manage(Arc<MiddlewareEngine>)`；
//! CRUD 写库后 `engine.reload(&db)`；ProxyState 注入同一 Arc。

mod budget;
mod inbound;

type FixedMaskObserver = std::sync::Arc<dyn Fn(i64, &str) + Send + Sync>;

tokio::task_local! {
    static FIXED_MASK_OBSERVER: FixedMaskObserver;
}

pub fn observe_fixed_masks<T>(observer: FixedMaskObserver, apply: impl FnOnce() -> T) -> T {
    FIXED_MASK_OBSERVER.sync_scope(observer, apply)
}

fn record_fixed_mask(rule: &CompiledRule, kind: aidog_db::models::ActionKind, before: &str, after: &str) {
    if kind == aidog_db::models::ActionKind::Mask && before != after {
        let _ = FIXED_MASK_OBSERVER.try_with(|observer| observer(rule.rule.id, &rule.rule.name));
    }
}

mod outbound;
pub mod placeholder;
mod reversible;

use aidog_middleware_sdk as validators;

#[cfg(test)]
mod test_budget;
#[cfg(test)]
mod test_reversible;
#[cfg(test)]
pub(crate) mod test_mod;

pub use budget::{BUDGET_BLOCKED_REASON, BudgetState};
pub use reversible::set_reversible_force_fail;
pub use inbound::{InboundInject, InboundOutcome, InboundTexts};
#[allow(unused_imports)]
pub use outbound::{ErrorClassification, StreamMasker};

use std::sync::Arc;
use std::sync::RwLock;

use regex::Regex;
use serde_json::Value;

use aidog_db::Db;
use aidog_db::models::{ConditionLeaf, ConditionNode, MatchType, MiddlewareRule, Target};

/// 编译后的条件树：叶子带预编译正则（仅 match_type=regex 且编译成功时 Some）。
#[derive(Debug, Clone)]
pub enum CompiledNode {
    All(Vec<CompiledNode>),
    Any(Vec<CompiledNode>),
    Not(Box<CompiledNode>),
    Leaf {
        leaf: ConditionLeaf,
        regex: Option<Arc<Regex>>,
    },
}

impl CompiledNode {
    /// 树内任一叶子是否响应侧（决定规则在出站阶段求值）。
    fn any_leaf<F: Fn(&ConditionLeaf) -> bool>(&self, f: &F) -> bool {
        match self {
            CompiledNode::All(cs) | CompiledNode::Any(cs) => cs.iter().any(|c| c.any_leaf(f)),
            CompiledNode::Not(c) => c.any_leaf(f),
            CompiledNode::Leaf { leaf, .. } => f(leaf),
        }
    }

    fn is_response_side(&self) -> bool {
        self.any_leaf(&|l| l.target.is_response_side())
    }
}

/// 缓存中的已编译规则。
#[derive(Debug, Clone)]
pub struct CompiledRule {
    pub rule: MiddlewareRule,
    pub conditions: CompiledNode,
}

/// 挂载点归属。入站有两个挂载点（路由前的 group 层、候选选定后的 platform 层），
/// **同一条规则只许在其中一个执行动作**——否则 `inject/system_append` 会追加两遍、
/// `budget_gate` 会查两次库。
///
/// 归属判据 = `applies_to.platforms` 是否为空：
/// - 非空 → [`Mount::Platform`]：只在 platform 挂载点判定。那里 `platform_id` 才可用，
///   且调用方**必须一并透传 group_key**，否则同时限定 groups + platforms 的规则
///   会因 `g_ok` 恒 false 而永不命中。
/// - 为空 → [`Mount::Group`]：只在 group 挂载点判定（更早拦截，省一次路由）。
///
/// 出站（单挂载点，两维皆已知）与透传 body 层用 [`Mount::Any`]，不做归属切分。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub(crate) enum Mount {
    Group,
    Platform,
    Any,
}

impl CompiledRule {
    /// Applies To 过滤：三维各自空 = 不限；多值 = 任一命中；三维间 AND。
    /// 另叠加挂载点归属（见 [`Mount`]），保证一条规则只在一个入站挂载点执行。
    fn applies(
        &self,
        mount: Mount,
        group_key: Option<&str>,
        platform_id: Option<i64>,
        model: &str,
    ) -> bool {
        let at = &self.rule.applies_to;
        let mount_ok = match mount {
            Mount::Group => at.platforms.is_empty(),
            Mount::Platform => !at.platforms.is_empty(),
            Mount::Any => true,
        };
        let p_ok =
            at.platforms.is_empty() || platform_id.is_some_and(|pid| at.platforms.contains(&pid));
        let g_ok =
            at.groups.is_empty() || group_key.is_some_and(|gk| at.groups.iter().any(|g| g == gk));
        let m_ok = at.models.is_empty() || at.models.iter().any(|m| m == model);
        mount_ok && p_ok && g_ok && m_ok
    }
}

/// 条件求值的世界视图：按 target 取叶子文本。request 侧字段仅在入站有值，
/// response 侧仅在出站 / 错误路径有值（混阶段规则在保存时已被校验拒绝）。
#[derive(Default)]
pub(crate) struct EvalView<'a> {
    /// 请求侧聚合文本（messages+system 或透传原始 body）
    pub req_text: String,
    /// 请求 body 原始 JSON（JSON path 定位用；透传分支可为 None）
    pub req_body_json: Option<Value>,
    /// 请求 headers（JSON 对象字符串；由挂载点从客户端原始请求头传入，敏感头已脱敏）
    pub req_headers: Option<&'a str>,
    pub model: &'a str,
    pub resp_body: Option<&'a str>,
    pub resp_body_json: Option<Value>,
    pub resp_headers: Option<&'a str>,
    pub status: Option<u16>,
}

/// 按点分 JSON path 从 body 取值并字符串化。不存在 → None。
fn json_path<'v>(root: &'v Value, path: &str) -> Option<&'v Value> {
    if path.is_empty() {
        return Some(root);
    }
    let mut cur = root;
    for seg in path.split('.') {
        cur = match cur {
            Value::Object(m) => m.get(seg)?,
            Value::Array(a) => a.get(seg.parse::<usize>().ok()?)?,
            _ => return None,
        };
    }
    Some(cur)
}

fn value_to_text(v: &Value) -> String {
    match v {
        Value::String(s) => s.clone(),
        other => other.to_string(),
    }
}

/// 从 headers JSON 字符串取 header 值（大小写不敏感；值非字符串则 to_string）。
fn header_value(headers_json: &str, name: &str) -> Option<String> {
    let m: Value = serde_json::from_str(headers_json).ok()?;
    let m = m.as_object()?;
    for (k, v) in m {
        if k.eq_ignore_ascii_case(name) {
            return Some(match v {
                Value::String(s) => s.clone(),
                other => other.to_string(),
            });
        }
    }
    None
}

impl CompiledNode {
    /// 叶子文本命中判定（regex 编译失败 fail-open = 不命中）。
    fn leaf_matches(leaf: &ConditionLeaf, regex: &Option<Arc<Regex>>, view: &EvalView) -> bool {
        let text: Option<String> = match leaf.target {
            Target::RequestBody => {
                if leaf.field.is_empty() {
                    Some(view.req_text.clone())
                } else if let Some(json) = &view.req_body_json {
                    json_path(json, &leaf.field).map(value_to_text)
                } else {
                    // 无原始 body JSON（chat_req 抽象层）→ 聚合文本内无法定位 path，退化为整文本
                    Some(view.req_text.clone())
                }
            }
            Target::RequestHeaders => view.req_headers.and_then(|h| header_value(h, &leaf.field)),
            Target::ResponseBody => {
                if leaf.field.is_empty() {
                    view.resp_body.map(|s| s.to_string())
                } else {
                    view.resp_body_json
                        .as_ref()
                        .and_then(|j| json_path(j, &leaf.field))
                        .map(value_to_text)
                }
            }
            Target::ResponseHeaders => view.resp_headers.and_then(|h| header_value(h, &leaf.field)),
            Target::Status => view.status.map(|s| s.to_string()),
            Target::Model => Some(view.model.to_string()),
        };
        let Some(text) = text else { return false };
        let v = leaf.validator.as_str();
        match leaf.match_type {
            // validator 非空：正则命中的每个片段还要过校验位，全挂 = 不命中（票 09）。
            MatchType::Regex => match regex.as_ref() {
                Some(re) if v.is_empty() => re.is_match(&text),
                Some(re) => re
                    .find_iter(&text)
                    .any(|m| validators::validate(v, m.as_str())),
                None => false,
            },
            // contains/exact 的命中片段就是 pattern 本身（不是整段文本）——
            // 校验器必须跑在片段上，否则 contains + luhn 恒不命中（整段文本过不了 Luhn）。
            MatchType::Contains => {
                text.contains(&leaf.pattern) && validators::validate(v, &leaf.pattern)
            }
            MatchType::Exact => text == leaf.pattern && validators::validate(v, &leaf.pattern),
        }
    }

    /// 条件树求值。空组：All([]) = true（vacuous），Any([]) = false；Not 取子节点非。
    pub(crate) fn eval(&self, view: &EvalView) -> bool {
        match self {
            CompiledNode::All(cs) => cs.iter().all(|c| c.eval(view)),
            CompiledNode::Any(cs) => cs.iter().any(|c| c.eval(view)),
            CompiledNode::Not(c) => !c.eval(view),
            CompiledNode::Leaf { leaf, regex } => Self::leaf_matches(leaf, regex, view),
        }
    }
}

/// 中间件引擎单例。读多写少（仅 CRUD 触发 rebuild），RwLock 保护。
#[derive(Debug, Default)]
pub struct MiddlewareEngine {
    rules: RwLock<Vec<CompiledRule>>,
}

impl MiddlewareEngine {
    pub fn new() -> Self {
        Self {
            rules: RwLock::new(Vec::new()),
        }
    }

    /// 从规则列表重建缓存（预编译 regex）。只收 enabled 且非 failed 规则，priority 升序。
    pub fn rebuild_from_rules(&self, rules: Vec<MiddlewareRule>) {
        let mut compiled = Vec::new();
        for rule in rules {
            if !rule.enabled || rule.failed {
                continue;
            }
            let conditions = compile_node(&rule.conditions);
            compiled.push(CompiledRule { rule, conditions });
        }
        if let Ok(mut guard) = self.rules.write() {
            *guard = compiled;
        } else {
            tracing::error!("middleware: rules RwLock poisoned on rebuild");
        }
    }

    /// 从 DB 重新加载全部规则并重建缓存。CRUD 写库后调用。
    pub async fn reload(&self, db: &Db) -> Result<(), String> {
        let rules = aidog_db::list_middleware_rules(db).await?;
        let count = rules.len();
        self.rebuild_from_rules(rules);
        tracing::debug!(rule_count = count, "middleware: cache reloaded");
        Ok(())
    }

    /// 同 [`snapshot`]，但锁中毒返回 Err（可还原 mask 不允许静默漏规则 = 原文外发）。
    fn snapshot_checked(&self) -> Result<Vec<CompiledRule>, String> {
        self.rules
            .read()
            .map(|g| g.clone())
            .map_err(|_| "middleware rules lock poisoned".to_string())
    }

    pub(crate) fn request_rules_checked(
        &self,
        mount: Mount,
        group_key: Option<&str>,
        platform_id: Option<i64>,
        model: &str,
    ) -> Result<Vec<CompiledRule>, String> {
        Ok(self
            .snapshot_checked()?
            .into_iter()
            .filter(|c| !c.conditions.is_response_side())
            .filter(|c| c.applies(mount, group_key, platform_id, model))
            .collect())
    }

    fn snapshot(&self) -> Vec<CompiledRule> {
        match self.rules.read() {
            Ok(g) => g.clone(),
            Err(_) => {
                tracing::error!("middleware: rules RwLock poisoned on snapshot");
                Vec::new()
            }
        }
    }

    /// 取按 applies_to 过滤后、指定阶段的规则（priority 已升序）。
    /// phase: false = 请求侧（入站），true = 响应侧（出站/错误路径）。
    fn phase_rules(
        &self,
        phase: bool,
        mount: Mount,
        group_key: Option<&str>,
        platform_id: Option<i64>,
        model: &str,
    ) -> Vec<CompiledRule> {
        self.snapshot()
            .into_iter()
            .filter(|c| c.conditions.is_response_side() == phase)
            .filter(|c| c.applies(mount, group_key, platform_id, model))
            .collect()
    }

    /// 入站侧规则（请求侧条件）。`mount` 决定归属，见 [`Mount`]。
    pub(crate) fn request_rules(
        &self,
        mount: Mount,
        group_key: Option<&str>,
        platform_id: Option<i64>,
        model: &str,
    ) -> Vec<CompiledRule> {
        self.phase_rules(false, mount, group_key, platform_id, model)
    }

    /// 出站侧规则（响应侧条件）。出站只有一个挂载点，两维皆已知 → [`Mount::Any`]。
    pub(crate) fn response_rules(
        &self,
        group_key: Option<&str>,
        platform_id: Option<i64>,
        model: &str,
    ) -> Vec<CompiledRule> {
        self.phase_rules(true, Mount::Any, group_key, platform_id, model)
    }
}

/// 递归编译条件树（预编译叶子 regex；失败 fail-open = None，永不命中）。
fn compile_node(node: &ConditionNode) -> CompiledNode {
    match node {
        ConditionNode::All { children } => {
            CompiledNode::All(children.iter().map(compile_node).collect())
        }
        ConditionNode::Any { children } => {
            CompiledNode::Any(children.iter().map(compile_node).collect())
        }
        ConditionNode::Not { child } => CompiledNode::Not(Box::new(compile_node(child))),
        ConditionNode::Leaf(leaf) => CompiledNode::Leaf {
            leaf: leaf.clone(),
            regex: if leaf.match_type == MatchType::Regex {
                compile_regex(&leaf.pattern)
            } else {
                None
            },
        },
    }
}

/// 按 match_type 在文本中替换命中片段为 replacement（regex 支持捕获组 $1；编译失败 fail-open）。
/// `validator` 非空时只替换过了校验位的片段（票 09：Luhn 挂掉的 16 位数字保持原样）。
pub(crate) fn replace_match(
    match_type: MatchType,
    regex: &Option<Arc<Regex>>,
    pattern: &str,
    validator: &str,
    s: &str,
    replacement: &str,
) -> String {
    match match_type {
        MatchType::Regex => match regex.as_ref() {
            Some(re) if validator.is_empty() => re.replace_all(s, replacement).into_owned(),
            Some(re) => re
                .replace_all(s, |caps: &regex::Captures| {
                    let hit = &caps[0];
                    if !validators::validate(validator, hit) {
                        return hit.to_string();
                    }
                    let mut out = String::new();
                    caps.expand(replacement, &mut out);
                    out
                })
                .into_owned(),
            None => s.to_string(),
        },
        // 校验器跑在命中片段（= pattern 本身）上，与 leaf_matches 同口径，不跑整段文本。
        MatchType::Contains => {
            if pattern.is_empty() || !validators::validate(validator, pattern) {
                s.to_string()
            } else {
                s.replace(pattern, replacement)
            }
        }
        MatchType::Exact => {
            if s == pattern && validators::validate(validator, pattern) {
                replacement.to_string()
            } else {
                s.to_string()
            }
        }
    }
}

/// 改写动作（mask/override）用的命中模式：条件树内指定 target 的叶子集合。
pub(crate) struct RewriteLeaf {
    pub match_type: MatchType,
    pub regex: Option<Arc<Regex>>,
    pub pattern: String,
    pub validator: String,
}

/// 编译正则，附带 size/dfa 上限防护。失败返回 None（调用方记日志 + 跳过）。
fn compile_regex(pattern: &str) -> Option<Arc<Regex>> {
    aidog_middleware_sdk::matcher(pattern).ok().map(Arc::new)
}

/// 收集条件树内指定 target 的叶子（mask/override 按这些 pattern 替换文本命中片段）。
///
/// **Not 子树整棵跳过**：取反节点里的 pattern 表达的是「不该出现的东西」，
/// 把它当改写模式会把用户想保留的文本抹掉（票 09）。
pub(crate) fn collect_patterns(node: &CompiledNode, target: Target) -> Vec<RewriteLeaf> {
    fn walk(node: &CompiledNode, target: Target, out: &mut Vec<RewriteLeaf>) {
        match node {
            CompiledNode::All(cs) | CompiledNode::Any(cs) => {
                cs.iter().for_each(|c| walk(c, target, out))
            }
            CompiledNode::Not(_) => {}
            CompiledNode::Leaf { leaf, regex } => {
                if leaf.target == target {
                    out.push(RewriteLeaf {
                        match_type: leaf.match_type,
                        regex: regex.clone(),
                        pattern: leaf.pattern.clone(),
                        validator: leaf.validator.clone(),
                    });
                }
            }
        }
    }
    let mut out = Vec::new();
    walk(node, target, &mut out);
    out
}
