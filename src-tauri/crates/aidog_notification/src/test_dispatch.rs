// dispatch 规则驱动接线测试（票 04 重写：通道由规则控制，per_event/per_type 只存模板）。
// 文案断言：mem_db 固定界面语言 zh-Hans，事件默认模板取 locale 中文值，文本确定性等价字面量。
use std::collections::HashMap;
use std::sync::Arc;

use aidog_db::models::{NotificationSettings, Rule, RuleAction, Channel};
use aidog_db::Db;

use super::dispatch;

fn vars(pairs: &[(&str, &str)]) -> HashMap<String, String> {
    pairs.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect()
}

async fn mem_db() -> Arc<Db> {
    let db = Db::new(":memory:").await.unwrap();
    aidog_db::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(())))
        .await
        .unwrap();
    let db = Arc::new(db);
    // 既有断言按中文默认模板写，固定界面语言为简体中文。
    set_locale(&db, "zh-Hans").await;
    db
}

async fn set_locale(db: &Arc<Db>, locale: &str) {
    aidog_db::set_setting(db, aidog_db::models::SetSettingInput {
        scope: "app".to_string(),
        key: "locale".to_string(),
        value: serde_json::json!({ "locale": locale }),
    })
    .await
    .unwrap();
}

#[tokio::test]
async fn event_default_template_follows_app_locale() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    set_locale(&db, "en-US").await;
    let r = dispatch(&db, None, Some("Stop"), "task_complete", None, &vars(&[("project", "P1")])).await;
    assert_eq!(r.body, "P1 task completed");
}

async fn set_rules(db: &Arc<Db>, f: impl FnOnce(&mut NotificationSettings)) {
    let mut s = NotificationSettings::default();
    f(&mut s);
    if s.rules.is_empty() {
        s.rules = aidog_db::models::preset_rules();
    }
    aidog_db::set_setting(db, aidog_db::models::SetSettingInput {
        scope: "notification".to_string(),
        key: "settings".to_string(),
        value: serde_json::to_value(&s).unwrap(),
    })
    .await
    .unwrap();
}

fn user_rule(id: &str, typ: &str, channels: Vec<Channel>, dedup: u32, bypass_dnd: bool) -> Rule {
    Rule {
        id: id.to_string(),
        name: id.to_string(),
        enabled: true,
        preset: false,
        match_type: Some(typ.to_string()),
        condition: None,
        action: RuleAction { channels, bypass_dnd, dedup_window_secs: dedup },
    }
}

#[tokio::test]
async fn presets_deliver_task_complete_all_local_channels() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await; // rules 空 → 预置
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P1")])).await;
    assert!(r.dispatched);
    assert!(r.inbox);
    assert!(r.popup);
    assert!(r.sound);
    assert!(r.tts);
    assert!(r.inbox_id.is_some());
    // 收件箱行带 source=api（无 event、非 proxy 语义）+ severity=info
    let rows = aidog_db::list_notifications(&db, 10).await.unwrap();
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].source, "api");
    assert_eq!(rows[0].severity, "info");
    assert_eq!(rows[0].notif_type, "task_complete");
    assert!(!rows[0].action_key.is_empty());
}

#[tokio::test]
async fn presets_match_cc_hook_event_by_semantic_type() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let r = dispatch(&db, None, Some("Stop"), "", None, &vars(&[("project", "P1")])).await;
    assert!(r.dispatched);
    assert!(r.popup);
    assert!(r.inbox);
    assert!(r.sound);
    assert!(r.tts);
}

#[tokio::test]
async fn breaker_event_source_proxy_and_severity_error() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let r = dispatch(
        &db,
        None,
        Some("breaker_on"),
        "",
        None,
        &vars(&[("platform", "glm_coding"), ("platform_id", "7")]),
    )
    .await;
    assert!(r.dispatched && r.inbox);
    let rows = aidog_db::list_notifications(&db, 10).await.unwrap();
    assert_eq!(rows[0].source, "proxy");
    assert_eq!(rows[0].severity, "error");
    assert_eq!(rows[0].vars.get("platform").map(String::as_str), Some("glm_coding"));
}

#[tokio::test]
async fn no_matching_rule_suppressed() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.rules = vec![user_rule("only-task", "task_complete", vec![Channel::Inbox], 0, false)];
    })
    .await;
    // raw 透传类型无规则命中 → 不派发不落库
    let r = dispatch(&db, None, Some("WhateverRaw"), "", None, &vars(&[])).await;
    assert!(!r.dispatched);
    let rows = aidog_db::list_notifications(&db, 10).await.unwrap();
    assert!(rows.is_empty());
}

#[tokio::test]
async fn master_switch_off_bypasses() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.enabled = false;
    })
    .await;
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P")])).await;
    assert!(!r.dispatched);
    assert!(aidog_db::list_notifications(&db, 10).await.unwrap().is_empty());
}

#[tokio::test]
async fn dnd_suppresses_interruptible_inbox_persists_and_bypass_pierces() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.dnd_enabled = true;
        s.rules = vec![
            user_rule("r-quiet", "error", vec![Channel::Popup, Channel::Inbox], 0, false),
            user_rule("r-pierce", "error", vec![Channel::Sound], 0, true),
        ];
    })
    .await;
    let r = dispatch(&db, None, None, "error", None, &vars(&[])).await;
    // popup 被免打扰压掉（第一条规则），sound 由 bypass_dnd 规则穿透，inbox 恒可落
    assert!(r.dispatched);
    assert!(!r.popup);
    assert!(r.sound);
    assert!(r.inbox);
}

#[tokio::test]
async fn dedup_window_suppresses_second_dispatch() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.rules = vec![user_rule("r-dedup", "quota_exhaust_forecast", vec![Channel::Inbox], 3600, false)];
    })
    .await;
    let v = vars(&[("project", "P"), ("platform_id", "42")]);
    let r1 = dispatch(&db, None, Some("quota_exhaust_forecast"), "", None, &v).await;
    assert!(r1.dispatched);
    let r2 = dispatch(&db, None, Some("quota_exhaust_forecast"), "", None, &v).await;
    assert!(!r2.dispatched, "同 dedup_key 窗口内第二次应被频控");
    assert_eq!(aidog_db::list_notifications(&db, 10).await.unwrap().len(), 1, "窗口内只落一条");
}

#[tokio::test]
async fn action_key_unique_and_prefers_caller_request_id() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    // 调用方 request_id 优先
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("request_id", "abc")])).await;
    assert!(r.dispatched);
    let rows = aidog_db::list_notifications(&db, 10).await.unwrap();
    assert_eq!(rows[0].action_key, "abc");
    // 无 request_id → 非空且两次不同
    let _ = dispatch(&db, None, None, "waiting_input", None, &vars(&[])).await;
    let _ = dispatch(&db, None, None, "waiting_input", None, &vars(&[])).await;
    let rows = aidog_db::list_notifications(&db, 10).await.unwrap();
    let keys: Vec<&String> = rows.iter().map(|n| &n.action_key).collect();
    assert!(keys.iter().all(|k| !k.is_empty()));
    assert_ne!(keys[1], keys[2], "两次触发 key 应不同");
}

#[tokio::test]
async fn event_path_template_fallback_and_fill_empty() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.rules = vec![user_rule("r-stop", "Stop", vec![Channel::Inbox], 0, false)];
    })
    .await;
    // Stop 事件默认模板「{project} 任务完成」；缺 project 注入品牌兜底；专属字段缺失 → 空串
    let r = dispatch(&db, None, Some("Stop"), "", None, &vars(&[])).await;
    assert!(r.dispatched);
    assert!(r.body.ends_with("任务完成"));
    assert!(!r.body.contains("{"), "不残留裸占位：{}", r.body);
    // 事件名做标题（无 project）
    assert_eq!(r.title, "Stop");
}

#[tokio::test]
async fn external_channel_rule_triggers_delivery_record() {
    let _g = crate::audio::audio_test_lock().await;
    // 隔离本机代理（fake endpoint 直连）
    unsafe {
        std::env::set_var("NO_PROXY", "127.0.0.1,localhost");
        std::env::set_var("no_proxy", "127.0.0.1,localhost");
    }
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    std::thread::spawn(move || {
        for _ in 0..4 {
            if let Ok((mut sock, _)) = listener.accept() {
                use std::io::{Read, Write};
                let mut buf = [0u8; 8192];
                let _ = sock.read(&mut buf);
                let resp = "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok";
                let _ = sock.write_all(resp.as_bytes());
            }
        }
    });
    let db = mem_db().await;
    set_rules(&db, |s| {
        s.channels.webhook = Some(aidog_db::models::WebhookCfg {
            url: format!("http://127.0.0.1:{port}/hook"),
            template: String::new(),
        });
        s.rules = vec![user_rule(
            "r-ext",
            "task_complete",
            vec![Channel::Webhook, Channel::Inbox],
            0,
            false,
        )];
    })
    .await;
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P")])).await;
    assert!(r.dispatched && r.inbox);
    // 外部投递是 spawn 的：轮询投递记录（上限 3s）
    let mut found = false;
    for _ in 0..30 {
        tokio::time::sleep(std::time::Duration::from_millis(100)).await;
        let rows = aidog_db::list_notification_deliveries(&db, None, 10).await.unwrap();
        if rows.iter().any(|d| d.channel == "webhook" && d.status == "success") {
            found = true;
            break;
        }
    }
    assert!(found, "webhook 投递记录应出现");
}

// ── 会话名（通知-会话名 票 01）：给定 vars + fixture transcript，断言渲染出的正文 ──
#[tokio::test]
async fn event_default_template_shows_session_name_from_transcript() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let d = tempfile::tempdir().unwrap();
    let p = d.path().join("t.jsonl");
    std::fs::write(&p, "{\"type\":\"custom-title\",\"customTitle\":\"托盘重做\"}\n").unwrap();
    let v = vars(&[
        ("project", "aidog"),
        // 真实 hook 脚本以 `session` 键发 session_id
        ("session", "sess-1"),
        ("transcript_path", p.to_str().unwrap()),
    ]);
    let r = dispatch(&db, None, Some("Stop"), "", None, &v).await;
    assert_eq!(r.body, "aidog · 托盘重做 任务完成");
    // 无名（无 transcript）→ 退回现状，无空的「aidog · 」
    let r2 = dispatch(&db, None, Some("Stop"), "", None, &vars(&[("project", "aidog")])).await;
    assert_eq!(r2.body, "aidog 任务完成");
    // transcript 不存在 → 通知照发，不带名
    let v3 = vars(&[("project", "aidog"), ("session_id", "s3"), ("transcript_path", "/nonexistent/x.jsonl")]);
    let r3 = dispatch(&db, None, Some("Stop"), "", None, &v3).await;
    assert!(r3.dispatched);
    assert_eq!(r3.body, "aidog 任务完成");
}

#[tokio::test]
async fn type_default_template_and_custom_template_session_name() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    // 类型路径默认模板
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "aidog"), ("session_name", "X")])).await;
    assert_eq!(r.body, "aidog · X 完成");
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "aidog")])).await;
    assert_eq!(r.body, "aidog 完成");
    // 自定义模板不变：不含 session_name 的老模板原样
    set_rules(&db, |s| {
        s.per_event.insert(
            "Stop".to_string(),
            serde_json::from_value(serde_json::json!({ "enabled": true, "template": "{project} 老模板" })).unwrap(),
        );
    })
    .await;
    let r = dispatch(&db, None, Some("Stop"), "", None, &vars(&[("project", "aidog"), ("session_name", "X")])).await;
    assert_eq!(r.body, "aidog 老模板");
}

#[tokio::test]
async fn gateway_event_template_has_no_session_name() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let r = dispatch(&db, None, Some("breaker_on"), "", None, &vars(&[("platform", "openai"), ("session_name", "X")])).await;
    assert_eq!(r.body, "openai 熔断触发（连续失败摘除）");
}

#[tokio::test]
async fn permission_request_default_template_uses_action() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let r = dispatch(&db, None, Some("PermissionRequest"), "", None, &vars(&[("project", "P"), ("tool_name", "AskUserQuestion")])).await;
    assert_eq!(r.body, "P 有问题请你做选择");
}

/// R1（issue #344）：语音总开关关闭 → TTS 渠道不启动播放（无 start 事件）；
/// 对照开 → 假执行器收到启动（不真出声）。
#[tokio::test]
async fn tts_disabled_does_not_start_audio() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    crate::audio::set_timeouts(5_000, 5_000);
    let audio = crate::audio::test_audio();
    // 进程级隔离位可能被同二进制更早的音频测试置位：锁内复位，否则对照分支被短路不进执行器。
    crate::audio::reset_audio_suspended();
    *audio.lock().unwrap() = crate::audio::TestAudioState::default();
    set_rules(&db, |s| {
        s.tts_enabled = false;
        s.rules = vec![user_rule("r1-off", "task_complete", vec![Channel::Tts], 0, false)];
    })
    .await;
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P")])).await;
    assert!(!r.tts);
    assert!(
        audio.lock().unwrap().events.iter().all(|(_, ph, _)| *ph != "start"),
        "语音关闭时不得启动播放: {:?}",
        audio.lock().unwrap().events
    );
    // 对照：总开关开（规则 id 不同避开 dedup gate）→ 假执行器收到 start。
    set_rules(&db, |s| {
        s.tts_enabled = true;
        s.rules = vec![user_rule("r1-on", "task_complete", vec![Channel::Tts], 0, false)];
    })
    .await;
    let r2 = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P")])).await;
    assert!(r2.tts);
    assert!(
        audio.lock().unwrap().events.iter().any(|(_, ph, _)| *ph == "start"),
        "开启对照应有播放启动: {:?}",
        audio.lock().unwrap().events
    );
}

#[tokio::test]
async fn notification_permission_prompt_dedup() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    let v = vars(&[("project", "P"), ("notification_type", "permission_prompt"), ("message", "m")]);
    // PermissionRequest 默认 ON → 只落收件箱，不弹窗/播报/提示音
    set_rules(&db, |_| {}).await;
    let r = dispatch(&db, None, Some("Notification"), "", None, &v).await;
    assert!(r.dispatched && r.inbox);
    assert!(!r.popup && !r.tts && !r.sound);
    // PermissionRequest 显式关 → 照常
    set_rules(&db, |s| {
        s.per_event.insert(
            "PermissionRequest".to_string(),
            serde_json::from_value(serde_json::json!({ "enabled": false })).unwrap(),
        );
    })
    .await;
    let r = dispatch(&db, None, Some("Notification"), "", None, &v).await;
    assert!(r.popup && r.tts);
}

// ═══ 合并自 aidog_notification/src/test_vars.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_vars {
use crate::*;
use std::collections::HashMap;

fn vars_from_vars(pairs: &[(&str, &str)]) -> HashMap<String, String> {
    pairs
        .iter()
        .map(|(k, v)| (k.to_string(), v.to_string()))
        .collect()
}

#[test]
fn substitute_known_and_unknown() {
    let v = vars_from_vars(&[("project", "aidog"), ("status", "done")]);
    assert_eq!(substitute_vars("{project} {status}", &v), "aidog done");
    // 未知占位保留
    assert_eq!(substitute_vars("{project} {time}", &v), "aidog {time}");
    // 无占位
    assert_eq!(substitute_vars("plain text", &v), "plain text");
    // 非法键（含空格）原样保留
    assert_eq!(substitute_vars("{not a key}", &v), "{not a key}");
    // 孤立 {
    assert_eq!(substitute_vars("a { b", &v), "a { b");
    // 多字节中文不被切断
    assert_eq!(
        substitute_vars("项目 {project} 完成", &v),
        "项目 aidog 完成"
    );
}

#[test]
fn substitute_all_vars() {
    let v = vars_from_vars(&[
        ("project", "p"),
        ("status", "s"),
        ("time", "t"),
        ("session", "se"),
        ("group", "g"),
    ]);
    assert_eq!(
        substitute_vars("{project}/{status}/{time}/{session}/{group}", &v),
        "p/s/t/se/g"
    );
}

#[test]
fn optional_prefix_placeholder() {
    let named = vars_from_vars(&[("project", "aidog"), ("session_name", "托盘重做")]);
    let empty = vars_from_vars(&[("project", "aidog"), ("session_name", "")]);
    let missing = vars_from_vars(&[("project", "aidog")]);
    let tpl = "{project}{ · |session_name} 完成";
    for f in [substitute_vars, substitute_vars_fill_empty] {
        assert_eq!(f(tpl, &named), "aidog · 托盘重做 完成");
        assert_eq!(f(tpl, &empty), "aidog 完成");
        // 类型路径也不保留缺失的可选占位
        assert_eq!(f(tpl, &missing), "aidog 完成");
    }
    // 普通占位语义不变：类型路径保留未知，事件路径置空
    assert_eq!(substitute_vars("{x}", &missing), "{x}");
    assert_eq!(substitute_vars_fill_empty("{x}", &missing), "");
    // 前缀含空格 / 与普通占位混用 / 多个可选占位
    let v = vars_from_vars(&[("a", "1"), ("b", "")]);
    assert_eq!(substitute_vars("[{ - |a}][{ - |b}]{a}", &v), "[ - 1][]1");
    // 变量名非法 → 原样；前缀含 '{' → 内层 '{' 不被吞
    assert_eq!(substitute_vars("{p|bad name}", &v), "{p|bad name}");
    assert_eq!(substitute_vars("{{ -|a}", &v), "{ -1");
}
}

// ═══ 合并自 aidog_notification/src/test_action.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_action {
use crate::action::*;
use aidog_db::models::NotificationSettings;
use std::collections::HashMap;
use aidog_i18n::Lang;

const ZH: Lang = Lang::ZhCn;

fn v(pairs: &[(&str, &str)]) -> HashMap<String, String> {
    pairs.iter().map(|(k, x)| (k.to_string(), x.to_string())).collect()
}

fn perm(tool: &str) -> Option<String> {
    derive_action("PermissionRequest", &v(&[("tool_name", tool)]), ZH)
}

#[test]
fn permission_action_per_tool() {
    let cases = [
        ("AskUserQuestion", "有问题请你做选择"),
        ("ExitPlanMode", "计划已就绪，请批准"),
        ("Bash", "请求运行命令"),
        ("PowerShell", "请求运行命令"),
        ("Edit", "请求修改文件"),
        ("NotebookEdit", "请求修改文件"),
        ("Write", "请求写入文件"),
        ("WebFetch", "请求访问网页"),
        ("WebSearch", "请求联网搜索"),
        ("Agent", "请求启动子代理"),
        ("mcp__github__create_issue", "请求调用 github 的 create_issue"),
        ("mcp__plugin_x_y__do__it", "请求调用 plugin_x_y 的 do__it"),
        ("MultiEdit", "请求授权使用 MultiEdit"),
    ];
    for (tool, want) in cases {
        assert_eq!(perm(tool).as_deref(), Some(want), "{tool}");
    }
    // 缺 tool_name → 不派生（模板 fill_empty 兜底）
    assert_eq!(derive_action("PermissionRequest", &v(&[]), ZH), None);
    // 非目标事件不派生
    assert_eq!(derive_action("Stop", &v(&[("tool_name", "Bash")]), ZH), None);
}

#[test]
fn notification_action_per_type() {
    let a = |t: &str, m: &str| derive_action("Notification", &v(&[("notification_type", t), ("message", m)]), ZH);
    assert_eq!(a("idle_prompt", "x").as_deref(), Some("空闲一分钟了，在等你回话"));
    assert_eq!(a("elicitation_dialog", "x").as_deref(), Some("MCP 服务请你填写信息"));
    assert_eq!(a("permission_prompt", "x").as_deref(), Some("还在等你授权"));
    assert_eq!(a("plugin_notification", "raw msg").as_deref(), Some("raw msg"));
    assert_eq!(a("weird", "raw msg").as_deref(), Some("raw msg"));
    assert_eq!(a("weird", "").as_deref(), Some("Claude Code 有新通知"));
}

#[test]
fn duplicate_permission_prompt_branches() {
    let n = v(&[("notification_type", "permission_prompt")]);
    let mut s = NotificationSettings::default();
    // per_event 缺省 → PermissionRequest 默认 ON
    assert!(is_duplicate_permission_prompt("Notification", &n, &s));
    // 其它类型 / 其它事件不去重
    assert!(!is_duplicate_permission_prompt("Notification", &v(&[("notification_type", "idle_prompt")]), &s));
    assert!(!is_duplicate_permission_prompt("Stop", &n, &s));
    // 显式关闭 PermissionRequest → 照常提醒
    s.per_event.insert(
        "PermissionRequest".into(),
        serde_json::from_value(serde_json::json!({ "enabled": false })).unwrap(),
    );
    assert!(!is_duplicate_permission_prompt("Notification", &n, &s));
}

#[test]
fn action_follows_lang() {
    let en = |e: &str, p: &[(&str, &str)]| derive_action(e, &v(p), Lang::EnUs);
    assert_eq!(en("PermissionRequest", &[("tool_name", "Bash")]).as_deref(), Some("wants to run a command"));
    assert_eq!(
        en("PermissionRequest", &[("tool_name", "mcp__github__create_issue")]).as_deref(),
        Some("wants to call create_issue on github")
    );
    assert_eq!(en("PermissionRequest", &[("tool_name", "MultiEdit")]).as_deref(), Some("wants permission to use MultiEdit"));
    assert_eq!(en("Notification", &[("notification_type", "weird")]).as_deref(), Some("Claude Code has a new notification"));
    // 用户 / 上游原文（message）不翻译。
    assert_eq!(en("Notification", &[("notification_type", "weird"), ("message", "原文")]).as_deref(), Some("原文"));
}
}

/// 本地渠道（收件箱 / 语音）留痕：notification_delivery 里有 inbox 成功行，供「今日投递数」统计。
#[tokio::test]
async fn local_channels_leave_delivery_records() {
    let _g = crate::audio::audio_test_lock().await;
    let db = mem_db().await;
    set_rules(&db, |_| {}).await;
    let r = dispatch(&db, None, None, "task_complete", None, &vars(&[("project", "P1")])).await;
    assert!(r.inbox && r.tts);
    let rows = aidog_db::list_notification_deliveries(&db, None, 50).await.unwrap();
    let inbox: Vec<_> = rows.iter().filter(|d| d.channel == "inbox").collect();
    assert_eq!(inbox.len(), 1, "inbox 留一条: {rows:?}");
    assert_eq!(inbox[0].status, "success");
    assert!(rows.iter().any(|d| d.channel == "tts"), "tts 终态留痕（成功或失败）: {rows:?}");
    let stats = aidog_db::notification_delivery_stats(&db, 0).await.unwrap();
    assert!(stats.iter().any(|s| s.channel == "inbox" && s.total == 1 && s.local));
}
