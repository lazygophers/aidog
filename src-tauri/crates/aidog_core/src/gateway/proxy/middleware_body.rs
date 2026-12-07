//! 同协议透传 body 的 middleware 文本改写（`.scratch/field-adapt/` 票 02）。
//!
//! **为什么在协议层而不是引擎里**：middleware 引擎的改写实现只认 `ChatRequest` 抽象
//! （`aidog_middleware/src/inbound.rs`），同协议透传分支用的是客户端原体 `Value`，不经
//! `parse_incoming_request`，因此用户配的 mask/override/inject 规则历史上在透传路径上
//! **完全不生效**（脱敏被绕过 = 安全缺口）。修法是给引擎加一条 `Value` 层入口
//! （`MiddlewareEngine::apply_inbound_texts`），协议知识留在本模块：
//! 本模块按 wire 协议把 body 内可读文本抽成文本槽 → 引擎做条件求值与片段替换 →
//! 本模块按同一遍历顺序写回。middleware crate 不引入任何协议知识。
//!
//! **只作用于透传分支**：转换分支的 mask/inject 已在分叉前作用于 `chat_req`
//! （`forward.rs` 的 platform 层挂载点），两处都跑会把 `system_append` 注入两遍。
//!
//! **block 不在本模块**：block 在分叉前判定并直接返回 403，两条路径本来就都生效。

use aidog_db::models::MiddlewareSettings;
use aidog_middleware::placeholder::{ScrubMap, is_session_field};
use aidog_middleware::{InboundInject, InboundTexts, MiddlewareEngine};
use serde_json::Value;

use crate::gateway::models::Protocol;

/// 文本槽所属侧：与 `ChatRequest` 的 `system` / `messages` 二分对齐（规则 `fields` 按此限定）。
#[derive(Clone, Copy, PartialEq, Eq)]
enum Side {
    System,
    Messages,
}

/// 透传 body 上应用 middleware 入站改写。返回是否真的改写了 body（调用方记日志）。
///
/// 无命中规则时**一个字节都不动**（不写回、不注入），保证「无规则透传逐字节不变」。
///
/// `req_headers`：proxy_log 已脱敏的客户端请求头 JSON，与 chat_req 层同源；
/// 不传则 header 条件驱动的 mask/override 在透传分支不命中（票 03 补齐）。
#[allow(clippy::too_many_arguments)]
pub(crate) fn apply_middleware_body(
    engine: &MiddlewareEngine,
    settings: &MiddlewareSettings,
    body: &mut Value,
    wire: &Protocol,
    model: &str,
    group_key: Option<&str>,
    platform_id: i64,
    req_headers: Option<&str>,
) -> bool {
    let mut texts = collect_slots(body, wire, model);
    let before = (texts.system.clone(), texts.messages.clone());

    engine.apply_inbound_texts(settings, &mut texts, group_key, platform_id, req_headers);

    let rewritten = before.0 != texts.system || before.1 != texts.messages;
    if !rewritten && texts.injects.is_empty() {
        return false;
    }
    if rewritten {
        write_slots(body, wire, &texts);
    }
    for op in &texts.injects {
        match op {
            InboundInject::SystemAppend(v) => append_system(body, wire, v),
            InboundInject::BodySet { target, value } => {
                if let Some(obj) = body.as_object_mut() {
                    obj.insert(target.clone(), Value::String(value.clone()));
                }
            }
        }
    }
    true
}

fn texts_push(dst: &mut Vec<String>, s: &str) {
    dst.push(s.to_string());
}

/// 按 wire 协议把 body 内 system / messages 文本抽进文本槽。
fn collect_slots<'a>(body: &mut Value, wire: &Protocol, model: &'a str) -> InboundTexts<'a> {
    let mut texts = InboundTexts::new(model);
    for side in [Side::System, Side::Messages] {
        let mut sink = |s: &str| -> Option<String> {
            match side {
                Side::System => texts_push(&mut texts.system, s),
                Side::Messages => texts_push(&mut texts.messages, s),
            }
            None
        };
        visit_texts(body, wire, side, &mut sink);
    }
    texts
}

/// 与 [`collect_slots`] 同遍历顺序把文本槽写回 body。
fn write_slots(body: &mut Value, wire: &Protocol, texts: &InboundTexts<'_>) {
    for side in [Side::System, Side::Messages] {
        let slots = match side {
            Side::System => &texts.system,
            Side::Messages => &texts.messages,
        };
        let mut i = 0usize;
        let mut writer = |_: &str| -> Option<String> {
            let next = slots.get(i).cloned();
            i += 1;
            next
        };
        visit_texts(body, wire, side, &mut writer);
    }
}

/// 最终出站 body 上执行可还原 mask（中间件 Reversible Mask）。
/// 返回本请求映射表（无命中 = 空表，body 一个字节不动）；`Err` = 应用失败，调用方 fail-closed。
#[allow(clippy::too_many_arguments)]
pub(crate) fn apply_reversible_mask_body(
    engine: &MiddlewareEngine,
    settings: &MiddlewareSettings,
    body: &mut Value,
    wire: &Protocol,
    model: &str,
    group_key: Option<&str>,
    platform_id: i64,
    req_headers: Option<&str>,
) -> Result<ScrubMap, String> {
    let mut texts = collect_slots(body, wire, model);
    let before = (texts.system.clone(), texts.messages.clone());
    let mut map = engine.apply_reversible_texts(settings, &mut texts, group_key, platform_id, req_headers)?;
    if before.0 != texts.system || before.1 != texts.messages {
        write_slots(body, wire, &texts);
    }
    // 「全部内容」步骤第二趟：在上一趟写回后的 body 上抽全部字符串叶子。分两趟而非同槽并存，
    // 避免 scoped 与 all 规则改同一叶子时后写覆盖先写；上一趟的占位符对本趟不可见。
    if engine.reversible_wants_all(settings, group_key, platform_id, model) {
        let mut all = InboundTexts::new(model);
        all.all = collect_all(body);
        let before_all = all.all.clone();
        let m2 = engine.apply_reversible_texts(settings, &mut all, group_key, platform_id, req_headers)?;
        if before_all != all.all {
            write_all(body, &all.all);
        }
        map.extend(&m2);
    }
    Ok(map)
}

type FixedObserver = std::sync::Arc<dyn Fn(i64, &str) + Send + Sync>;

pub(super) fn fixed_mask_observer(db: &std::sync::Arc<aidog_db::Db>, request_id: &str) -> FixedObserver {
    let db = db.clone();
    let request_id = request_id.to_owned();
    let seen = std::sync::Mutex::new(std::collections::HashSet::new());
    std::sync::Arc::new(move |id, name| {
        if !seen.lock().expect("fixed mask observation").insert(id) {
            return;
        }
        let (db, request_id, name) = (db.clone(), request_id.clone(), name.to_owned());
        let now = aidog_db::now() / 1000;
        tokio::spawn(async move {
            if aidog_db::redaction_record_fixed(&db, request_id, id, name, now).await.is_err() {
                tracing::warn!("could not store fixed mask event");
            }
        });
    })
}

pub(super) fn observe_fixed_masks<T>(
    db: &std::sync::Arc<aidog_db::Db>, request_id: &str, apply: impl FnOnce() -> T,
) -> T {
    aidog_middleware::observe_fixed_masks(fixed_mask_observer(db, request_id), apply)
}

pub(crate) struct RestoreMappings {
    pub(super) map: std::sync::Arc<ScrubMap>,
    ids: std::collections::HashMap<String, i64>,
}

impl RestoreMappings {
    fn temporary(map: ScrubMap) -> Self {
        Self { map: std::sync::Arc::new(map), ids: Default::default() }
    }

    pub(super) fn stream_coalescer(&self) -> aidog_middleware::placeholder::SseStreamRestorer {
        let mut map = ScrubMap::new();
        map.extend(&self.map);
        map.set_restore_guard(|_| false);
        aidog_middleware::placeholder::SseStreamRestorer::new(std::sync::Arc::new(map))
    }

    pub(super) async fn authorize(&self, db: &aidog_db::Db, text: &str, sse: bool) -> Option<std::sync::Arc<ScrubMap>> {
        use aidog_middleware::placeholder::{PLACEHOLDER_RE, SseStreamRestorer};
        let tokens = PLACEHOLDER_RE.find_iter(text)
            .map(|m| m.as_str())
            .filter(|token| self.map.get(token).is_some())
            .collect::<std::collections::HashSet<_>>();
        if tokens.is_empty() {
            return None;
        }
        if self.ids.is_empty() {
            return Some(self.map.clone());
        }
        let mut probe_map = ScrubMap::new();
        let hits = std::sync::Arc::new(std::sync::Mutex::new(std::collections::HashSet::new()));
        if sse {
            for token in &tokens {
                probe_map.insert(token, "");
            }
            let hits = hits.clone();
            let ids = self.ids.clone();
            probe_map.set_restore_guard(move |token| {
                if let Some(id) = ids.get(token) {
                    hits.lock().expect("SSE redaction hits").insert(*id);
                }
                false
            });
            let mut probe = SseStreamRestorer::from_assembled_frames(std::sync::Arc::new(probe_map));
            probe.push_bytes(text.as_bytes());
            probe.finish();
        } else {
            hits.lock().expect("redaction hits").extend(tokens.iter().filter_map(|token| self.ids.get(*token).copied()));
        }
        let ids = hits.lock().expect("redaction hits").iter().copied().collect::<Vec<_>>();
        if ids.is_empty() {
            return None;
        }
        let authorized = match aidog_db::redaction_use_batch(db, ids).await {
            Ok(ids) => ids.into_iter().collect::<std::collections::HashSet<_>>(),
            Err(_) => {
                tracing::warn!("could not authorize restoration of redaction mappings");
                return None;
            }
        };
        let mut allowed = ScrubMap::new();
        for token in tokens {
            if self.ids.get(token).is_some_and(|id| authorized.contains(id))
                && let Some(original) = self.map.get(token)
            {
                allowed.insert(token, original);
            }
        }
        (!allowed.is_empty()).then(|| std::sync::Arc::new(allowed))
    }
}

/// Resolve only originals produced by this attempt's rules.
pub(crate) async fn persist_reversible_mask(
    db: std::sync::Arc<aidog_db::Db>,
    body: &mut Value,
    temporary: ScrubMap,
) -> RestoreMappings {
    use std::collections::{HashMap, HashSet};

    let mut surviving = ScrubMap::new();
    visit_all(body, &mut |text| {
        for matched in aidog_middleware::placeholder::PLACEHOLDER_RE.find_iter(text) {
            let token = matched.as_str();
            if let Some(original) = temporary.get(token) {
                surviving.insert(token, original);
            }
        }
        None
    });
    let temporary = surviving;
    if temporary.is_empty() {
        return RestoreMappings::temporary(temporary);
    }
    let now = aidog_db::now() / 1000;
    let originals = temporary.iter().map(|(_, value)| value.clone()).collect::<HashSet<_>>();
    let records = match aidog_db::redaction_get_or_create_batch(&db, originals.into_iter().collect(), now).await {
        Ok(records) => records,
        Err(_) => {
            tracing::warn!("could not persist reversible mask; using request-local mapping");
            return RestoreMappings::temporary(temporary);
        }
    };
    let ids = records.iter().map(|record| record.id).collect::<Vec<_>>();
    if !matches!(aidog_db::redaction_use_batch(&db, ids).await, Ok(used) if used.len() == records.len()) {
        tracing::warn!("could not renew reversible mask; using request-local mapping");
        return RestoreMappings::temporary(temporary);
    }
    let by_original = records.iter().map(|r| (r.original.as_str(), r.placeholder.as_str())).collect::<HashMap<_, _>>();
    let remap = temporary.iter().filter_map(|(token, original)| {
        by_original.get(original.as_str()).map(|replacement| (token.as_str(), *replacement))
    }).collect::<HashMap<_, _>>();
    visit_all(body, &mut |text| {
        let replaced = aidog_middleware::placeholder::PLACEHOLDER_RE.replace_all(text, |cap: &regex::Captures<'_>| {
            let token = cap.get(0).expect("full match").as_str();
            remap.get(token).copied().unwrap_or(token).to_owned()
        });
        match replaced {
            std::borrow::Cow::Owned(value) => Some(value),
            std::borrow::Cow::Borrowed(_) => None,
        }
    });
    let mut map = ScrubMap::new();
    let mut ids = HashMap::with_capacity(records.len());
    for record in records {
        map.insert(&record.placeholder, &record.original);
        ids.insert(record.placeholder, record.id);
    }
    RestoreMappings { map: std::sync::Arc::new(map), ids }
}

// ───────────────────────── 文本槽遍历（wire 协议分叉） ─────────────────────────

/// 按 wire 协议遍历 body 内某一侧的可读文本槽。`f` 返回 `Some(new)` 即原地改写，
/// `None` 表示只读。收集与写回共用本函数，保证两趟遍历顺序严格一致。
fn visit_texts(
    body: &mut Value,
    wire: &Protocol,
    side: Side,
    f: &mut dyn FnMut(&str) -> Option<String>,
) {
    let Some(obj) = body.as_object_mut() else {
        return;
    };
    match wire {
        Protocol::Anthropic => match side {
            Side::System => {
                if let Some(s) = obj.get_mut("system") {
                    visit_content(s, f);
                }
            }
            Side::Messages => {
                if let Some(Value::Array(msgs)) = obj.get_mut("messages") {
                    for m in msgs.iter_mut() {
                        if let Some(c) = m.get_mut("content") {
                            visit_content(c, f);
                        }
                    }
                }
            }
        },
        // OpenAI 无独立 system 字段：role=system|developer 的消息即 system 侧
        // （与 parse_incoming_request 把它们提到 chat_req.system 的口径一致）。
        Protocol::OpenAI => {
            if let Some(Value::Array(msgs)) = obj.get_mut("messages") {
                for m in msgs.iter_mut() {
                    let is_sys = matches!(
                        m.get("role").and_then(|r| r.as_str()),
                        Some("system") | Some("developer")
                    );
                    if is_sys != (side == Side::System) {
                        continue;
                    }
                    if let Some(c) = m.get_mut("content") {
                        visit_content(c, f);
                    }
                }
            }
        }
        // completions 无 system 概念，正文只有 prompt（字符串或字符串数组）。
        Protocol::OpenAICompletions => {
            if side == Side::Messages
                && let Some(p) = obj.get_mut("prompt")
            {
                match p {
                    Value::Array(items) => items.iter_mut().for_each(|i| visit_str(i, f)),
                    other => visit_str(other, f),
                }
            }
        }
        Protocol::OpenAIResponses => match side {
            Side::System => {
                if let Some(s) = obj.get_mut("instructions") {
                    visit_content(s, f);
                }
            }
            Side::Messages => {
                if let Some(input) = obj.get_mut("input") {
                    match input {
                        Value::Array(items) => {
                            for it in items.iter_mut() {
                                match it.get_mut("content") {
                                    Some(c) => visit_content(c, f),
                                    None => visit_str(it, f),
                                }
                            }
                        }
                        other => visit_str(other, f),
                    }
                }
            }
        },
        Protocol::Gemini => match side {
            Side::System => {
                // camelCase 为 REST 规范形态，snake_case 为部分 SDK 写法，两者都认。
                for k in ["systemInstruction", "system_instruction"] {
                    if let Some(si) = obj.get_mut(k) {
                        visit_parts(si, f);
                    }
                }
            }
            Side::Messages => {
                if let Some(Value::Array(items)) = obj.get_mut("contents") {
                    for c in items.iter_mut() {
                        visit_parts(c, f);
                    }
                }
            }
        },
        // 其余枚举值不是 wire 协议（平台类型），不会作为 endpoint 协议出现
        _ => {}
    }
}

/// content 形态：字符串，或 block/part 数组（凡带字符串 `text` 字段的块都算可读文本，
/// 覆盖 anthropic text block / openai text part / responses input_text|output_text）。
/// thinking / tool_use / image 等无 `text` 字段的块天然跳过。
fn visit_content(v: &mut Value, f: &mut dyn FnMut(&str) -> Option<String>) {
    match v {
        Value::Array(blocks) => {
            for b in blocks.iter_mut() {
                if let Some(t) = b.get_mut("text") {
                    visit_str(t, f);
                }
            }
        }
        other => visit_str(other, f),
    }
}

/// Gemini Content 节点：`parts[].text`。
fn visit_parts(node: &mut Value, f: &mut dyn FnMut(&str) -> Option<String>) {
    if let Some(Value::Array(parts)) = node.get_mut("parts") {
        for p in parts.iter_mut() {
            if let Some(t) = p.get_mut("text") {
                visit_str(t, f);
            }
        }
    }
}

fn visit_str(v: &mut Value, f: &mut dyn FnMut(&str) -> Option<String>) {
    if let Value::String(s) = v
        && let Some(new) = f(s)
    {
        *s = new;
    }
}

/// 「全部内容」范围遍历：body 内全部 JSON 字符串叶子，跳过下列写死名单（不可配置）。
/// 收集与写回共用本函数，保证两趟顺序一致。
///
/// 跳过名单：
/// - 顶层 `model`；
/// - session id 字段（`is_session_field`，硬边界：sessionId 不在过滤范围）；
/// - 工具调用 id：键 `id` / `tool_use_id` / `tool_call_id` / `call_id` 的字符串值；
/// - thinking：`signature`，以及 `thinking` 文本（上游按签名校验原文，改了整请求被拒）；
///   redacted_thinking 的 `data`；
/// - 媒体 base64：`source.type == "base64"` 的 `data`、`input_audio.data`、
///   gemini `inlineData|inline_data.data`、`file_data`、任何 `data:...;base64,` URL。
fn visit_all(v: &mut Value, f: &mut dyn FnMut(&str) -> Option<String>) {
    visit_all_node(v, true, None, f);
}

fn visit_all_node(
    v: &mut Value,
    top: bool,
    parent_key: Option<&str>,
    f: &mut dyn FnMut(&str) -> Option<String>,
) {
    match v {
        Value::String(s) => {
            if !(s.starts_with("data:") && s.contains(";base64,"))
                && let Some(new) = f(s)
            {
                *s = new;
            }
        }
        Value::Array(items) => items.iter_mut().for_each(|i| visit_all_node(i, false, None, f)),
        Value::Object(obj) => {
            let ty = obj.get("type").and_then(|t| t.as_str()).unwrap_or("").to_string();
            for (k, val) in obj.iter_mut() {
                let k = k.as_str();
                let skip = (top && k == "model")
                    || is_session_field(top, parent_key, k)
                    || matches!(k, "id" | "tool_use_id" | "tool_call_id" | "call_id" | "file_data")
                    || (k == "signature" && matches!(ty.as_str(), "thinking" | "redacted_thinking"))
                    || (k == "thinking" && ty == "thinking")
                    || (k == "data"
                        && (ty == "redacted_thinking"
                            || ty == "base64"
                            || matches!(parent_key, Some("input_audio" | "inlineData" | "inline_data"))));
                if skip && val.is_string() {
                    continue;
                }
                visit_all_node(val, false, Some(k), f);
            }
        }
        _ => {}
    }
}

/// 「全部内容」槽：抽出全部字符串叶子。
fn collect_all(body: &mut Value) -> Vec<String> {
    let mut out = Vec::new();
    visit_all(body, &mut |s: &str| {
        out.push(s.to_string());
        None
    });
    out
}

fn write_all(body: &mut Value, slots: &[String]) {
    let mut i = 0usize;
    visit_all(body, &mut |_: &str| {
        let next = slots.get(i).cloned();
        i += 1;
        next
    });
}

// ───────────────────────── inject: system_append 写回 ─────────────────────────

/// `system_append` 按 wire 协议写回。缺 system 结构时按协议规范形态补建。
fn append_system(body: &mut Value, wire: &Protocol, value: &str) {
    let Some(obj) = body.as_object_mut() else {
        return;
    };
    match wire {
        Protocol::Anthropic => match obj.get_mut("system") {
            Some(Value::String(s)) => *s = format!("{s}\n{value}"),
            Some(Value::Array(blocks)) => {
                blocks.push(serde_json::json!({"type": "text", "text": value}))
            }
            _ => {
                obj.insert("system".to_string(), Value::String(value.to_string()));
            }
        },
        Protocol::OpenAI => {
            let msgs = obj
                .entry("messages".to_string())
                .or_insert_with(|| Value::Array(Vec::new()));
            let Some(arr) = msgs.as_array_mut() else {
                return;
            };
            let existing = arr.iter_mut().find(|m| {
                matches!(
                    m.get("role").and_then(|r| r.as_str()),
                    Some("system") | Some("developer")
                ) && m.get("content").map(|c| c.is_string()).unwrap_or(false)
            });
            match existing {
                Some(m) => {
                    if let Some(Value::String(s)) = m.get_mut("content") {
                        *s = format!("{s}\n{value}");
                    }
                }
                None => arr.insert(0, serde_json::json!({"role": "system", "content": value})),
            }
        }
        Protocol::OpenAIResponses => match obj.get_mut("instructions") {
            Some(Value::String(s)) => *s = format!("{s}\n{value}"),
            _ => {
                obj.insert("instructions".to_string(), Value::String(value.to_string()));
            }
        },
        Protocol::Gemini => {
            let key = if obj.contains_key("system_instruction") {
                "system_instruction"
            } else {
                "systemInstruction"
            };
            let si = obj
                .entry(key.to_string())
                .or_insert_with(|| serde_json::json!({"parts": []}));
            match si.get_mut("parts").and_then(|p| p.as_array_mut()) {
                Some(parts) => parts.push(serde_json::json!({"text": value})),
                None => *si = serde_json::json!({"parts": [{"text": value}]}),
            }
        }
        // completions 协议无 system 角色，无处可注入（inject 对其为 no-op）。
        _ => {
            tracing::debug!(
                ?wire,
                "middleware inject system_append: protocol has no system slot, skipped"
            );
        }
    }
}

#[cfg(test)]
#[path = "test_middleware_body.rs"]
mod test_middleware_body;
