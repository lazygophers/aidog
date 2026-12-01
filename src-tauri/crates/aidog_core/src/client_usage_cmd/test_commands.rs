//! client_usage_cmd/mod.rs 补测：同意开关缓存、路径/枚举纯函数、transcript 读取、
//! 以及经测试态 AppCtx（`crate::test_app_ctx`）触达的 tauri 命令体。
//! 触碰 HOME 的用例一律 HomeGuard；不触真实客户端目录（fakehome 下全空）。
use super::*;
use crate::test_app_ctx::{ctx_tests_lock, test_db, wipe_shared_setting_keys};
use aidog_db::test_support::HomeGuard;

fn consent_on(clients: &[&str]) -> ClientUsageConsent {
    let mut c = ClientUsageConsent { asked: true, ..Default::default() };
    for code in clients {
        c.enabled.insert(code.to_string(), true);
    }
    c
}

// ─── 同意开关与缓存 ──────────────────────────────────────────

#[tokio::test]
async fn consent_round_trip_and_cache_invalidation() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    wipe_shared_setting_keys(db).await;
    // 缺省：全关、未询问
    let c = load_consent(db).await;
    assert_eq!(c, ClientUsageConsent::default());
    assert!(!consent_allows(&c, "claude_code"));
    // 写 → 读回一致（camelCase serde 形状保真）
    save_consent(db, &consent_on(&["codex", "opencode"])).await.unwrap();
    let c = load_consent(db).await;
    assert!(c.asked);
    assert!(consent_allows(&c, "codex"));
    assert!(consent_allows(&c, "opencode"));
    assert!(!consent_allows(&c, "claude_code"));
    // 缓存：写后失效 → 首次 cached_consent 真读一次 DB，第二次命中缓存
    let before = consent_db_reads();
    let c1 = cached_consent(db).await;
    let after_first = consent_db_reads();
    let c2 = cached_consent(db).await;
    assert_eq!(c1, c2);
    assert_eq!(consent_db_reads(), after_first, "第二次应命中缓存不再读库");
    assert!(after_first > before, "缓存失效后应回源一次");
}

#[tokio::test]
async fn transcript_consent_round_trip_defaults_false() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    let _ = aidog_db::delete_setting(db, "client_usage", "transcript_consent").await;
    assert!(!load_transcript_consent(db).await, "缺省 false");
    save_transcript_consent(db, true).await.unwrap();
    assert!(load_transcript_consent(db).await);
    save_transcript_consent(db, false).await.unwrap();
    assert!(!load_transcript_consent(db).await);
}

// ─── 路径 / 枚举 / 计费映射纯函数 ────────────────────────────

#[test]
fn client_root_matches_home_and_codex_home() {
    let g = HomeGuard::new();
    assert_eq!(
        client_root("claude_code"),
        g.home().join(".claude").join("projects").into()
    );
    // CODEX_HOME 优先于 HOME/.codex（HomeGuard 已把 CODEX_HOME 指向 fakehome/.codex）
    assert_eq!(client_root("codex"), g.home().join(".codex").join("sessions").into());
    assert_eq!(
        client_root("gemini_cli"),
        g.home().join(".gemini").join("tmp").into()
    );
    assert_eq!(client_root("nope"), None);
}

#[test]
fn enumerate_files_recurses_and_keeps_jsonl_only_sorted() {
    let d = tempfile::tempdir().unwrap();
    let sub = d.path().join("sub");
    std::fs::create_dir_all(&sub).unwrap();
    for rel in ["b.jsonl", "a.txt", "sub/c.jsonl", "sub/deep.jsonl.txt"] {
        let p = d.path().join(rel);
        if let Some(parent) = p.parent() {
            std::fs::create_dir_all(parent).unwrap();
        }
        std::fs::write(p, "{}").unwrap();
    }
    let got = enumerate_files(d.path());
    let names: Vec<String> = got.iter().map(|p| p.file_name().unwrap().to_string_lossy().into_owned()).collect();
    assert_eq!(names, vec!["b.jsonl", "c.jsonl"], "仅 .jsonl、按路径排序");
}

#[test]
fn billing_platform_maps_official_platforms() {
    assert_eq!(billing_platform("codex"), "openai");
    assert_eq!(billing_platform("claude_code"), "anthropic");
    assert_eq!(billing_platform("gemini_cli"), "gemini");
    assert_eq!(billing_platform("opencode"), "");
    assert_eq!(billing_platform("zzz"), "");
}

#[test]
fn meta_mtime_ms_is_epoch_millis_for_real_file() {
    let d = tempfile::tempdir().unwrap();
    let p = d.path().join("f");
    std::fs::write(&p, "x").unwrap();
    let ms = meta_mtime_ms(&std::fs::metadata(&p).unwrap());
    assert!(ms > 1_500_000_000_000, "合理的当前纪元毫秒: {ms}");
}

// ─── transcript 读取（纯文件层，不触 ctx）────────────────────

fn write_jsonl(dir: &std::path::Path, name: &str, lines: &[serde_json::Value]) -> std::path::PathBuf {
    let p = dir.join(name);
    let body = lines.iter().map(|v| v.to_string()).collect::<Vec<_>>().join("\n");
    std::fs::write(&p, body).unwrap();
    p
}

#[test]
fn claude_transcript_filters_by_session_and_role() {
    let d = tempfile::tempdir().unwrap();
    let p = write_jsonl(
        d.path(),
        "s.jsonl",
        &[
            serde_json::json!({"type":"user","sessionId":"s1","timestamp":"t1","message":{"content":"q"}}),
            serde_json::json!({"type":"assistant","sessionId":"s1","timestamp":"t2","message":{"content":"a"}}),
            serde_json::json!({"type":"summary","sessionId":"s1","summary":"x"}),
            serde_json::json!({"type":"user","sessionId":"other","message":{"content":"no"}}),
        ],
    );
    let rows = read_jsonl_transcript(&p, "claude_code", "s1").unwrap();
    assert_eq!(rows.len(), 2);
    assert_eq!((rows[0].role.as_str(), rows[0].content.as_str()), ("user", "q"));
    assert_eq!(rows[1].timestamp, "t2");
    // 非字符串 content 序列化保留结构
    let p2 = write_jsonl(
        d.path(),
        "s2.jsonl",
        &[serde_json::json!({"type":"user","sessionId":"s1","message":{"content":[{"type":"text","text":"block"}]}})],
    );
    let rows = read_jsonl_transcript(&p2, "claude_code", "s1").unwrap();
    assert!(rows[0].content.contains("text"), "{}", rows[0].content);
}

#[test]
fn codex_transcript_requires_session_marker_and_maps_kinds() {
    let d = tempfile::tempdir().unwrap();
    // 无 payload/id 会话标记 → 空列表
    let p = write_jsonl(
        d.path(),
        "c1.jsonl",
        &[serde_json::json!({"type":"event_msg","payload":{"type":"user_message","message":"hi"}})],
    );
    assert!(read_jsonl_transcript(&p, "codex", "r1").unwrap().is_empty());
    // 有标记 → user_message 与 response_item 各按映射出 role；reasoning 跳过
    let p = write_jsonl(
        d.path(),
        "c2.jsonl",
        &[
            serde_json::json!({"timestamp":"t1","payload":{"id":"r1","type":"user_message","message":"q"}}),
            serde_json::json!({"type":"response_item","payload":{"id":"r1","item":{"type":"reasoning","content":"think"}}}),
            serde_json::json!({"type":"response_item","timestamp":"t2","payload":{"id":"r1","item":{"type":"function_call","name":"f","arguments":"{}"}}}),
            serde_json::json!({"type":"response_item","timestamp":"t3","payload":{"id":"r1","item":{"type":"message","role":"assistant","content":"a"}}}),
        ],
    );
    let rows = read_jsonl_transcript(&p, "codex", "r1").unwrap();
    assert_eq!(rows.len(), 3);
    assert_eq!(rows[0].role, "user");
    assert_eq!(rows[1].role, "tool call");
    assert_eq!(rows[2].role, "assistant");
}

#[test]
fn gemini_transcript_requires_session_and_known_roles() {
    let d = tempfile::tempdir().unwrap();
    let p = write_jsonl(
        d.path(),
        "g.jsonl",
        &[
            serde_json::json!({"sessionId":"g1","type":"user","id":"u1","content":"q"}),
            serde_json::json!({"sessionId":"g1","type":"gemini","id":"a1","message":"a"}),
            serde_json::json!({"sessionId":"g1","type":"model","id":"x1","content":"unknown role"}),
            serde_json::json!({"type":"user","id":"u2","content":"no session marker"}),
        ],
    );
    let rows = read_jsonl_transcript(&p, "gemini_cli", "g1").unwrap();
    // 文件里有任一行带会话标记即放行全文件；行级只按 role 过滤（model 行丢弃、末行无标记但 role=user 照收）
    assert_eq!(rows.len(), 3);
    assert_eq!(rows[1].content, "a");
    assert_eq!(rows[2].content, "no session marker");
    // $set.sessionId 形态也算会话标记
    let p2 = write_jsonl(
        d.path(),
        "g2.jsonl",
        &[serde_json::json!({"$set":{"sessionId":"g9"},"type":"user","id":"u3","content":"q"})],
    );
    assert_eq!(read_jsonl_transcript(&p2, "gemini_cli", "g9").unwrap().len(), 1);
}

#[test]
fn opencode_jsonl_transcript_checks_path_component() {
    let d = tempfile::tempdir().unwrap();
    let dir = d.path().join("ses-abc");
    std::fs::create_dir_all(&dir).unwrap();
    let p = dir.join("msg.json");
    std::fs::write(
        &p,
        serde_json::json!({"role":"user","parts":[{"type":"text","text":"hi"}]}).to_string(),
    )
    .unwrap();
    // 路径组件含 session id 才属于该会话
    let rows = read_jsonl_transcript(&p, "opencode", "ses-abc").unwrap();
    assert_eq!(rows.len(), 1);
    assert!(read_jsonl_transcript(&p, "opencode", "other").unwrap().is_empty());
}

#[test]
fn opencode_transcript_legacy_schema_without_parent_column() {
    let d = tempfile::tempdir().unwrap();
    let path = d.path().join("opencode.db");
    let conn = rusqlite::Connection::open(&path).unwrap();
    // 旧 schema：session / message（无 session_v2、无 parent_id 列）
    conn.execute_batch("CREATE TABLE session(id TEXT); CREATE TABLE message(id TEXT, session_id TEXT, data TEXT);").unwrap();
    conn.execute("INSERT INTO session VALUES('x')", []).unwrap();
    conn.execute("INSERT INTO message VALUES('m1','x',?1)", rusqlite::params![r#"{"type":"user","content":"q"}"#]).unwrap();
    let rows = read_opencode_transcript(&path, "x").unwrap();
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].role, "user");
    drop(conn);
    // 表缺失 → 空列表不报错
    let empty = d.path().join("empty.db");
    rusqlite::Connection::open(&empty).unwrap().execute_batch("CREATE TABLE other(x);").unwrap();
    assert!(read_opencode_transcript(&empty, "x").unwrap().is_empty());
    // 打不开的库 → Err
    assert!(read_opencode_transcript(&d.path().join("nope.db"), "x").is_err());
}

#[test]
fn enumerate_transcript_files_keeps_json_and_jsonl_within_root() {
    let d = tempfile::tempdir().unwrap();
    let sub = d.path().join("s1");
    std::fs::create_dir_all(&sub).unwrap();
    std::fs::write(sub.join("a.jsonl"), "{}").unwrap();
    std::fs::write(sub.join("b.json"), "{}").unwrap();
    std::fs::write(sub.join("c.txt"), "{}").unwrap();
    let root = d.path().canonicalize().unwrap();
    let files = enumerate_transcript_files(&root);
    assert_eq!(files.len(), 2, "json/jsonl 保留、其余跳过");
    // 根本身是文件 → 直接单元素
    let one = enumerate_transcript_files(&d.path().join("s1/b.json"));
    assert_eq!(one.len(), 1);
}

#[test]
fn transcript_entry_timestamp_falls_back_to_time_created() {
    let v = serde_json::json!({"time":{"created":"2026-01-01"}});
    let e = transcript_entry(&v, "user", &serde_json::json!("x"));
    assert_eq!(e.timestamp, "2026-01-01");
    let e = transcript_entry(&serde_json::json!({}), "user", &serde_json::json!({"k":1}));
    assert_eq!(e.timestamp, "");
    assert_eq!(e.content, r#"{"k":1}"#, "非字符串 content 序列化保留");
}

// ─── 命令体（经测试态 AppCtx）───────────────────────────────

#[tokio::test]
async fn consent_commands_read_and_write_shared_db() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    wipe_shared_setting_keys(db).await;
    // 缺省全关
    let c = client_usage_consent_get().await.unwrap();
    assert_eq!(c.enabled.get("claude_code"), None);
    // 写入不开任何客户端（避免触发生成导入任务读盘）
    let mut on = ClientUsageConsent { asked: true, ..Default::default() };
    on.enabled.insert("claude_code".into(), false);
    client_usage_consent_set(on.clone()).await.unwrap();
    assert_eq!(client_usage_consent_get().await.unwrap(), on);
}

#[tokio::test]
async fn status_summary_and_session_commands_round_trip() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    wipe_shared_setting_keys(db).await;
    set_import_state(None);
    // 状态：无进度 → persisted 0
    let st = client_usage_status().await.unwrap();
    assert_eq!(st.persisted_parse_errors, 0);
    assert!(!st.import.running);
    // 插入一条明细 → 汇总 / 会话查询可见；隐藏后进回收站
    let row = ClientCallRow {
        client_code: "claude_code".into(),
        session_id: "sess-1".into(),
        is_sidechain: false,
        call_time_ms: aidog_db::now(),
        model: "claude-3".into(),
        input_tokens: 10,
        output_tokens: 5,
        cache_read_tokens: 0,
        cache_write_tokens: 0,
        reasoning_tokens: 0,
        cost: Some(0.01),
        source_file_id: "f.jsonl".into(),
        file_pos: 12,
    };
    aidog_db::insert_client_calls(db, &[row]).await.unwrap();
    aidog_db::upsert_client_session(
        db,
        "claude_code".into(),
        "sess-1".into(),
        "title".into(),
        String::new(),
        0,
        0,
    )
    .await
    .unwrap();
    let summary = client_usage_summary(0, i64::MAX, Some("claude_code".into())).await.unwrap();
    assert!(summary.calls > 0, "汇总应含刚插入的行");
    let sessions = client_usage_sessions(0, i64::MAX, Some("claude_code".into()), None).await.unwrap();
    assert!(sessions.iter().any(|s| s.session_id == "sess-1"));
    let by_model = client_usage_by_model(0, i64::MAX, Some("claude_code".into())).await.unwrap();
    assert!(by_model.iter().any(|m| m.model == "claude-3"));
    let trend = client_usage_trend(0, i64::MAX, Some("claude_code".into())).await.unwrap();
    assert!(!trend.is_empty());
    client_usage_session_hide("claude_code".into(), "sess-1".into()).await.unwrap();
    let hidden = client_usage_hidden_sessions(None, None).await.unwrap();
    assert!(hidden.iter().any(|h| h.session.session_id == "sess-1"));
    client_usage_session_unhide("claude_code".into(), "sess-1".into()).await.unwrap();
    let hidden = client_usage_hidden_sessions(None, None).await.unwrap();
    assert!(!hidden.iter().any(|h| h.session.session_id == "sess-1"));
    // 保留天数：缺省 90 → set 7 → 读回 7（set 内部顺带跑一次清理，空库无副作用）
    let days = client_usage_retention_get().await.unwrap();
    assert_eq!(days, 90);
    client_usage_retention_set(7).await.unwrap();
    assert_eq!(client_usage_retention_get().await.unwrap(), 7);
}

#[tokio::test]
async fn refresh_command_resets_import_state() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    wipe_shared_setting_keys(db).await;
    set_import_state(Some(ImportState { running: true, client_code: "x".into(), ..Default::default() }));
    let st = client_usage_refresh().await.unwrap();
    assert!(!st.running, "refresh 先清状态再后台跑");
    // 后台任务读真实 HOME 前会被同意闸门挡住（全关 → 零枚举）
}

#[tokio::test]
async fn session_detail_requires_consents_and_reads_fake_files() {
    let db = test_db().await;
    let _g = ctx_tests_lock().await;
    wipe_shared_setting_keys(db).await;
    // 不支持的客户端
    let err = client_usage_session_detail("zzz".into(), "s".into(), Some("interactions".into()))
        .await
        .unwrap_err();
    assert!(err.contains("unsupported"), "{err}");
    // 双开关未开 → 明确报错
    let err = client_usage_session_detail("claude_code".into(), "s1".into(), Some("interactions".into()))
        .await
        .unwrap_err();
    assert!(err.contains("consent"), "{err}");
    // 双开关开 + HomeGuard 假目录 → 从假文件读到原文（不触真实 HOME）
    let _h = HomeGuard::new();
    let root = client_root("claude_code").unwrap();
    std::fs::create_dir_all(&root).unwrap();
    std::fs::write(
        root.join("s1.jsonl"),
        serde_json::json!({"type":"user","sessionId":"s1","timestamp":"t1","message":{"content":"q"}}).to_string(),
    )
    .unwrap();
    save_consent(db, &consent_on(&["claude_code"])).await.unwrap();
    save_transcript_consent(db, true).await.unwrap();
    let resp = client_usage_session_detail("claude_code".into(), "s1".into(), Some("interactions".into()))
        .await
        .unwrap();
    assert_eq!(resp.interactions.len(), 1);
    assert_eq!(resp.interactions[0].content, "q");
    // part 缺省 → 走 DB 统计分支（空详情）
    let resp = client_usage_session_detail("claude_code".into(), "missing".into(), None).await.unwrap();
    assert!(resp.interactions.is_empty());
    // 清掉同意，避免泄漏到后续用例
    save_consent(db, &ClientUsageConsent::default()).await.unwrap();
    save_transcript_consent(db, false).await.unwrap();
}
