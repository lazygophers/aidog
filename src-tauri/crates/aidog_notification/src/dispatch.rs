//! 核心分发入口（票 04 重写：规则驱动）。
//!
//! 流程：action_key 解析 → 语义类型/级别判定（event 优先；透传 raw 事件名自成类型）→
//! 规则引擎 evaluate（settings.rules 空 = 未迁移/未配置 → 预置 6 条）→ 命中规则经
//! DedupGate 频控后**并集**渠道：本地 popup/sound/tts/inbox + 外部渠道（无配置旁路，
//! fire-and-forget）。免打扰总闸压掉打断性渠道（规则 bypass_dnd 穿透）；总开关 OFF 整体旁路。
//!
//! per_event / per_type 不再控制通道（票 04 起），仅存**模板**（正文渲染沿用两级模板选择）；
//! per_event 仍控制 hook 注入面（aidog_core::hooks，不在本 crate）。

use std::collections::HashMap;
use std::sync::Arc;

use super::channels::{self, ExternalChannel};
use super::render::{BRAND_FALLBACK, DispatchResult, default_title, render};
use super::rules::{Channel, MatchInput, dedup_gate, rule_matches};
use super::semantic::severity_for_type;
use super::tts::show_popup;
use super::vars::substitute_vars_fill_empty;
use aidog_ctx::AppCtx;
use aidog_db::Db;
use aidog_db::models::{NotifType, PROXY_SEMANTIC_EVENTS, default_template_for_event};

/// 核心分发入口。
///
/// `ctx` 为可选 [`AppCtx`]（无头测试 / 端点未带 ctx 时为 None，则跳过 popup/sound/emit，仅落库）。
pub async fn dispatch(
    db: &Arc<Db>,
    ctx: Option<&dyn AppCtx>,
    event: Option<&str>,
    type_str: &str,
    content: Option<&str>,
    vars: &HashMap<String, String>,
) -> DispatchResult {
    let settings = aidog_db::get_notification_settings(db).await;

    // 应用行为追踪 key：与日志 trace_id / 代理 request_id 同口径，标识「触发本次通知的那次操作」。
    // 来源优先级：① 调用方 vars 已带 request_id（如 /api/notify 脚本透传）> ② 当前活跃 span 的
    // trace_id / request_id > ③ new_trace_id() 兜底。注入 vars 供模板引用 + 写入日志便于串回触发来源。
    let action_key = vars
        .get("request_id")
        .map(|s| s.trim().to_string())
        .filter(|s| !s.is_empty())
        .or_else(aidog_db::logging::current_trace_id)
        .unwrap_or_else(aidog_db::logging::new_trace_id);
    // 会话名：类型 / 事件两条路径都显式注入（取不到 = 空串，可选占位 `{ · |session_name}` 据此整段消失）。
    let session_name = super::session_name::resolve(db, vars).await;
    let lang = aidog_db::get_app_lang(db).await;
    let vars_owned: HashMap<String, String> = {
        let mut v = vars.clone();
        v.insert("request_id".to_string(), action_key.clone());
        v.insert("session_name".to_string(), session_name);
        if let Some(a) = event.and_then(|e| super::action::derive_action(e, vars, lang)) {
            v.entry("action".to_string()).or_insert(a);
        }
        v
    };
    let vars = &vars_owned;
    tracing::info!(
        request_id = %action_key,
        event = ?event,
        notif_type = %type_str,
        "notify: dispatch",
    );

    // 语义类型：event 非空优先（CC 事件名 / proxy 语义事件 / 透传 raw 名），否则 type_str（Codex）。
    let typ = event
        .filter(|e| !e.is_empty())
        .unwrap_or(type_str)
        .to_string();
    let severity = severity_for_type(&typ);
    // 来源：proxy 语义事件 / CC hook 事件 / 外部脚本（api）。
    let source = if PROXY_SEMANTIC_EVENTS.contains(&typ.as_str()) {
        "proxy"
    } else if event.is_some_and(|e| !e.is_empty()) {
        "hook"
    } else {
        "api"
    };
    // 渲染兜底类型（未知/透传名 → TaskComplete 的默认模板），通道不再看它。
    let notif_type = NotifType::from_str_or_default(&typ);

    // 标题/正文：event 路径沿用 per_event 模板 > 事件默认模板 > 类型默认（fill_empty 防裸 {x}）；
    // type 路径沿用 render（per_type 模板 / content / 类型默认）。
    let (title, body) = if let Some(ev) = event.filter(|e| !e.is_empty()) {
        let raw_body = settings
            .event_setting(ev)
            .map(|es| es.template.clone())
            .filter(|t| !t.trim().is_empty())
            .unwrap_or_else(|| {
                let dft = default_template_for_event(lang, ev);
                if !dft.is_empty() {
                    dft.to_string()
                } else {
                    notif_type.default_template(lang).to_string()
                }
            });
        let mut bvars = vars.clone();
        if bvars.get("project").is_none_or(|s| s.trim().is_empty()) {
            bvars.insert("project".to_string(), BRAND_FALLBACK.to_string());
        }
        let body = substitute_vars_fill_empty(&raw_body, &bvars);
        let title = vars
            .get("project")
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| ev.to_string());
        (title, body)
    } else {
        let setting = settings.type_setting(notif_type);
        render(notif_type, lang, setting.template.as_str(), content, vars)
    };

    // 总开关 OFF → 整体旁路。
    if !settings.enabled {
        return DispatchResult {
            dispatched: false,
            title,
            body,
            tts: false,
            popup: false,
            sound: false,
            inbox: false,
            inbox_id: None,
        };
    }

    // 规则匹配 + 频控 + 渠道并集（免打扰压打断性渠道；bypass_dnd 穿透）。
    let input = MatchInput {
        typ: &typ,
        severity: severity.as_str(),
        vars,
    };
    let rules = settings.effective_rules();
    let now_ms = aidog_db::now();
    let dedup_key = format!(
        "{}:{}",
        typ,
        vars.get("platform_id").map(String::as_str).unwrap_or("")
    );
    let gate = dedup_gate();
    let mut do_popup = false;
    let mut do_sound = false;
    let mut do_tts = false;
    let mut inbox = false;
    let mut ext: Vec<Channel> = Vec::new();
    for r in rules.iter().filter(|r| rule_matches(r, &input)) {
        if !gate.pass(&r.id, &dedup_key, now_ms, r.action.dedup_window_secs) {
            continue;
        }
        let interruptible = r.action.bypass_dnd || !settings.dnd_enabled;
        for ch in &r.action.channels {
            match ch {
                Channel::Popup => do_popup |= interruptible,
                Channel::Sound => do_sound |= interruptible,
                // TTS 仍与全局 tts_enabled 取与（沿用旧语义）。
                Channel::Tts => do_tts |= interruptible && settings.tts_enabled,
                Channel::Inbox => inbox = true,
                external => {
                    if interruptible {
                        ext.push(*external);
                    }
                }
            }
        }
    }

    // permission_prompt 与已启用的 PermissionRequest 重复 → 只写通知记录。
    if event.is_some_and(|e| super::action::is_duplicate_permission_prompt(e, vars, &settings)) {
        do_popup = false;
        do_sound = false;
        do_tts = false;
        ext.clear();
        inbox = true;
    }

    if !(do_popup || do_sound || do_tts || inbox || !ext.is_empty()) {
        // 无命中规则（未启用事件 / 无匹配透传类型）→ 不派发，与旧「未启用不派发」一致。
        return DispatchResult {
            dispatched: false,
            title,
            body,
            tts: false,
            popup: false,
            sound: false,
            inbox: false,
            inbox_id: None,
        };
    }

    // 收件箱落库（带 source/severity/vars 快照 + action_key：筛选与来源跳转用）。
    let mut inbox_id = None;
    if inbox {
        match aidog_db::insert_notification_full(
            db,
            &typ,
            &title,
            &body,
            source,
            severity.as_str(),
            vars,
            &action_key,
        )
        .await
        {
            Ok(id) => {
                inbox_id = Some(id);
                record_local_delivery(db, &action_key, "inbox", "success", "", 0).await;
            }
            Err(e) => {
                tracing::warn!(error = %e, "notify: insert inbox failed");
                record_local_delivery(db, &action_key, "inbox", "failed", &e, 0).await;
            }
        }
    }

    // ── 渠道顺序执行（issue #343）：收件箱 → 弹窗 → 提示音 → 系统语音 → 外部渠道。
    // 每个渠道等到终态（写入结束 / 系统提交 / 播放结束 / 请求结束及结果记录）才进下一个；
    // 单渠道失败或超时记录后继续本条其余渠道与后续通知；队列层不新增重试。

    // 弹窗（系统提交即终态，不等用户关闭；title 空时退化类型默认名，防空标题）。
    if do_popup && let Some(ctx) = ctx {
        let popup_title = if title.is_empty() {
            default_title(notif_type, lang)
        } else {
            title.as_str()
        };
        show_popup(ctx, popup_title, &body);
        record_local_delivery(db, &action_key, "popup", "success", "", 0).await;
    }
    // 提示音：有限等待真实播放结束（无头测试 ctx=None 跳过实际播音）。
    if do_sound && ctx.is_some() {
        let started = std::time::Instant::now();
        // text 带标题仅为日志 / 测试事件可辨识；SystemAudio 提示音忽略文本（固定系统音）。
        let out = crate::audio::play_audio(crate::audio::AudioKind::Sound, title.clone()).await;
        record_audio_result(db, &action_key, "sound", &out, started).await;
    }
    // 系统语音：提示音结束后才开始；等待播报结束或停止确认。
    if do_tts {
        let speak_text = if body.is_empty() {
            title.clone()
        } else {
            body.clone()
        };
        let started = std::time::Instant::now();
        let out = crate::audio::play_audio(crate::audio::AudioKind::Speech, speak_text).await;
        record_audio_result(db, &action_key, "tts", &out, started).await;
    }

    // 外部渠道：顺序投递到请求结束与结果记录（既有渠道顺序与渠道内部重试不变；
    // 不新增队列层重试）。无 tokio runtime（纯同步执行器直调）→ 跳过（同旧 idiom）。
    if !ext.is_empty() && tokio::runtime::Handle::try_current().is_ok() {
        let chans = settings.channels.clone();
        for ch in ext {
            let Some(kind) = map_external(ch) else { continue };
            if channels::configured(kind, &chans) {
                channels::deliver_external(db, kind, &chans, &title, &body, &action_key).await;
            }
        }
    }

    DispatchResult {
        dispatched: true,
        title,
        body,
        tts: do_tts,
        popup: do_popup,
        sound: do_sound,
        inbox,
        inbox_id,
    }
}

/// 本地渠道（inbox / popup / sound / tts）终态留痕，供「渠道今日投递数」统计；写失败只告警。
async fn record_local_delivery(db: &Arc<Db>, action_key: &str, channel: &str, status: &str, error: &str, duration_ms: i64) {
    if let Err(e) =
        aidog_db::insert_notification_delivery(db, action_key, channel, status, error, duration_ms).await
    {
        tracing::warn!(channel, error = %e, "notify: insert local delivery record failed");
    }
}

/// 音频渠道终态记录：成功 / 失败（含超时与音频隔离）都落 notification_delivery。
async fn record_audio_result(
    db: &Arc<Db>,
    action_key: &str,
    channel: &str,
    out: &crate::audio::AudioOutcome,
    started: std::time::Instant,
) {
    if out.ok {
        tracing::debug!(channel, "notify: audio finished");
        record_local_delivery(db, action_key, channel, "success", "", started.elapsed().as_millis() as i64).await;
        return;
    }
    tracing::warn!(channel, error = %out.error, timed_out = out.timed_out, "notify: audio channel failed");
    let duration_ms = started.elapsed().as_millis() as i64;
    if let Err(e) = aidog_db::insert_notification_delivery(
        db,
        action_key,
        channel,
        "failed",
        &out.error,
        duration_ms,
    )
    .await
    {
        tracing::warn!(error = %e, "notify: insert audio failure record failed");
    }
}

/// 规则渠道 → 外部渠道种类（本地 4 形态返回 None）。
fn map_external(ch: Channel) -> Option<ExternalChannel> {
    match ch {
        Channel::Webhook => Some(ExternalChannel::Webhook),
        Channel::Telegram => Some(ExternalChannel::Telegram),
        Channel::Bark => Some(ExternalChannel::Bark),
        Channel::Discord => Some(ExternalChannel::Discord),
        Channel::Slack => Some(ExternalChannel::Slack),
        Channel::Email => Some(ExternalChannel::Email),
        Channel::Feishu => Some(ExternalChannel::Feishu),
        Channel::Popup | Channel::Inbox | Channel::Sound | Channel::Tts => None,
    }
}

#[cfg(test)]
#[path = "test_dispatch.rs"]
mod test_dispatch;
