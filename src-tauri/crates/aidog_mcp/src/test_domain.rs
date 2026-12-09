//! domain 层全流程测试：用 HOME 隔离（指向 tempdir），覆盖 scan/import/set_agent/
//! add/delete/resync/update 的 FS 写入路径。HOME 进程全局 → 串行锁。
// ENV_LOCK 必须跨 await 持有：HOME/CODEX_HOME 是进程全局状态，整个异步测试期间都需独占，
// 提前 drop 会让并行测试线程交叉改 HOME → 串话。故有意保留 std Mutex 守卫跨 await。
#![allow(clippy::await_holding_lock)]
use super::*;
use aidog_db::test_support::{HomeGuard, test_db};
use std::collections::BTreeMap;

fn payload(name: &str) -> McpUpdatePayload {
    let mut env = BTreeMap::new();
    env.insert("API_KEY".to_string(), "secret123".to_string());
    McpUpdatePayload {
        name: name.into(),
        transport: "stdio".into(),
        command: "npx".into(),
        args: vec!["-y".into(), "pkg".into()],
        env,
        url: String::new(),
        headers: Default::default(),
    }
}

#[tokio::test]
async fn add_validation_and_lifecycle() {
    let _home = HomeGuard::new();
    let db = test_db().await;

    // 空名拒绝
    assert!(add_server(&db, payload("  ")).await.is_err());
    // 正常添加（enabled_agents 空 → 不写 FS）
    let info = add_server(&db, payload("srv")).await.unwrap();
    assert_eq!(info.name, "srv");
    // 重名拒绝
    assert!(add_server(&db, payload("srv")).await.is_err());
}

#[tokio::test]
async fn set_agent_writes_and_removes_config() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();

    // 启用 claude-code → 写 ~/.claude.json
    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    let claude_json = home.dir.path().join(".claude.json");
    let content = std::fs::read_to_string(&claude_json).unwrap();
    assert!(content.contains("srv"));
    assert!(content.contains("secret123")); // DB 原值写入，非脱敏

    // 启用 codex（stdio 支持）→ 写 config.toml
    set_agent_enabled(&db, "srv", McpAgent::Codex, true)
        .await
        .unwrap();
    let toml_path = home.dir.path().join(".codex/config.toml");
    assert!(std::fs::read_to_string(&toml_path).unwrap().contains("srv"));

    // 禁用 claude → 从 ~/.claude.json 移除
    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, false)
        .await
        .unwrap();
    let content2 = std::fs::read_to_string(&claude_json).unwrap();
    assert!(!content2.contains("\"srv\""));

    // 未知 server 报错
    assert!(
        set_agent_enabled(&db, "nope", McpAgent::ClaudeCode, true)
            .await
            .is_err()
    );
}

/// 写文件失败 → 不落 DB（先文件后 DB 的顺序保证）：启用时写失败、禁用时删失败
/// 两条路径都断言 DB enabled_agents 保持原值且报错点名失败 agent。
#[tokio::test]
async fn set_agent_write_failure_leaves_db_untouched() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();

    // 第一个 agent：claude 启用成功，落 DB
    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    let row = store::get_mcp_server(&db, "srv").await.unwrap().unwrap();
    assert!(row.enabled_agents.contains("claude-code"));

    // 第二个 agent：把 codex config.toml 换成目录 → 写失败 → DB 不得落 codex
    let toml_path = home.dir.path().join(".codex/config.toml");
    std::fs::remove_file(&toml_path).ok();
    std::fs::create_dir_all(&toml_path).unwrap();
    let err = set_agent_enabled(&db, "srv", McpAgent::Codex, true)
        .await
        .unwrap_err();
    assert!(
        err.contains("codex"),
        "error should name failed agent: {err}"
    );
    let row = store::get_mcp_server(&db, "srv").await.unwrap().unwrap();
    assert!(
        !row.enabled_agents.contains("codex"),
        "failed write must not enable in DB, got: {}",
        row.enabled_agents
    );
    assert!(row.enabled_agents.contains("claude-code"));
    std::fs::remove_dir_all(&toml_path).unwrap();

    // 禁用路径：把 ~/.claude.json 换成目录 → remove 失败 → DB 不得移除 claude-code
    let claude_json = home.dir.path().join(".claude.json");
    std::fs::remove_file(&claude_json).unwrap();
    std::fs::create_dir_all(&claude_json).unwrap();
    let err = set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, false)
        .await
        .unwrap_err();
    assert!(
        err.contains("claude-code"),
        "error should name failed agent: {err}"
    );
    let row = store::get_mcp_server(&db, "srv").await.unwrap().unwrap();
    assert!(
        row.enabled_agents.contains("claude-code"),
        "failed remove must not disable in DB, got: {}",
        row.enabled_agents
    );
}

#[tokio::test]
async fn set_agent_transport_incompatible_errs() {
    let _home = HomeGuard::new();
    let db = test_db().await;
    // sse transport — codex 不支持
    let mut p = payload("httpsrv");
    p.transport = "sse".into();
    p.command = String::new();
    p.url = "https://mcp.example.com".into();
    add_server(&db, p).await.unwrap();
    assert!(
        set_agent_enabled(&db, "httpsrv", McpAgent::Codex, true)
            .await
            .is_err()
    );
}

#[tokio::test]
async fn delete_removes_from_agents_and_db() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, true)
        .await
        .unwrap();

    delete_server(&db, "srv").await.unwrap();
    let claude_json = home.dir.path().join(".claude.json");
    let content = std::fs::read_to_string(&claude_json).unwrap();
    assert!(!content.contains("\"srv\""));
    assert!(store::get_mcp_server(&db, "srv").await.unwrap().is_none());
}

#[tokio::test]
async fn scan_finds_imported_and_unimported() {
    let _home = HomeGuard::new();
    let db = test_db().await;

    // 在 claude 配置写一个 server（直接经 backend），DB 无 → already_imported=false
    add_server(&db, payload("known")).await.unwrap();
    set_agent_enabled(&db, "known", McpAgent::ClaudeCode, true)
        .await
        .unwrap();

    let items = scan_all(&db).await.unwrap();
    let known = items.iter().find(|i| i.name == "known").unwrap();
    assert!(known.already_imported);
    assert!(known.found_in_agents.contains(&"claude-code".to_string()));
    // env 脱敏
    assert_eq!(known.env.get("API_KEY").unwrap(), "***");
}

#[tokio::test]
async fn import_takes_source_real_values() {
    let _home = HomeGuard::new();
    let db = test_db().await;

    // 先在 claude 配置植入真实 server（经独立 db）
    let seed = test_db().await;
    add_server(&seed, payload("imp")).await.unwrap();
    set_agent_enabled(&seed, "imp", McpAgent::ClaudeCode, true)
        .await
        .unwrap();

    // 前端传脱敏 env，import 应从 source agent 取真实值
    let mut masked_env = BTreeMap::new();
    masked_env.insert("API_KEY".to_string(), "***".to_string());
    let report = import_items(
        &db,
        vec![McpImportPayload {
            name: "imp".into(),
            source_agent: "claude-code".into(),
            transport: "stdio".into(),
            command: "npx".into(),
            args: vec![],
            env: masked_env,
            url: String::new(),
            headers: Default::default(),
        }],
    )
    .await
    .unwrap();
    assert_eq!(report.imported, vec!["imp".to_string()]);
    let row = store::get_mcp_server(&db, "imp").await.unwrap().unwrap();
    assert!(row.env_json.contains("secret123")); // 真实值，非 ***

    // 未知 source agent → skipped
    let r2 = import_items(
        &db,
        vec![McpImportPayload {
            name: "x".into(),
            source_agent: "bogus".into(),
            transport: "stdio".into(),
            command: "c".into(),
            args: vec![],
            env: Default::default(),
            url: String::new(),
            headers: Default::default(),
        }],
    )
    .await
    .unwrap();
    assert_eq!(r2.skipped, vec!["x".to_string()]);
}

#[tokio::test]
async fn resync_rewrites_enabled_agents() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, true)
        .await
        .unwrap();

    // 污染：清空 claude.json
    let claude_json = home.dir.path().join(".claude.json");
    std::fs::write(&claude_json, "{}").unwrap();

    let count = resync_all(&db).await.unwrap();
    assert!(count >= 1);
    let content = std::fs::read_to_string(&claude_json).unwrap();
    assert!(content.contains("srv")); // 重写恢复
}

#[tokio::test]
async fn plugin_owned_user_edit_survives_resync_and_delete() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("bundle-server")).await.unwrap();
    set_agent_enabled(&db, "bundle-server", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    crate::mark_bundle_entry(&db, "bundle-server", McpAgent::ClaudeCode, "demo-plugin")
        .await
        .unwrap();

    let path = home.dir.path().join(".claude.json");
    let mut root: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    root["mcpServers"]["bundle-server"]["command"] = "user-command".into();
    std::fs::write(&path, serde_json::to_vec_pretty(&root).unwrap()).unwrap();

    resync_all(&db).await.unwrap();
    let after_resync: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(
        after_resync["mcpServers"]["bundle-server"]["command"],
        "user-command"
    );

    delete_server(&db, "bundle-server").await.unwrap();
    let after_delete: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(
        after_delete["mcpServers"]["bundle-server"]["command"],
        "user-command"
    );
    assert!(
        store::get_mcp_server(&db, "bundle-server")
            .await
            .unwrap()
            .is_none()
    );
}

#[tokio::test]
async fn plugin_owned_user_edit_survives_delete() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("bundle-server")).await.unwrap();
    set_agent_enabled(&db, "bundle-server", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    crate::mark_bundle_entry(&db, "bundle-server", McpAgent::ClaudeCode, "demo-plugin")
        .await
        .unwrap();

    let path = home.dir.path().join(".claude.json");
    let mut root: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    root["mcpServers"]["bundle-server"]["command"] = "user-command".into();
    std::fs::write(&path, serde_json::to_vec_pretty(&root).unwrap()).unwrap();

    delete_server(&db, "bundle-server").await.unwrap();
    let after_delete: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(
        after_delete["mcpServers"]["bundle-server"]["command"],
        "user-command"
    );
}

#[tokio::test]
async fn plugin_owned_unknown_json_field_survives_resync_and_delete() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("bundle-server")).await.unwrap();
    set_agent_enabled(&db, "bundle-server", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    crate::mark_bundle_entry(&db, "bundle-server", McpAgent::ClaudeCode, "demo-plugin")
        .await
        .unwrap();

    let path = home.dir.path().join(".claude.json");
    let mut root: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    root["mcpServers"]["bundle-server"]["timeout"] = 42.into();
    std::fs::write(&path, serde_json::to_vec_pretty(&root).unwrap()).unwrap();

    resync_all(&db).await.unwrap();
    let after: serde_json::Value = serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(after["mcpServers"]["bundle-server"]["timeout"], 42);
    delete_server(&db, "bundle-server").await.unwrap();
    let after: serde_json::Value = serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(after["mcpServers"]["bundle-server"]["timeout"], 42);
}

#[tokio::test]
async fn plugin_owned_edit_survives_uninstall_after_agent_disabled() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("bundle-server")).await.unwrap();
    set_agent_enabled(&db, "bundle-server", McpAgent::ClaudeCode, true)
        .await
        .unwrap();
    crate::mark_bundle_entry(&db, "bundle-server", McpAgent::ClaudeCode, "demo-plugin")
        .await
        .unwrap();

    let path = home.dir.path().join(".claude.json");
    let mut root: serde_json::Value =
        serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    root["mcpServers"]["bundle-server"]["command"] = "user-command".into();
    std::fs::write(&path, serde_json::to_vec_pretty(&root).unwrap()).unwrap();
    set_agent_enabled(&db, "bundle-server", McpAgent::ClaudeCode, false)
        .await
        .unwrap();
    delete_server(&db, "bundle-server").await.unwrap();
    let after: serde_json::Value = serde_json::from_slice(&std::fs::read(&path).unwrap()).unwrap();
    assert_eq!(
        after["mcpServers"]["bundle-server"]["command"],
        "user-command"
    );
    // Ownership record is cleared even though the agent was already disabled.
    assert!(!crate::bundle::is_owned(&db, McpAgent::ClaudeCode, "bundle-server").await);
}

#[tokio::test]
async fn update_rename_and_masked_merge() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("old")).await.unwrap();
    set_agent_enabled(&db, "old", McpAgent::ClaudeCode, true)
        .await
        .unwrap();

    // 改名 + env 用 *** 占位（应 merge 回旧明文）
    let mut env = BTreeMap::new();
    env.insert("API_KEY".to_string(), "***".to_string());
    let p = McpUpdatePayload {
        name: "new".into(),
        transport: "stdio".into(),
        command: "npx".into(),
        args: vec!["-y".into()],
        env,
        url: String::new(),
        headers: Default::default(),
    };
    let info = update_server(&db, "old", p).await.unwrap();
    assert_eq!(info.name, "new");

    // 旧名 DB 删除，旧名 agent 配置移除，新名写入
    assert!(store::get_mcp_server(&db, "old").await.unwrap().is_none());
    let row = store::get_mcp_server(&db, "new").await.unwrap().unwrap();
    assert!(row.env_json.contains("secret123")); // *** merge 回旧明文

    let claude_json = home.dir.path().join(".claude.json");
    let content = std::fs::read_to_string(&claude_json).unwrap();
    assert!(content.contains("new"));
    assert!(!content.contains("\"old\""));
}

#[tokio::test]
async fn update_transport_switch_drops_unsupported_agent() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    // 启用 codex（stdio ok）
    set_agent_enabled(&db, "srv", McpAgent::Codex, true)
        .await
        .unwrap();

    // 切到 sse → codex 不支持 → drop
    let p = McpUpdatePayload {
        name: "srv".into(),
        transport: "sse".into(),
        command: String::new(),
        args: vec![],
        env: Default::default(),
        url: "https://mcp.example.com".into(),
        headers: Default::default(),
    };
    update_server(&db, "srv", p).await.unwrap();
    let row = store::get_mcp_server(&db, "srv").await.unwrap().unwrap();
    assert!(!row.enabled_agents.contains("codex"));

    // codex config 应已移除
    let toml_path = home.dir.path().join(".codex/config.toml");
    if let Ok(c) = std::fs::read_to_string(&toml_path) {
        assert!(!c.contains("srv"));
    }

    // 未知 old name → err
    let bad = McpUpdatePayload {
        name: "z".into(),
        transport: "stdio".into(),
        command: "c".into(),
        args: vec![],
        env: Default::default(),
        url: String::new(),
        headers: Default::default(),
    };
    assert!(update_server(&db, "ghost", bad).await.is_err());
}

// ─── parse_pasted_json（纯解析，无 FS）───
#[test]
fn parse_pasted_with_wrapper() {
    let json = r#"{"mcpServers":{"fs":{"command":"npx","args":["-y","pkg"],"env":{"K":"v"}}}}"#;
    let out = parse_pasted_json(json).unwrap();
    assert_eq!(out.len(), 1);
    let (name, cfg) = &out[0];
    assert_eq!(name, "fs");
    assert_eq!(cfg.command, "npx");
    assert_eq!(cfg.args, vec!["-y", "pkg"]);
    assert_eq!(cfg.env.get("K").map(String::as_str), Some("v"));
}

#[test]
fn parse_pasted_bare_map_and_http() {
    let json = r#"{"remote":{"type":"http","url":"https://x.dev","headers":{"A":"b"}}}"#;
    let out = parse_pasted_json(json).unwrap();
    assert_eq!(out.len(), 1);
    assert_eq!(out[0].0, "remote");
    assert_eq!(out[0].1.url, "https://x.dev");
    assert_eq!(out[0].1.transport.as_str(), "http");
}

#[test]
fn parse_pasted_invalid() {
    assert!(parse_pasted_json("not json").is_err());
    assert!(parse_pasted_json("[]").is_err()); // 非 object
    assert!(parse_pasted_json(r#"{"command":"npx"}"#).is_err()); // 无名 entry → 空
}

// ═══ 合并自 aidog_mcp/src/test_mask.rs（原 super = crate::mask） ═══
#[cfg(test)]
mod merged_from_mask {
use crate::mask::*;
use std::collections::BTreeMap;

#[test]
fn mask_env_sensitive_keys() {
    let mut m = BTreeMap::new();
    m.insert("API_KEY".into(), "sk-secret".into());
    m.insert("AUTH_TOKEN".into(), "tok".into());
    m.insert("PASSWORD".into(), "p".into());
    m.insert("DEBUG".into(), "1".into());
    m.insert("CREDS".into(), "c".into()); // 含 credential? no → 'creds' 不含
    let masked = mask_env(m);
    assert_eq!(masked.get("API_KEY").unwrap(), "***");
    assert_eq!(masked.get("AUTH_TOKEN").unwrap(), "***");
    assert_eq!(masked.get("PASSWORD").unwrap(), "***");
    assert_eq!(masked.get("DEBUG").unwrap(), "1"); // 非敏感保留
    // 'creds' 不含敏感词根 → 保留（credential 子串匹配，creds 无 'credential'）
    assert_eq!(masked.get("CREDS").unwrap(), "c");
}

#[test]
fn merge_masked_keeps_old_secret_for_placeholder() {
    let mut old = BTreeMap::new();
    old.insert("API_KEY".into(), "sk-real".into());
    old.insert("DEBUG".into(), "0".into());
    // 前端未改 API_KEY（*** 占位），改 DEBUG，加 NEW_VAR，删（不传）无
    let mut incoming = BTreeMap::new();
    incoming.insert("API_KEY".into(), "***".into());
    incoming.insert("DEBUG".into(), "1".into());
    incoming.insert("NEW_VAR".into(), "x".into());
    let merged = merge_masked(incoming, &old);
    assert_eq!(merged.get("API_KEY").unwrap(), "sk-real"); // *** → 旧明文
    assert_eq!(merged.get("DEBUG").unwrap(), "1"); // 新值
    assert_eq!(merged.get("NEW_VAR").unwrap(), "x"); // 新 key
}

#[test]
fn merge_masked_placeholder_without_old_falls_back() {
    // *** 但旧 DB 无该 key → 保留 ***（不应发生，但兜底不 panic）
    let old = BTreeMap::new();
    let mut incoming = BTreeMap::new();
    incoming.insert("X".into(), "***".into());
    let merged = merge_masked(incoming, &old);
    assert_eq!(merged.get("X").unwrap(), "***");
}
}

// ═══ 合并自 aidog_mcp/src/test_types.rs（原 super = crate::types） ═══
#[cfg(test)]
mod merged_from_types {
use crate::types::*;

#[test]
fn agent_slug_roundtrip() {
    assert_eq!(McpAgent::ClaudeCode.slug(), "claude-code");
    assert_eq!(McpAgent::Codex.slug(), "codex");
    assert_eq!(
        McpAgent::from_slug("claude-code"),
        Some(McpAgent::ClaudeCode)
    );
    assert_eq!(McpAgent::from_slug("codex"), Some(McpAgent::Codex));
    assert_eq!(McpAgent::from_slug("claude"), None); // 非 "claude"
    assert_eq!(McpAgent::from_slug("unknown"), None);
}

#[test]
fn transport_parse_and_support() {
    assert_eq!(McpTransport::parse("stdio"), McpTransport::Stdio);
    assert_eq!(McpTransport::parse("HTTP"), McpTransport::Http);
    assert_eq!(McpTransport::parse("Sse"), McpTransport::Sse);
    assert_eq!(McpTransport::parse(""), McpTransport::Stdio);
    // codex：stdio + streamable http（url + http_headers），不支持 sse
    assert!(McpTransport::Stdio.supported_by(McpAgent::Codex));
    assert!(McpTransport::Http.supported_by(McpAgent::Codex));
    assert!(!McpTransport::Sse.supported_by(McpAgent::Codex));
    // claude 全支持
    assert!(McpTransport::Http.supported_by(McpAgent::ClaudeCode));
}

#[test]
fn row_enabled_set_parse() {
    let row = McpServerRow {
        description: String::new(),
        id: 1,
        name: "foo".into(),
        transport: "stdio".into(),
        command: "".into(),
        args_json: "[]".into(),
        env_json: "{}".into(),
        url: "".into(),
        headers_json: "{}".into(),
        enabled_agents: "claude-code,codex".into(),
        created_at: 0,
        updated_at: 0,
    };
    let set = row.enabled_set();
    assert_eq!(set.len(), 2);
    assert!(set.contains(&McpAgent::ClaudeCode));
    assert!(set.contains(&McpAgent::Codex));
}

#[test]
fn info_masks_sensitive_env() {
    let row = McpServerRow {
        description: String::new(),
        id: 1,
        name: "foo".into(),
        transport: "stdio".into(),
        command: "npx".into(),
        args_json: "[]".into(),
        env_json: r#"{"API_KEY":"secret","DEBUG":"1"}"#.into(),
        url: "".into(),
        headers_json: "{}".into(),
        enabled_agents: "claude-code".into(),
        created_at: 0,
        updated_at: 0,
    };
    let info = McpServerInfo::from(row);
    assert_eq!(info.env.get("API_KEY").unwrap(), "***");
    assert_eq!(info.env.get("DEBUG").unwrap(), "1");
}
}

// ── T0c：配置同步状态 / 描述 / Gemini CLI 与 OpenCode ──

#[tokio::test]
async fn sync_status_reports_missing_modified_and_reconcile_time() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    // 未启用任何 agent：无偏差，从未对账。
    let s = sync_status(&db).await.unwrap();
    assert!(s.ok && s.drift.is_empty());
    assert_eq!(s.last_reconciled_at, None);

    set_agent_enabled(&db, "srv", McpAgent::ClaudeCode, true).await.unwrap();
    assert!(sync_status(&db).await.unwrap().ok, "刚写入的配置与 DB 一致");

    // 外部改坏 ~/.claude.json 里的命令 → modified。
    let path = home.dir.path().join(".claude.json");
    let raw = std::fs::read_to_string(&path).unwrap().replace("npx", "other-cmd");
    std::fs::write(&path, raw).unwrap();
    let s = sync_status(&db).await.unwrap();
    assert!(!s.ok);
    assert_eq!(s.drift.len(), 1);
    assert_eq!(s.drift[0].reason, "modified");
    assert_eq!(s.drift[0].agent, "claude-code");

    // 外部删掉条目 → missing。
    std::fs::write(&path, "{}").unwrap();
    assert_eq!(sync_status(&db).await.unwrap().drift[0].reason, "missing");

    // 对账后恢复一致并记录时刻。
    assert_eq!(resync_all(&db).await.unwrap(), 1);
    let s = sync_status(&db).await.unwrap();
    assert!(s.ok);
    assert!(s.last_reconciled_at.is_some_and(|t| t > 0));
}

#[tokio::test]
async fn description_roundtrips_and_survives_edit_and_rename() {
    let _home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    assert_eq!(list_infos(&db).await[0].description, "");
    assert!(store::set_mcp_server_description(&db, "srv", "  搜索工具  ").await.unwrap());
    assert!(!store::set_mcp_server_description(&db, "nope", "x").await.unwrap());
    assert_eq!(list_infos(&db).await[0].description, "搜索工具");
    let mut p = payload("srv2");
    p.command = "uvx".into();
    update_server(&db, "srv", p).await.unwrap();
    let after = list_infos(&db).await;
    assert_eq!(after.len(), 1);
    assert_eq!(after[0].name, "srv2");
    assert_eq!(after[0].description, "搜索工具", "编辑 / 改名保留描述");
}

async fn list_infos(db: &Db) -> Vec<McpServerInfo> {
    store::list_mcp_servers(db).await.unwrap().into_iter().map(McpServerInfo::from).collect()
}

#[tokio::test]
async fn set_agent_writes_gemini_and_opencode_configs() {
    let home = HomeGuard::new();
    let db = test_db().await;
    add_server(&db, payload("srv")).await.unwrap();
    set_agent_enabled(&db, "srv", McpAgent::GeminiCli, true).await.unwrap();
    set_agent_enabled(&db, "srv", McpAgent::OpenCode, true).await.unwrap();
    let g = std::fs::read_to_string(home.dir.path().join(".gemini/settings.json")).unwrap();
    assert!(g.contains("mcpServers") && g.contains("srv"));
    let o = std::fs::read_to_string(home.dir.path().join(".config/opencode/opencode.json")).unwrap();
    assert!(o.contains("\"mcp\"") && o.contains("\"local\""));
    let row = store::get_mcp_server(&db, "srv").await.unwrap().unwrap();
    assert_eq!(row.enabled_agents, "gemini-cli,opencode");
    assert!(sync_status(&db).await.unwrap().ok);
    set_agent_enabled(&db, "srv", McpAgent::GeminiCli, false).await.unwrap();
    assert!(!std::fs::read_to_string(home.dir.path().join(".gemini/settings.json")).unwrap().contains("\"srv\""));
}
