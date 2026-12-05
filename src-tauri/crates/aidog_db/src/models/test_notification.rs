//! notification.rs 单测（原 models.rs `notif_event_model_tests` + `middleware_model_tests`
//! 中的 NotifType / NotifForm / TtsBackend / NotificationSettings 相关用例）。

use super::*;
use aidog_i18n::Lang;

const ZH: Lang = Lang::ZhCn;

#[test]
fn default_template_per_event_independent() {
    // 每事件模板各自独立、用其专属入参（抽样核对）。
    assert_eq!(default_template_for_event(ZH, "Stop"), "{project}{ · |session_name} 任务完成");
    assert_eq!(
        default_template_for_event(ZH, "SubagentStop"),
        "{project}{ · |session_name} 子代理 {agent_type} 完成"
    );
    assert_eq!(
        default_template_for_event(ZH, "Notification"),
        "{project}{ · |session_name} 提醒：{action}"
    );
    assert_eq!(
        default_template_for_event(ZH, "PostToolUseFailure"),
        "{project}{ · |session_name} {tool_name} 失败：{error}"
    );
    assert_eq!(
        default_template_for_event(ZH, "SessionEnd"),
        "{project}{ · |session_name} 会话结束（{end_reason}）"
    );
    // 全量目录每事件都有非空专属默认模板。
    for e in CC_HOOK_EVENTS {
        assert!(
            !default_template_for_event(ZH, e).is_empty(),
            "event {e} missing default template"
        );
    }
    // 会话事件 / 类型默认模板都在 {project} 后带可选会话名；网关事件不带。
    const OPT: &str = "{project}{ · |session_name}";
    for e in CC_HOOK_EVENTS {
        assert!(default_template_for_event(ZH, e).starts_with(OPT), "event {e}");
    }
    for t in [NotifType::TaskComplete, NotifType::WaitingInput, NotifType::Error] {
        assert!(t.default_template(ZH).starts_with(OPT), "type {t:?}");
    }
    for e in ["breaker_on", "breaker_off", "quota_exhaust_forecast"] {
        assert!(!default_template_for_event(ZH, e).contains("session_name"), "gateway {e}");
    }
    // 各事件模板互不相同（无统一模板）。
    let mut seen = std::collections::HashSet::new();
    for e in CC_HOOK_EVENTS {
        let t = default_template_for_event(ZH, e);
        assert!(
            seen.insert(t),
            "duplicate default template across events: {t}"
        );
    }
    // 未命中事件 → 空串（dispatch 兜底类型 default_template）。
    assert_eq!(default_template_for_event(ZH, "UnknownEvent"), "");
}

#[test]
fn type_default_template_follows_app_lang() {
    assert_eq!(NotifType::TaskComplete.default_template(ZH), "{project}{ · |session_name} 完成");
    assert_eq!(NotifType::WaitingInput.default_template(ZH), "{project}{ · |session_name} 等待用户输入");
    assert_eq!(NotifType::Error.default_template(ZH), "{project}{ · |session_name} 出错");
    assert_eq!(
        NotifType::WaitingInput.default_template(Lang::EnUs),
        "{project}{ · |session_name} waiting for your input"
    );
}

#[test]
fn default_template_follows_app_lang() {
    assert_eq!(
        default_template_for_event(Lang::EnUs, "Stop"),
        "{project}{ · |session_name} task completed"
    );
    assert_eq!(
        default_template_for_event(Lang::EnUs, "breaker_off"),
        "{platform} circuit breaker recovered"
    );
    // 每语言每事件都有非空默认模板；未命中事件各语言都是空串。
    for lang in [
        Lang::ZhCn, Lang::EnUs, Lang::JaJp, Lang::FrFr, Lang::DeDe, Lang::RuRu, Lang::ArSa, Lang::EsEs,
    ] {
        for e in CC_HOOK_EVENTS.iter().chain(PROXY_SEMANTIC_EVENTS.iter()) {
            assert!(!default_template_for_event(lang, e).is_empty(), "{lang:?} {e}");
        }
        assert_eq!(default_template_for_event(lang, "UnknownEvent"), "");
    }
}

#[test]
fn default_on_set_subset_of_catalog() {
    for e in DEFAULT_ON_EVENTS {
        assert!(
            CC_HOOK_EVENTS.contains(e),
            "default-on event {e} not in catalog"
        );
    }
    // 默认 ON 仅 Stop + PermissionRequest（用户指示精简）。
    assert_eq!(DEFAULT_ON_EVENTS, &["Stop", "PermissionRequest"]);
    // 这些事件在目录但默认 off（可手动开）。
    for e in [
        "SessionStart",
        "SubagentStop",
        "Notification",
        "SessionEnd",
        "PreCompact",
    ] {
        assert!(
            CC_HOOK_EVENTS.contains(&e),
            "event {e} should be in catalog"
        );
        assert!(
            !DEFAULT_ON_EVENTS.contains(&e),
            "event {e} should default off"
        );
    }
}

#[test]
fn settings_backward_compat_without_per_event() {
    // 旧 JSON 无 per_event → 反序列化为空 map，不报错。
    let json = serde_json::json!({
        "enabled": true,
        "tts_enabled": true,
        "tts_backend": "cross_platform",
        "per_type": {}
    });
    let s: NotificationSettings = serde_json::from_value(json).unwrap();
    assert!(s.per_event.is_empty());
    assert!(s.event_setting("Stop").is_none());
}

#[test]
fn event_setting_roundtrip() {
    let json = serde_json::json!({
        "per_event": {
            "Stop": { "enabled": true, "tts": false, "popup": true, "template": "{project} done" },
            "PostToolUse": { "enabled": false }
        }
    });
    let s: NotificationSettings = serde_json::from_value(json).unwrap();
    let stop = s.event_setting("Stop").unwrap();
    assert!(stop.enabled);
    assert!(!stop.tts);
    assert!(stop.popup);
    assert_eq!(stop.template, "{project} done");
    // tts/popup/template 缺省 → tts/popup default true、template 空串。
    let pt = s.event_setting("PostToolUse").unwrap();
    assert!(!pt.enabled);
    assert!(pt.tts);
    assert!(pt.popup);
    assert_eq!(pt.template, "");
}

#[test]
fn event_setting_backward_compat_ignores_legacy_notif_type() {
    // 旧 DB per_event 含 notif_type（已删字段）→ serde 无 deny_unknown 忽略多余字段，
    // 旧缺 tts/popup → serde default true。不报错。
    let json = serde_json::json!({
        "per_event": {
            "SubagentStop": { "enabled": true, "notif_type": "error", "template": "x" }
        }
    });
    let s: NotificationSettings = serde_json::from_value(json).unwrap();
    let es = s.event_setting("SubagentStop").unwrap();
    assert!(es.enabled);
    assert!(es.tts); // 旧无 → default true
    assert!(es.popup); // 旧无 → default true
    assert_eq!(es.template, "x");
}

#[test]
fn notif_type_serde_snake_case_roundtrip() {
    for (variant, lit) in [
        (NotifType::TaskComplete, "\"task_complete\""),
        (NotifType::WaitingInput, "\"waiting_input\""),
        (NotifType::Error, "\"error\""),
    ] {
        assert_eq!(serde_json::to_string(&variant).unwrap(), lit);
        let back: NotifType = serde_json::from_str(lit).unwrap();
        assert_eq!(back, variant);
        assert_eq!(format!("\"{}\"", variant.as_str()), lit);
    }
    assert_eq!(
        NotifType::from_str_or_default("waiting_input"),
        NotifType::WaitingInput
    );
    assert_eq!(
        NotifType::from_str_or_default("unknown_xyz"),
        NotifType::TaskComplete
    );
}

#[test]
fn notif_form_and_backend_serde() {
    assert_eq!(
        serde_json::to_string(&NotifForm::PopupOnly).unwrap(),
        "\"popup_only\""
    );
    assert_eq!(
        serde_json::to_string(&NotifForm::InboxOnly).unwrap(),
        "\"inbox_only\""
    );
    assert_eq!(
        serde_json::to_string(&NotifForm::SoundOnly).unwrap(),
        "\"sound_only\""
    );
    assert_eq!(serde_json::to_string(&NotifForm::Full).unwrap(), "\"full\"");
    assert_eq!(NotifForm::default(), NotifForm::Full);
    assert_eq!(
        serde_json::to_string(&TtsBackend::CrossPlatform).unwrap(),
        "\"cross_platform\""
    );
    assert_eq!(
        serde_json::to_string(&TtsBackend::MacSay).unwrap(),
        "\"mac_say\""
    );
    assert_eq!(TtsBackend::default(), TtsBackend::CrossPlatform);
}

/// 存量迁移（issue #344 R1）：旧 `web_speech` 配置读取后归一到默认系统后端，
/// 其余字段（总开关 / channels / rules）原样保留。
#[test]
fn legacy_web_speech_backend_normalizes_and_keeps_other_fields() {
    let raw = serde_json::json!({
        "enabled": true,
        "tts_enabled": false,
        "tts_backend": "web_speech",
        "inbox_retention_days": 30,
        "channels": { "bark": { "url": "https://example.invalid/hook" } },
    });
    let s: NotificationSettings = serde_json::from_value(raw).unwrap();
    assert_eq!(s.tts_backend, TtsBackend::CrossPlatform);
    assert!(!s.tts_enabled);
    assert_eq!(s.inbox_retention_days, 30);
    assert!(s.channels.bark.is_some());
}

#[test]
fn notification_settings_default_and_partial() {
    let s = NotificationSettings::default();
    assert!(s.enabled);
    assert!(s.tts_enabled);
    assert_eq!(s.tts_backend, TtsBackend::CrossPlatform);
    assert_eq!(s.inbox_retention_days, 7);
    assert!(s.per_type.is_empty());
    // 缺省类型 → 全 true + Full
    let ts = s.type_setting(NotifType::Error);
    assert!(ts.tts && ts.popup);
    assert_eq!(ts.form, NotifForm::Full);

    // 部分 JSON 填默认
    let p: NotificationSettings = serde_json::from_str("{\"enabled\":false}").unwrap();
    assert!(!p.enabled);
    assert!(p.tts_enabled);
    assert_eq!(p.tts_backend, TtsBackend::CrossPlatform);
    // 旧配置无 inbox_retention_days → serde default 回退 7
    assert_eq!(p.inbox_retention_days, 7);

    // per_type 显式覆盖往返
    let mut s2 = NotificationSettings::default();
    s2.per_type.insert(
        NotifType::TaskComplete.as_str().into(),
        TypeSetting {
            tts: false,
            popup: true,
            form: NotifForm::InboxOnly,
            template: "{project} done".into(),
        },
    );
    let json = serde_json::to_string(&s2).unwrap();
    let back: NotificationSettings = serde_json::from_str(&json).unwrap();
    let got = back.type_setting(NotifType::TaskComplete);
    assert!(!got.tts);
    assert_eq!(got.form, NotifForm::InboxOnly);
    assert_eq!(got.template, "{project} done");
}

// ── 通知体系票 01：语义映射 / proxy 事件默认 ─────────────────────────────────

#[test]
fn cc_event_semantic_mapping_groups() {
    use super::*;
    for ev in ["Stop", "TaskCompleted", "SubagentStop"] {
        assert_eq!(notif_type_for_event(ev), Some(NotifType::TaskComplete), "{ev}");
    }
    for ev in ["PermissionRequest", "Elicitation", "Notification"] {
        assert_eq!(notif_type_for_event(ev), Some(NotifType::WaitingInput), "{ev}");
    }
    for ev in ["StopFailure", "PostToolUseFailure"] {
        assert_eq!(notif_type_for_event(ev), Some(NotifType::Error), "{ev}");
    }
    // 未映射 → 透传（None）
    assert_eq!(notif_type_for_event("SessionStart"), None);
    assert_eq!(notif_type_for_event("WhateverRaw"), None);
}

#[test]
fn cc_mapping_only_uses_known_events() {
    use super::*;
    // 映射到的 8 事件必须都在 CC_HOOK_EVENTS 全量目录内（防拼错事件名映射永不生效）。
    let mapped = [
        "Stop", "TaskCompleted", "SubagentStop", "PermissionRequest", "Elicitation", "Notification",
        "StopFailure", "PostToolUseFailure",
    ];
    for ev in mapped {
        assert!(CC_HOOK_EVENTS.contains(&ev), "{ev} 不在 CC_HOOK_EVENTS");
    }
}

#[test]
fn proxy_semantic_events_have_templates_and_defaults() {
    use super::*;
    for ev in PROXY_SEMANTIC_EVENTS {
        assert!(!default_template_for_event(ZH, ev).is_empty(), "{ev} 缺默认模板");
        let es = default_event_setting_for(ev).expect("{ev} 缺内置默认配置");
        assert!(es.enabled, "{ev} 内置默认应启用");
    }
    // CC hook 事件无内置默认（用户开启才派发，行为不变）。
    assert!(default_event_setting_for("Stop").is_none());
    assert!(default_event_setting_for("UnknownThing").is_none());
}

#[test]
fn effective_event_setting_falls_back_to_builtin() {
    use super::*;
    let mut s = NotificationSettings::default();
    // per_event 未配置 → proxy 事件用内置默认。
    assert!(s.effective_event_setting("breaker_on").unwrap().enabled);
    assert!(s.effective_event_setting("Stop").is_none());
    // 用户显式配置优先于内置默认（含关闭）。
    s.per_event.insert(
        "breaker_on".to_string(),
        EventSetting { enabled: false, ..Default::default() },
    );
    assert!(!s.effective_event_setting("breaker_on").unwrap().enabled);
}

#[test]
fn notif_type_try_from_str_strict() {
    use super::*;
    assert_eq!(NotifType::try_from_str("error"), Some(NotifType::Error));
    assert_eq!(NotifType::try_from_str("task_complete"), Some(NotifType::TaskComplete));
    assert_eq!(NotifType::try_from_str("breaker_on"), None);
    assert_eq!(NotifType::try_from_str(""), None);
    // 旧路径语义不变：未知 → TaskComplete。
    assert_eq!(NotifType::from_str_or_default("nope"), NotifType::TaskComplete);
}

// ═══ 合并自 aidog_db/src/models/test_model_test.rs（原 super = crate::models::model_test） ═══
#[cfg(test)]
mod merged_from_model_test {
//! model_test.rs 单测（原 models.rs `model_test_challenge_tests`）。

use crate::models::model_test::*;

#[test]
fn random_challenge_prompt_varies_and_expected_nonempty() {
    // 多次生成应出现不止一个 prompt（防指纹）；每条 expected 非空且可在自身校验通过。
    let mut prompts = std::collections::HashSet::new();
    for _ in 0..200 {
        let (p, e) = random_test_challenge();
        assert!(!p.trim().is_empty(), "prompt 不应为空");
        assert!(!e.trim().is_empty(), "expected 不应为空");
        // expected 直接喂回校验必然通过（归一化自反）。
        assert!(
            verify_test_response(&e, Some(&e)),
            "expected 自校验应通过: {e}"
        );
        prompts.insert(p);
    }
    assert!(
        prompts.len() > 1,
        "200 次生成应产生多种 prompt，实际 {}",
        prompts.len()
    );
}

#[test]
fn arithmetic_answers_are_correct() {
    // 算术题答案须为真实计算结果：采样直到覆盖一道加法验证语义。
    for _ in 0..500 {
        let (p, e) = random_test_challenge();
        if let Some(idx) = p.find(" 加 ") {
            let a: i64 = p[..idx].trim().parse().unwrap();
            let rest = &p[idx + " 加 ".len()..];
            let b: i64 = rest[..rest.find(' ').unwrap()].trim().parse().unwrap();
            assert_eq!(e, (a + b).to_string());
            return;
        }
    }
    panic!("500 次未抽到加法题");
}

#[test]
fn verify_substring_match_tolerates_natural_answers() {
    // 含子串即通过：模型自然长答 + 标点 + 大小写均应匹配。
    assert!(verify_test_response("答案是 95。", Some("95")));
    assert!(verify_test_response(
        "中国的首都是北京，是一座历史名城。",
        Some("北京")
    ));
    assert!(verify_test_response("The formula is H2O.", Some("H2O")));
    assert!(verify_test_response("h2o", Some("H2O"))); // 大小写归一
    // 不含 expected → 失败。
    assert!(!verify_test_response("上海", Some("北京")));
    assert!(!verify_test_response("", Some("12")));
}

#[test]
fn verify_custom_mode_skips_content_check() {
    // expected=None（自定义 prompt）：非空即通过，空白即失败，不做关键词比对。
    assert!(verify_test_response("任意非空回答", None));
    assert!(verify_test_response("anything goes here", None));
    assert!(!verify_test_response("   ", None));
    assert!(!verify_test_response("", None));
}
}
