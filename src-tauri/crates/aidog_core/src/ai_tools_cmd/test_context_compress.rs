//! 上下文压缩单元测试（随 context_compress.rs 1:1）。全部落 tempdir，不碰真实
//! ~/.claude、~/.claude.json、~/.codex，不调用真实 rtk / sqz。
use super::*;
use serde_json::json;

fn paths_in(tmp: &Path) -> Paths {
    let codex = tmp.join("codex");
    std::fs::create_dir_all(&codex).unwrap();
    Paths {
        claude_json: tmp.join("claude.json"),
        codex,
    }
}

fn claude_fixture() -> Value {
    json!({
        "userID": "u",
        "mcpServers": {
            "rea": {"type": "stdio", "command": "mise", "args": ["exec", "node@22", "—-", "npx", "-y", "rea-agents", "mcp"]},
            "gitnexus": {"command": "mise", "args": ["exec", "node@24", "—", "npx", "-y", "gitnexus"], "env": {"K": "v"}},
            "web": {"type": "http", "url": "http://127.0.0.1:9890/mcp", "headers": {"Authorization": "Bearer x"}},
            "events": {"type": "sse", "url": "http://x/sse"}
        },
        "projects": {
            "/p": {"mcpServers": {"local": {"type": "stdio", "command": "node", "args": ["srv.js", "—flag"]}}, "other": 1}
        }
    })
}

#[test]
fn resolve_uses_home_and_codex_home() {
    let g = aidog_db::test_support::HomeGuard::new();
    let p = Paths::resolve().unwrap();
    assert_eq!(p.claude_json, g.home().join(".claude.json"));
    assert_eq!(p.codex, g.home().join(".codex"));
}

#[test]
fn claude_json_wrap_unwrap_round_trip_keeps_non_ascii_and_http() {
    let original = claude_fixture();
    let mut v = original.clone();
    assert!(sqz_apply_claude_json(&mut v, true).unwrap());

    let s = &v["mcpServers"];
    assert_eq!(s["rea"]["command"], "sqz-mcp");
    assert_eq!(
        s["rea"]["args"],
        json!([
            "proxy",
            "--",
            "mise",
            "exec",
            "node@22",
            "—-",
            "npx",
            "-y",
            "rea-agents",
            "mcp"
        ])
    );
    assert_eq!(s["gitnexus"]["env"], json!({"K": "v"}));
    assert_eq!(s["web"], original["mcpServers"]["web"]);
    assert_eq!(s["events"], original["mcpServers"]["events"]);
    assert_eq!(
        v["projects"]["/p"]["mcpServers"]["local"]["args"],
        json!(["proxy", "--", "node", "srv.js", "—flag"])
    );
    assert_eq!(
        s["sqz"],
        json!({"type": "stdio", "command": "sqz-mcp", "args": ["--transport", "stdio"]})
    );
    assert_eq!(
        sqz_missing(&enabled_hooks(), &v, None),
        ["codex:unavailable"]
    );

    // 再开一次：不重复包装
    let once = v.clone();
    assert!(!sqz_apply_claude_json(&mut v, true).unwrap());
    assert_eq!(v, once);

    assert!(sqz_apply_claude_json(&mut v, false).unwrap());
    assert_eq!(v, original);
    // 字节级：序列化后与原始一致（含 em dash）
    assert_eq!(
        serde_json::to_string(&v).unwrap(),
        serde_json::to_string(&original).unwrap()
    );
}

#[test]
fn sqz_self_server_uses_free_name_without_overwriting_existing_entries() {
    let mut v = json!({"mcpServers": {
        "sqz": {"type": "http", "url": "http://sqz"},
        "sqz-mcp": {"type": "http", "url": "http://sqz-mcp"},
        "sqz-mcp-self": {"type": "http", "url": "http://user-self"}
    }});
    assert!(sqz_apply_claude_json(&mut v, true).unwrap());
    assert_eq!(v["mcpServers"]["sqz-mcp-self-2"]["command"], SQZ_BIN);
    assert_eq!(
        v["mcpServers"]["sqz"],
        json!({"type": "http", "url": "http://sqz"})
    );
    assert_eq!(
        v["mcpServers"]["sqz-mcp"],
        json!({"type": "http", "url": "http://sqz-mcp"})
    );
    assert_eq!(
        v["mcpServers"]["sqz-mcp-self"],
        json!({"type": "http", "url": "http://user-self"})
    );
}

#[test]
fn custom_sqz_mcp_command_is_wrapped_and_restored_without_becoming_self_server() {
    let original = json!({"mcpServers": {
        "custom": {"type": "stdio", "command": "sqz-mcp", "args": ["worker", "--profile", "user"]}
    }});
    let mut v = original.clone();
    assert!(sqz_apply_claude_json(&mut v, true).unwrap());
    assert_eq!(
        v["mcpServers"]["custom"]["args"],
        json!(["proxy", "--", "sqz-mcp", "worker", "--profile", "user"])
    );
    assert!(
        v["mcpServers"]
            .as_object()
            .unwrap()
            .values()
            .any(|server| json_is(server, Kind::SelfServer))
    );
    assert!(sqz_apply_claude_json(&mut v, false).unwrap());
    assert_eq!(v, original);
}

#[test]
fn user_wrapped_server_is_not_double_wrapped_and_unwraps_to_rest() {
    let mut v = json!({"mcpServers": {
        "rea": {"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "—-", "mise", "exec", "node@22", "--", "npx", "rea"]},
        "lazy": {"command": "sqz-mcp", "args": ["proxy", "--lazy-tools", "--", "graphify-mcp"]},
        "sqz": {"type": "stdio", "command": "sqz-mcp", "args": ["—transport", "stdio"]}
    }});
    let before = v.clone();
    assert!(!sqz_apply_claude_json(&mut v, true).unwrap());
    assert_eq!(v, before);

    assert!(sqz_apply_claude_json(&mut v, false).unwrap());
    let s = &v["mcpServers"];
    assert_eq!(s["rea"]["command"], "mise");
    assert_eq!(
        s["rea"]["args"],
        json!(["exec", "node@22", "--", "npx", "rea"])
    );
    assert_eq!(s["lazy"]["command"], "graphify-mcp");
    assert_eq!(s["lazy"]["args"], json!([]));
    assert!(s.get("sqz").is_none());
}

#[test]
fn codex_toml_wrap_unwrap_round_trip() {
    let text = r#"model = "gpt-5"

[mcp_servers.gitnexus]
command = "mise"
args = ["exec", "node@24", "—", "npx", "-y", "gitnexus"]

[mcp_servers.gitnexus.env]
K = "v"

[mcp_servers.aidog]
url = "http://127.0.0.1:9890/mcp"
"#;
    let original: toml::Table = toml::from_str(text).unwrap();
    let mut t = original.clone();
    assert!(sqz_apply_codex(&mut t, true).unwrap());
    let g = &t["mcp_servers"]["gitnexus"];
    assert_eq!(g["command"].as_str(), Some("sqz-mcp"));
    let args: Vec<&str> = g["args"]
        .as_array()
        .unwrap()
        .iter()
        .map(|a| a.as_str().unwrap())
        .collect();
    assert_eq!(
        args,
        [
            "proxy", "--", "mise", "exec", "node@24", "—", "npx", "-y", "gitnexus"
        ]
    );
    assert_eq!(g["env"]["K"].as_str(), Some("v"));
    assert_eq!(t["mcp_servers"]["aidog"], original["mcp_servers"]["aidog"]);
    assert_eq!(t["mcp_servers"]["sqz"]["command"].as_str(), Some("sqz-mcp"));

    let once = t.clone();
    assert!(!sqz_apply_codex(&mut t, true).unwrap());
    assert_eq!(t, once);

    assert!(sqz_apply_codex(&mut t, false).unwrap());
    assert_eq!(t, original);
}

fn enabled_hooks() -> Value {
    let mut cfg = json!({});
    let mut hl = SqzHookLedger::default();
    sqz_apply_hooks_ledger(&mut cfg, true, &mut hl).unwrap();
    cfg
}

#[test]
fn status_off_when_one_server_unwrapped() {
    let mut cj = claude_fixture();
    sqz_apply_claude_json(&mut cj, true).unwrap();
    let mut cx: toml::Table = toml::from_str("[mcp_servers.a]\ncommand = \"x\"\n").unwrap();
    sqz_apply_codex(&mut cx, true).unwrap();
    assert!(sqz_missing(&enabled_hooks(), &cj, Some(&cx)).is_empty());

    cj["projects"]["/p"]["mcpServers"]["new"] = json!({"command": "y", "args": []});
    assert_eq!(
        sqz_missing(&enabled_hooks(), &cj, Some(&cx)),
        ["wrap:claude:/p:new"]
    );
    assert_eq!(
        sqz_missing(&json!({}), &cj, Some(&cx)),
        ["hook:PostToolUse", "hook:PreCompact", "wrap:claude:/p:new"]
    );
    let bare: toml::Table = toml::from_str("[mcp_servers.a]\ncommand = \"x\"\n").unwrap();
    assert_eq!(
        sqz_missing(&enabled_hooks(), &cj, Some(&bare)),
        ["wrap:claude:/p:new", "wrap:codex:a", "self:codex"]
    );
    assert_eq!(
        sqz_missing(&enabled_hooks(), &cj, None),
        ["wrap:claude:/p:new", "codex:unavailable"]
    );
}

#[test]
fn hooks_disable_keeps_user_hooks() {
    let mut hl = SqzHookLedger::default();
    let mut cfg = json!({"hooks": {
        "PostToolUse": [{"matcher": "Bash", "hooks": [
            {"type": "command", "command": "my-lint"},
            {"type": "command", "command": "sqz hook claude-post"}
        ]}],
        "SessionStart": [{"matcher": "compact", "hooks": [{"type": "command", "command": "sqz resume"}]}]
    }});
    sqz_apply_hooks_ledger(&mut cfg, true, &mut hl).unwrap();
    assert!(has_hook(&cfg, "PreCompact", "sqz hook precompact"));
    // 已有的 claude-post 不重复加
    assert_eq!(cfg["hooks"]["PostToolUse"].as_array().unwrap().len(), 1);

    sqz_apply_hooks_ledger(&mut cfg, false, &mut hl).unwrap();
    // 开启前已有的 claude-post（记入 preexisting）保留；开启时新加的 precompact 删除。
    assert_eq!(
        cfg,
        json!({"hooks": {
            "PostToolUse": [{"matcher": "Bash", "hooks": [
                {"type": "command", "command": "my-lint"},
                {"type": "command", "command": "sqz hook claude-post"}
            ]}],
            "SessionStart": [{"matcher": "compact", "hooks": [{"type": "command", "command": "sqz resume"}]}]
        }})
    );
    assert!(!has_hook(&cfg, "PreCompact", "sqz hook precompact"));
}

#[test]
fn rtk_claude_hook_matches_user_shape() {
    let mut cfg = json!({"model": "x"});
    add_hook(&mut cfg, "PreToolUse", None, RTK_CLAUDE_CMD).unwrap();
    assert_eq!(
        cfg["hooks"]["PreToolUse"],
        json!([{"hooks": [{"type": "command", "command": "rtk hook claude"}]}])
    );
    remove_hook(&mut cfg, "PreToolUse", RTK_CLAUDE_CMD);
    assert_eq!(cfg, json!({"model": "x"}));
}

/// 模拟 `rtk init -g --codex`（rtk 1.2.0 隔离 HOME 实测产物形状）。
fn fake_rtk_init(codex: &Path) {
    let rtk_md = codex.join("RTK.md");
    std::fs::write(
        &rtk_md,
        "<!-- rtk-owned: written by `rtk init --codex` -->\n\n# Command output\n",
    )
    .unwrap();
    let hooks = codex.join("hooks.json");
    let mut v: Value = std::fs::read_to_string(&hooks)
        .ok()
        .and_then(|s| serde_json::from_str(&s).ok())
        .unwrap_or_else(|| json!({}));
    add_hook(&mut v, "PreToolUse", Some("Bash"), RTK_CODEX_CMD).unwrap();
    std::fs::write(&hooks, serde_json::to_string_pretty(&v).unwrap()).unwrap();
    let agents = codex.join("AGENTS.md");
    let cur = std::fs::read_to_string(&agents).unwrap_or_default();
    std::fs::write(&agents, format!("{cur}\n@{}\n", rtk_md.display())).unwrap();
}

#[test]
fn rtk_codex_disable_restores_exactly_what_was_recorded() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    std::fs::write(codex.join("AGENTS.md"), "user agents line\n").unwrap();
    std::fs::write(codex.join("config.toml"), "model = \"m\"\n").unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));
    assert_eq!(rec.len(), 3);
    assert!(rtk_codex_on(&codex));

    // 再开一次不丢最早的 before
    let before = snapshot(&codex);
    record_changes(&mut rec, before, snapshot(&codex));
    assert_eq!(
        rec["AGENTS.md"].before.as_deref(),
        Some("user agents line\n")
    );

    rtk_codex_disable(&codex, &rec).unwrap();
    assert_eq!(
        std::fs::read_to_string(codex.join("AGENTS.md")).unwrap(),
        "user agents line\n"
    );
    assert!(!codex.join("RTK.md").exists());
    assert!(!codex.join("hooks.json").exists());
    assert_eq!(
        std::fs::read_to_string(codex.join("config.toml")).unwrap(),
        "model = \"m\"\n"
    );
    assert!(!rtk_codex_on(&codex));
}

#[test]
fn rtk_codex_disable_keeps_hook_not_written_by_aidog() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    let mut hooks = json!({});
    add_hook(&mut hooks, "PreToolUse", Some("Bash"), RTK_CODEX_CMD).unwrap();
    std::fs::write(
        codex.join("hooks.json"),
        serde_json::to_string_pretty(&hooks).unwrap(),
    )
    .unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));
    assert!(!rec.contains_key("hooks.json"));

    rtk_codex_disable(&codex, &rec).unwrap();
    let current: Value =
        serde_json::from_str(&std::fs::read_to_string(codex.join("hooks.json")).unwrap()).unwrap();
    assert!(has_hook(&current, "PreToolUse", RTK_CODEX_CMD));
}

#[test]
fn rtk_codex_disable_after_user_edits_removes_only_rtk_parts() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    std::fs::write(codex.join("AGENTS.md"), "user agents line\n").unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));

    // 用户事后改了生成说明，并追加了自己的指令
    let rtk = std::fs::read_to_string(codex.join("RTK.md")).unwrap();
    std::fs::write(codex.join("RTK.md"), format!("{rtk}# My RTK note\n")).unwrap();
    let agents = std::fs::read_to_string(codex.join("AGENTS.md")).unwrap();
    std::fs::write(codex.join("AGENTS.md"), format!("{agents}my rule\n")).unwrap();
    let mut hooks: Value =
        serde_json::from_str(&std::fs::read_to_string(codex.join("hooks.json")).unwrap()).unwrap();
    add_hook(&mut hooks, "Stop", None, "my-stop").unwrap();
    std::fs::write(
        codex.join("hooks.json"),
        serde_json::to_string(&hooks).unwrap(),
    )
    .unwrap();

    rtk_codex_disable(&codex, &rec).unwrap();
    let agents = std::fs::read_to_string(codex.join("AGENTS.md")).unwrap();
    assert!(agents.contains("user agents line\n") && agents.contains("my rule\n"));
    assert!(!agents.contains("RTK.md"));
    assert_eq!(
        std::fs::read_to_string(codex.join("RTK.md")).unwrap(),
        "# My RTK note\n"
    );
    let hooks: Value =
        serde_json::from_str(&std::fs::read_to_string(codex.join("hooks.json")).unwrap()).unwrap();
    assert_eq!(
        hooks,
        json!({"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "my-stop"}]}]}})
    );
    assert!(!rtk_codex_on(&codex));
}

#[test]
fn sqz_file_transaction_rolls_back_when_second_write_fails() {
    let tmp = tempfile::tempdir().unwrap();
    let claude = tmp.path().join("claude.json");
    let codex = tmp.path().join("config.toml");
    std::fs::write(&codex, "model = \"before\"\n").unwrap();
    let mut writes = 0;
    let result = write_transaction(
        vec![
            (claude.clone(), "{\"hooks\": {}}".to_string(), None),
            (
                codex.clone(),
                "model = \"after\"\n".to_string(),
                Some("model = \"before\"\n".to_string()),
            ),
        ],
        |path, content| {
            writes += 1;
            if writes == 2 {
                return Err("simulated second-write failure".into());
            }
            std::fs::write(path, content).map_err(|e| e.to_string())
        },
        |path| std::fs::remove_file(path).map_err(|e| e.to_string()),
    );

    assert!(
        result
            .unwrap_err()
            .contains("simulated second-write failure")
    );
    assert!(!claude.exists());
    assert_eq!(
        std::fs::read_to_string(codex).unwrap(),
        "model = \"before\"\n"
    );
}

#[tokio::test]
async fn sqz_files_refuse_invalid_json_and_write_nothing() {
    let tmp = tempfile::tempdir().unwrap();
    let db = aidog_db::test_support::test_db().await;
    let p = paths_in(tmp.path());
    std::fs::write(&p.claude_json, "{bad").unwrap();
    let cx = p.codex.join("config.toml");
    std::fs::write(&cx, "[mcp_servers.a]\ncommand = \"x\"\n").unwrap();
    assert!(sqz_apply_files_ledger(&p, true, &db).await.is_err());
    assert_eq!(std::fs::read_to_string(&p.claude_json).unwrap(), "{bad");
    assert_eq!(
        std::fs::read_to_string(&cx).unwrap(),
        "[mcp_servers.a]\ncommand = \"x\"\n"
    );
}

#[tokio::test]
async fn sqz_enable_creates_missing_codex_config_directory() {
    let db = aidog_db::test_support::test_db().await;
    let tmp = tempfile::tempdir().unwrap();
    let p = Paths {
        claude_json: tmp.path().join("claude.json"),
        codex: tmp.path().join("codex"),
    };
    std::fs::write(&p.claude_json, "{}").unwrap();
    let _ = &db;
    sqz_apply_files_ledger(&p, true, &db).await.unwrap();
    let config = p.codex.join("config.toml");
    let parsed: toml::Table = toml::from_str(&std::fs::read_to_string(config).unwrap()).unwrap();
    assert!(toml_is(&parsed["mcp_servers"]["sqz"], Kind::SelfServer));
}

#[tokio::test]
async fn sqz_files_refuse_invalid_toml_and_write_nothing() {
    let tmp = tempfile::tempdir().unwrap();
    let db = aidog_db::test_support::test_db().await;
    let p = paths_in(tmp.path());
    std::fs::write(&p.claude_json, "{\"settings\": true}").unwrap();
    let cx = p.codex.join("config.toml");
    std::fs::write(&cx, "[mcp_servers.a\ncommand = \"x\"").unwrap();
    assert!(sqz_apply_files_ledger(&p, true, &db).await.is_err());
    assert_eq!(
        std::fs::read_to_string(&p.claude_json).unwrap(),
        "{\"settings\": true}"
    );
    assert_eq!(
        std::fs::read_to_string(&cx).unwrap(),
        "[mcp_servers.a\ncommand = \"x\""
    );
}

#[tokio::test]
async fn sqz_files_enable_then_disable_round_trip_on_disk() {
    let tmp = tempfile::tempdir().unwrap();
    let db = aidog_db::test_support::test_db().await;
    let p = paths_in(tmp.path());
    std::fs::write(
        &p.claude_json,
        serde_json::to_string_pretty(&claude_fixture()).unwrap(),
    )
    .unwrap();
    let cx = p.codex.join("config.toml");
    std::fs::write(&cx, "[mcp_servers.a]\ncommand = \"x\"\nargs = [\"—y\"]\n").unwrap();

    let _ = &db;
    sqz_apply_files_ledger(&p, true, &db).await.unwrap();
    assert_eq!(
        sqz_file_missing(&p, &enabled_hooks()).unwrap(),
        Vec::<String>::new()
    );
    sqz_apply_files_ledger(&p, false, &db).await.unwrap();
    let v: Value = serde_json::from_str(&std::fs::read_to_string(&p.claude_json).unwrap()).unwrap();
    assert_eq!(v, claude_fixture());
    let t: toml::Table = toml::from_str(&std::fs::read_to_string(&cx).unwrap()).unwrap();
    assert_eq!(
        t["mcp_servers"]["a"]["args"].as_array().unwrap()[0].as_str(),
        Some("—y")
    );
    assert!(t["mcp_servers"].get("sqz").is_none());
}

/// 用户自装的 `sqz-mcp proxy --custom x`（未知旗标组合）关闭时不还原——旧逻辑按
/// Wrapped 撕开会把上游命令撕成 `--custom`；照 Plain 处理，原样保留。
#[test]
fn sqz_disable_leaves_unknown_flag_proxy_shape_untouched() {
    let original = json!({"mcpServers": {
        "user": {"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "--custom", "x"]}
    }});
    let mut v = original.clone();
    assert!(!sqz_apply_claude_json(&mut v, false).unwrap());
    assert_eq!(
        v, original,
        "unknown flag combination must not be unwrapped"
    );
}

/// 未知旗标组合照 Plain 处理：开启时再包一层，关闭时可还原回用户原始形状。
#[test]
fn sqz_unknown_flag_shape_is_wrapped_and_restored() {
    let original = json!({"mcpServers": {
        "user": {"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "--custom", "x"]}
    }});
    let mut v = original.clone();
    assert!(sqz_apply_claude_json(&mut v, true).unwrap());
    assert_eq!(
        v["mcpServers"]["user"]["args"],
        json!(["proxy", "--", "sqz-mcp", "proxy", "--custom", "x"])
    );
    assert!(sqz_apply_claude_json(&mut v, false).unwrap());
    assert_eq!(v, original);
}

/// 用户旗标经 dash_norm 归一（`—no-desc` 同 `--no-desc`）也应识别为已知形状并还原。
#[test]
fn sqz_unwrap_tolerates_em_dash_flags() {
    let original = json!({"mcpServers": {
        "u": {"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "—no-desc", "—", "mise", "exec"]}
    }});
    let mut v = original.clone();
    assert!(sqz_apply_claude_json(&mut v, false).unwrap());
    assert_eq!(v["mcpServers"]["u"]["command"], "mise");
    assert_eq!(v["mcpServers"]["u"]["args"], json!(["exec"]));
}

/// RTK.md 前插内容后，rtk 段按段边界定位删除，前插内容保留。
#[test]
fn rtk_codex_disable_removes_rtk_md_block_even_with_user_prelude() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    std::fs::write(codex.join("AGENTS.md"), "user agents line\n").unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));

    let rtk = std::fs::read_to_string(codex.join("RTK.md")).unwrap();
    std::fs::write(codex.join("RTK.md"), format!("# My preamble\n\n{rtk}")).unwrap();

    rtk_codex_disable(&codex, &rec).unwrap();
    assert_eq!(
        std::fs::read_to_string(codex.join("RTK.md")).unwrap(),
        "# My preamble\n\n",
        "rtk block must be removed, user preamble kept"
    );
}

/// 记录的 rtk 段在当前文件中定位不到（用户整份重写）→ 报明确错误而非静默成功。
#[test]
fn rtk_codex_disable_errors_when_rtk_md_block_unlocatable() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    std::fs::write(codex.join("AGENTS.md"), "user agents line\n").unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));

    std::fs::write(codex.join("RTK.md"), "totally rewritten by user\n").unwrap();

    let err = rtk_codex_disable(&codex, &rec).unwrap_err();
    assert!(
        err.contains("RTK.md"),
        "error must name the file, got: {err}"
    );
}

/// ── sqz own-write ledger：关闭只删 aidog 写入的内容 ──────────────────
/// 用户自装的同形条目（手写 sqz-mcp stdio / 手加钩子 / 手写包装）关闭时必须原样保留：
/// 无记录可对上的条目一律不删（不再按形状猜）。
#[test]
fn sqz_disable_via_ledger_spares_user_written_entries() {
    // 1. 用户自写的 sqz-mcp --transport stdio 顶层服务（形状与 aidog 写的一样）
    let mut cj = json!({"mcpServers": {
        "mine": {"type": "stdio", "command": "sqz-mcp", "args": ["—transport", "stdio"]}
    }});
    let mut ledger = SqzLedger::default();
    assert!(!sqz_apply_claude_json_ledger(&mut cj, false, &mut ledger).unwrap());
    assert_eq!(
        cj["mcpServers"]["mine"],
        json!({"type": "stdio", "command": "sqz-mcp", "args": ["—transport", "stdio"]}),
        "user-written self server must survive disable"
    );

    // 2. 用户手加的 sqz 钩子：开启时已被记为 preexisting → 关闭不删
    let mut cfg = json!({"hooks": {
        "PreCompact": [{"hooks": [{"type": "command", "command": "sqz hook precompact"}]}]
    }});
    let mut hook_ledger = SqzHookLedger {
        preexisting: vec![("PreCompact".into(), "sqz hook precompact".into())],
    };
    sqz_apply_hooks_ledger(&mut cfg, false, &mut hook_ledger).unwrap();
    assert!(
        has_hook(&cfg, "PreCompact", "sqz hook precompact"),
        "user-written hook recorded as preexisting must survive"
    );

    // 3. 用户手写的包装层：无记录 → 不还原
    let mut cj2 = json!({"mcpServers": {
        "rea": {"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "—-", "mise", "exec", "node@22"]}
    }});
    sqz_apply_claude_json_ledger(&mut cj2, false, &mut ledger).unwrap();
    assert_eq!(
        cj2["mcpServers"]["rea"]["command"], "sqz-mcp",
        "user-written wrapper must survive"
    );
}

/// aidog 开启时记 ledger、关闭时按 ledger 精确还原（含用户改过键名后仍能对上）。
#[test]
fn sqz_enable_records_ledger_and_disable_restores_exactly() {
    let mut cj = claude_fixture();
    let mut ledger = SqzLedger::default();
    sqz_apply_claude_json_ledger(&mut cj, true, &mut ledger).unwrap();
    assert!(!ledger.is_empty(), "enable must record changes");

    // 用户改名 aidog 加的 self server（其余未动）
    if let Some(m) = cj.get_mut("mcpServers").and_then(Value::as_object_mut) {
        let renamed = m.remove("sqz").expect("aidog-added self server");
        m.insert("sqz-mcp-self".to_string(), renamed);
    }

    sqz_apply_claude_json_ledger(&mut cj, false, &mut ledger).unwrap();
    let s = &cj["mcpServers"];
    // 被包装的上游全部还原
    assert_eq!(s["rea"]["command"], "mise");
    assert_eq!(s["gitnexus"]["command"], "mise");
    assert_eq!(
        cj["projects"]["/p"]["mcpServers"]["local"]["command"],
        "node"
    );
    // 用户改名后的 self server 仍被删（ledger 记录的是写入时的内容对，不靠名字）
    assert!(
        s.get("sqz-mcp-self").is_none(),
        "aidog-added self server must be removed even after rename"
    );
}

/// codex 侧同构：ledger 记录 → 关闭还原，用户自写条目保留。
#[test]
fn sqz_codex_ledger_round_trip_spares_user_entries() {
    let text = r#"
[mcp_servers.aidog-mine]
command = "sqz-mcp"
args = ["--transport", "stdio"]

[mcp_servers.up]
command = "x"
args = ["—y"]
"#;
    let mut t: toml::Table = toml::from_str(text).unwrap();
    let mut ledger = SqzLedger::default();
    sqz_apply_codex_ledger(&mut t, true, &mut ledger).unwrap();

    sqz_apply_codex_ledger(&mut t, false, &mut ledger).unwrap();
    let servers = &t["mcp_servers"];
    assert!(
        servers.get("aidog-mine").is_some(),
        "user-written codex server must survive"
    );
    assert!(
        servers.get("sqz").is_none(),
        "aidog-added codex self server must be removed"
    );
    assert_eq!(servers["up"]["command"], toml::Value::String("x".into()));
}

/// 计数删除（复核①）：同形条目多于 before=None 记录时，多出的（用户自写）保留。
/// 同名（未改名）条目优先消费记录；其余按内容逐条至多删一条。
#[test]
fn sqz_disable_inserted_removal_is_counted_per_record() {
    // claude：开启插入 self server → 用户再自写两份同形 → 关闭只删 aidog 的那份
    let mut cj = json!({"mcpServers": {}});
    let mut ledger = SqzLedger::default();
    sqz_apply_claude_json_ledger(&mut cj, true, &mut ledger).unwrap();
    let self_entry = cj["mcpServers"]["sqz"].clone();

    let mut cj2 = json!({"mcpServers": {
        "mine": self_entry.clone(),
        "mine2": self_entry.clone()
    }});
    cj2["mcpServers"]["sqz"] = self_entry.clone();
    assert!(sqz_apply_claude_json_ledger(&mut cj2, false, &mut ledger).unwrap());
    let s = &cj2["mcpServers"];
    assert!(
        s.get("sqz").is_none(),
        "aidog-added self server must be removed"
    );
    assert_eq!(
        s["mine"], self_entry,
        "user-written same-shape entry must survive (counted removal)"
    );
    assert_eq!(
        s["mine2"], self_entry,
        "surplus user entries preserved when records exhausted"
    );

    // codex：同构
    let mut t: toml::Table = toml::from_str("[mcp_servers]\n").unwrap();
    let mut ledger2 = SqzLedger::default();
    sqz_apply_codex_ledger(&mut t, true, &mut ledger2).unwrap();
    let self_val = t["mcp_servers"]["sqz"].clone();
    {
        let servers = t.get_mut("mcp_servers").unwrap().as_table_mut().unwrap();
        servers.insert("mine".into(), self_val.clone());
        servers.insert("mine2".into(), self_val.clone());
    }
    assert!(sqz_apply_codex_ledger(&mut t, false, &mut ledger2).unwrap());
    let servers = t["mcp_servers"].as_table().unwrap();
    assert!(
        !servers.contains_key("sqz"),
        "aidog-added codex self server must be removed"
    );
    assert!(
        servers.contains_key("mine") && servers.contains_key("mine2"),
        "surplus user codex entries preserved, got keys: {:?}",
        servers.keys().collect::<Vec<_>>()
    );
}

/// wrap 残留报告（复核④）：改名后的 wrapped 条目（内容 = ledger 写后、键名对不上）
/// 报 `stale-wrap:`；可还原的不报；用户自写同形包装（内容无记录）不报。
#[test]
fn sqz_wrap_residue_reports_renamed_wrapped_entries_only() {
    let mut cj = claude_fixture();
    let mut ledger = SqzLedger::default();
    sqz_apply_claude_json_ledger(&mut cj, true, &mut ledger).unwrap();

    // 用户把 aidog 包装的 "rea" 改名成 "mine"：内容仍是 ledger 写后内容，键名对不上
    let mut renamed = cj.clone();
    if let Some(m) = renamed.get_mut("mcpServers").and_then(Value::as_object_mut) {
        let e = m.remove("rea").expect("wrapped entry present");
        m.insert("mine".to_string(), e);
    }
    let out = sqz_wrap_residue(&renamed, None, &ledger);
    assert_eq!(
        out,
        vec!["stale-wrap:claude:mine"],
        "renamed wrapped entry must be reported, got {out:?}"
    );

    // 未改名（关闭可还原）不报
    let out2 = sqz_wrap_residue(&cj, None, &ledger);
    assert!(
        out2.is_empty(),
        "restorable wrapped entries are not residue, got {out2:?}"
    );

    // 用户自写同形包装（ledger 无此内容）不报
    let mut manual = cj.clone();
    manual["mcpServers"]["userwrap"] =
        json!({"type": "stdio", "command": "sqz-mcp", "args": ["proxy", "--", "usercmd", "--x"]});
    let out3 = sqz_wrap_residue(&manual, None, &ledger);
    assert!(
        out3.iter().all(|k| !k.contains("userwrap")),
        "user-written same-shape wrap is not residue, got {out3:?}"
    );

    // codex 同构：改名 wrapped server 报 stale-wrap:codex:<n>
    let text = r#"
[mcp_servers.up]
command = "x"
args = ["—y"]
"#;
    let mut t: toml::Table = toml::from_str(text).unwrap();
    let mut ledger2 = SqzLedger::default();
    sqz_apply_codex_ledger(&mut t, true, &mut ledger2).unwrap();
    {
        let servers = t.get_mut("mcp_servers").unwrap().as_table_mut().unwrap();
        let e = servers.remove("up").unwrap();
        servers.insert("mine".into(), e);
    }
    let out4 = sqz_wrap_residue(&json!({}), Some(&t), &ledger2);
    assert_eq!(
        out4,
        vec!["stale-wrap:codex:mine"],
        "renamed codex wrapped entry must be reported, got {out4:?}"
    );
}

// ─── 统计解析（sqz stats --json / rtk gain --format json 一手样例）───

#[tokio::test]
async fn rtk_double_write_reports_failures_per_side_and_runs_sibling() {
    let (claude, codex) = rtk_apply_both(
        async { Err::<(), _>("claude config failed".to_string()) },
        async { Ok::<(), String>(()) },
    )
    .await;
    assert_eq!(claude.as_deref(), Some("claude config failed"));
    assert_eq!(codex, None);

    let (claude, codex) = rtk_apply_both(async { Ok::<(), String>(()) }, async {
        Err::<(), _>("codex init failed".to_string())
    })
    .await;
    assert_eq!(claude, None);
    assert_eq!(codex.as_deref(), Some("codex init failed"));
}

#[test]
fn parse_sqz_and_rtk_stats_from_cli_json() {
    let sqz_json = r#"{"avgReduction":27.56,"cacheEntries":91610,"cacheSize":12345,"regretExpands":143,"regretReruns":1,"tokensIn":23276773,"tokensOut":16860995,"tokensSaved":6415778,"totalCompressions":19037}"#;
    let sqz = parse_sqz_stats(sqz_json).expect("sqz stats json parses");
    assert_eq!(sqz.total_compressions, 19037);
    assert_eq!(sqz.tokens_saved, 6415778);
    assert!((sqz.avg_reduction - 27.56).abs() < 1e-9);

    let rtk_json = r#"{"summary":{"total_commands":227267,"total_input":68748427,"total_output":44138825,"total_saved":24670175,"avg_savings_pct":35.88,"total_time_ms":1,"avg_time_ms":1140,"oversized_excluded":3653}}"#;
    let rtk = parse_rtk_gain(rtk_json).expect("rtk gain json parses");
    assert_eq!(rtk.total_commands, 227267);
    assert_eq!(rtk.total_saved, 24670175);
    assert!((rtk.avg_savings_pct - 35.88).abs() < 1e-9);

    // 非法 / 空输出 → None（统计缺失不报错）
    assert!(parse_sqz_stats("").is_none());
    assert!(parse_sqz_stats("not json").is_none());
    assert!(parse_rtk_gain("{}").is_none());
    assert!(parse_rtk_gain("").is_none());
}

// ─── 统计解析（rtk gain -d / sqz gain 文本）─────────────────

#[test]
fn rtk_daily_parse_extracts_iso_dates_saved_and_rate() {
    let out = r#"{"summary":{"total_commands":2},"daily":[
        {"date":"2026-08-20","commands":903,"input_tokens":234202,"output_tokens":157327,"saved_tokens":77222,"savings_pct":32.97239135447178,"total_time_ms":858101,"avg_time_ms":1080},
        {"date":"2026-08-21","commands":709,"input_tokens":306761,"output_tokens":145889,"saved_tokens":161444,"savings_pct":52.63,"total_time_ms":864146,"avg_time_ms":1378}
    ]}"#;
    let daily = parse_rtk_daily(out);
    assert_eq!(daily.len(), 2);
    assert_eq!(daily[0].date, "2026-08-20");
    assert_eq!(daily[0].saved_tokens, 77222);
    assert_eq!(daily[0].commands, 903);
    assert!((daily[0].savings_pct - 32.97239135447178).abs() < 1e-9);
}

#[test]
fn rtk_daily_parse_invalid_or_summary_only_yields_empty() {
    assert!(parse_rtk_daily("not json").is_empty());
    assert!(parse_rtk_daily(r#"{"summary":{"total_commands":1}}"#).is_empty());
}

#[test]
fn sqz_gain_parse_keeps_recent_days_in_current_year() {
    let today = chrono::NaiveDate::from_ymd_opt(2026, 11, 18).unwrap();
    let out = "  📈 Token Savings (last 7 days)\n  ─────\n  \
        11-17 │██████████████████████████████│ 246984 saved\n  \
        11-12 │█████                         │  49251 saved\n  \
        ─────\n  Total: 20081 compressions, 6609966 tokens saved (27.5% avg)\n";
    let daily = parse_sqz_gain(out, today);
    assert_eq!(
        daily,
        vec![
            SqzDaily { date: "2026-11-17".into(), saved_tokens: 246984, used_tokens: None, compressions: None },
            SqzDaily { date: "2026-11-12".into(), saved_tokens: 49251, used_tokens: None, compressions: None },
        ]
    );
}

#[test]
fn sqz_gain_parse_rolls_new_year_boundary_to_previous_year() {
    let today = chrono::NaiveDate::from_ymd_opt(2026, 1, 5).unwrap();
    let out = "  12-31 │██████│ 60000 saved\n  01-04 │██│ 20000 saved\n";
    let daily = parse_sqz_gain(out, today);
    assert_eq!(
        daily,
        vec![
            SqzDaily { date: "2025-12-31".into(), saved_tokens: 60000, used_tokens: None, compressions: None },
            SqzDaily { date: "2026-01-04".into(), saved_tokens: 20000, used_tokens: None, compressions: None },
        ]
    );
}

#[test]
fn sqz_gain_parse_skips_garbage_lines_without_fabricating() {
    let today = chrono::NaiveDate::from_ymd_opt(2026, 11, 18).unwrap();
    let daily = parse_sqz_gain("garbage\n99-99 │██│ 5 saved\n\n", today);
    assert!(daily.is_empty(), "无效月日/日期行必须跳过，不伪造");
}

/// sqz 真实 schema（`~/.sqz/sessions.db`，2026-11-21 实读）的临时库。
fn sqz_db_fixture(rows: &[(i64, i64, &str)]) -> (tempfile::TempDir, std::path::PathBuf) {
    let dir = tempfile::tempdir().unwrap();
    let path = dir.path().join("sessions.db");
    let c = rusqlite::Connection::open(&path).unwrap();
    c.execute_batch(
        "CREATE TABLE compression_log (id INTEGER PRIMARY KEY AUTOINCREMENT, tokens_original INTEGER NOT NULL, \
         tokens_compressed INTEGER NOT NULL, stages_applied TEXT NOT NULL, mode TEXT NOT NULL DEFAULT 'auto', \
         created_at TEXT NOT NULL, project_dir TEXT);",
    )
    .unwrap();
    for (o, z, at) in rows {
        c.execute(
            "INSERT INTO compression_log (tokens_original, tokens_compressed, stages_applied, created_at) VALUES (?1, ?2, '[]', ?3)",
            rusqlite::params![o, z, at],
        )
        .unwrap();
    }
    (dir, path)
}

#[test]
fn sqz_db_aggregates_used_saved_and_count_per_utc_day() {
    let (_d, path) = sqz_db_fixture(&[
        (1000, 700, "2026-11-18T01:00:00.1+00:00"),
        (500, 500, "2026-11-18T23:59:59.9+00:00"),
        (2000, 1000, "2026-11-19T10:44:16.977368+00:00"),
    ]);
    let daily = sqz_daily_from_db(&path).expect("有效库应读出每日");
    assert_eq!(
        daily,
        vec![
            SqzDaily { date: "2026-11-18".into(), saved_tokens: 300, used_tokens: Some(1500), compressions: Some(2) },
            SqzDaily { date: "2026-11-19".into(), saved_tokens: 1000, used_tokens: Some(2000), compressions: Some(1) },
        ]
    );
}

#[test]
fn sqz_db_missing_file_or_table_falls_back_to_none() {
    let dir = tempfile::tempdir().unwrap();
    let missing = dir.path().join("nope.db");
    assert!(sqz_daily_from_db(&missing).is_none());
    assert!(!missing.exists(), "只读打开不得创建库文件");
    let empty = dir.path().join("empty.db");
    rusqlite::Connection::open(&empty).unwrap().execute_batch("CREATE TABLE other (x INTEGER);").unwrap();
    assert!(sqz_daily_from_db(&empty).is_none(), "缺 compression_log 表 → 回退");
}

#[tokio::test]
async fn stats_cache_round_trips_and_ignores_garbage() {
    let db = aidog_db::test_support::test_db().await;
    assert!(load_stats_cache(&db).await.is_none(), "从未拉取 → 无缓存");
    let stats = ContextCompressStats {
        rtk: parse_rtk_gain(r#"{"summary":{"total_commands":3,"total_input":100,"total_output":40,"total_saved":60,"avg_savings_pct":60.0}}"#),
        sqz: None,
        rtk_daily: vec![RtkDaily { date: "2026-11-20".into(), commands: 3, input_tokens: 100, output_tokens: 40, saved_tokens: 60, savings_pct: 60.0 }],
        sqz_daily: vec![SqzDaily { date: "2026-11-20".into(), saved_tokens: 7, used_tokens: Some(10), compressions: Some(1) }],
        context_mode: None,
    };
    store_stats_cache(&db, &stats, 1_795_000_000_000).await.unwrap();
    let got = load_stats_cache(&db).await.expect("拉取后应有缓存");
    assert_eq!(got.fetched_at, 1_795_000_000_000);
    assert_eq!(serde_json::to_value(&got.stats).unwrap(), serde_json::to_value(&stats).unwrap());
    // 与 ledger 键互不覆盖
    store_record(&db, &RtkCodexRecord::default()).await.unwrap();
    assert!(load_stats_cache(&db).await.is_some());

    set_setting(&db, STATS_CACHE_KEY, json!({"stats": "bad"})).await.unwrap();
    assert!(load_stats_cache(&db).await.is_none(), "无法解析 → None");
}

fn ctx_stats_fixture(tmp: &Path, name: &str, body: Value) {
    let dir = tmp.join("sessions");
    std::fs::create_dir_all(&dir).unwrap();
    std::fs::write(dir.join(name), body.to_string()).unwrap();
}

#[test]
fn context_mode_stats_aggregates_sums_and_max_lifetime() {
    let tmp = tempfile::tempdir().unwrap();
    ctx_stats_fixture(tmp.path(), "stats-aaa.json", json!({
        "schemaVersion": 2, "total_calls": 10, "bytes_returned": 100, "bytes_indexed": 300,
        "bytes_sandboxed": 0, "cache_hits": 0, "cache_bytes_saved": 0, "kept_out": 300,
        "total_processed": 400, "reduction_pct": 75, "tokens_saved": 75,
        "dollars_saved_session": 0.5, "tokens_saved_lifetime": 1000, "dollars_saved_lifetime": 5.0
    }));
    ctx_stats_fixture(tmp.path(), "stats-bbb.json", json!({
        "total_calls": 2, "kept_out": 10, "total_processed": 100, "tokens_saved": 3,
        "dollars_saved_session": 0.1, "tokens_saved_lifetime": 2000, "dollars_saved_lifetime": 9.0
    }));
    // 非 stats JSON 与垃圾文件跳过
    std::fs::write(tmp.path().join("sessions").join("other.json"), "not stats").unwrap();
    let dir = tmp.path().join("sessions");
    let got = context_mode_stats_from_dir(&dir).expect("有可解析文件");
    assert_eq!(got.sessions, 2);
    assert_eq!(got.total_calls, 12);
    assert_eq!(got.kept_out, 310);
    assert_eq!(got.total_processed, 500);
    assert_eq!(got.tokens_saved, 78);
    assert!((got.dollars_saved - 0.6).abs() < 1e-9);
    assert_eq!(got.tokens_saved_lifetime, 2000, "lifetime 取最大快照");
    assert!((got.dollars_saved_lifetime - 9.0).abs() < 1e-9);

    let empty = tempfile::tempdir().unwrap();
    assert!(context_mode_stats_from_dir(empty.path()).is_none(), "目录不存在 → None");
}

#[test]
fn context_mode_sessions_lists_ratio_per_file() {
    let tmp = tempfile::tempdir().unwrap();
    ctx_stats_fixture(tmp.path(), "stats-b.json", json!({
        "total_calls": 4, "kept_out": 250, "total_processed": 1000, "tokens_saved": 63, "dollars_saved_session": 0.3,
        "tokens_saved_lifetime": 1, "dollars_saved_lifetime": 0.0
    }));
    ctx_stats_fixture(tmp.path(), "pid-42.json", json!({"total_calls": 1})); // 非 stats- 前缀跳过
    let dir = tmp.path().join("sessions");
    let got = context_mode_sessions_from_dir(&dir);
    assert_eq!(got.len(), 1);
    assert_eq!(got[0].session_id, "b");
    assert!((got[0].reduction_pct - 25.0).abs() < 1e-9);
    assert_eq!(got[0].tokens_saved, 63);

    let empty = tempfile::tempdir().unwrap();
    assert!(context_mode_sessions_from_dir(empty.path()).is_empty());
}

// ─── 补测：纯函数 / 文件读写 helper / ledger 内部件 ─────────────────

#[test]
fn install_script_matrix_matches_official_sources() {
    assert_eq!(install_script("rtk", true), Some("brew install rtk"));
    assert_eq!(
        install_script("rtk", false),
        Some("curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh")
    );
    assert_eq!(install_script("sqz", true), Some("brew install ojuschugh1/sqz/sqz"));
    assert_eq!(
        install_script("sqz", false),
        Some("curl -fsSL https://raw.githubusercontent.com/ojuschugh1/sqz/main/install.sh | sh")
    );
    assert_eq!(install_script("npm", true), None);
    assert_eq!(install_script("", false), None);
}

#[test]
fn dash_norm_folds_leading_dashes_and_em_dashes() {
    assert_eq!(dash_norm("--transport"), "--transport");
    assert_eq!(dash_norm("-transport"), "--transport");
    assert_eq!(dash_norm("—transport"), "--transport");
    assert_eq!(dash_norm("——transport"), "--transport");
    // 纯分隔符（-- / — / —-）也归一为 --
    assert_eq!(dash_norm("--"), "--");
    assert_eq!(dash_norm("—"), "--");
    assert_eq!(dash_norm("—-"), "--");
    // 非旗标原样
    assert_eq!(dash_norm("stdio"), "stdio");
    assert_eq!(dash_norm("proxy"), "proxy");
    // 中间连字符不动
    assert_eq!(dash_norm("a—b"), "a—b");
}

#[test]
fn kind_classifies_plain_wrapped_and_self_server() {
    let s = |a: &[&str]| a.iter().map(|x| x.to_string()).collect::<Vec<_>>();
    // Plain：非 sqz-mcp 命令
    assert!(matches!(kind("node", &s(&["srv.js"])), Kind::Plain));
    // SelfServer：sqz-mcp --transport stdio（含 em dash 归一）
    assert!(matches!(kind("sqz-mcp", &s(&["—transport", "stdio"])), Kind::SelfServer));
    // Wrapped：已知旗标 + -- 分隔
    assert!(matches!(
        kind("sqz-mcp", &s(&["proxy", "--no-desc", "--", "mise", "exec"])),
        Kind::Wrapped
    ));
    // sqz-mcp 未知子命令 → Plain
    assert!(matches!(kind("sqz-mcp", &s(&["worker"])), Kind::Plain));
    // 命令名含 sqz-mcp 但路径不同（/x/sqz-mcp）也算 sqz-mcp
    assert!(matches!(kind("/usr/bin/sqz-mcp", &s(&["--transport", "stdio"])), Kind::SelfServer));
}

#[test]
fn unwrap_and_next_cmd_round_trip() {
    let s = |a: &[&str]| a.iter().map(|x| x.to_string()).collect::<Vec<_>>();
    let args = s(&["proxy", "--", "node", "srv.js", "x"]);
    assert_eq!(
        unwrap(&args),
        Some(("node".to_string(), s(&["srv.js", "x"])))
    );
    // unwrap：-- 后无上游 → None（split_first 缺上游）；仅一个非分隔参数 → 该参数即上游（args 空）
    assert_eq!(unwrap(&s(&["proxy", "--"])), None);
    assert_eq!(unwrap(&s(&["proxy", "x"])), Some(("x".to_string(), Vec::<String>::new())));
    // next_cmd：Plain+on → wrap；Wrapped+off → unwrap；其余 None
    assert_eq!(
        next_cmd("node", &s(&["x"]), true),
        Some(("sqz-mcp".to_string(), s(&["proxy", "--", "node", "x"])))
    );
    assert_eq!(
        next_cmd("sqz-mcp", &args, false),
        Some(("node".to_string(), s(&["srv.js", "x"])))
    );
    assert_eq!(next_cmd("node", &s(&["x"]), false), None);
    assert_eq!(next_cmd("sqz-mcp", &args, true), None);
}

#[test]
fn free_name_skips_taken_names_and_falls_back_to_numbered() {
    assert_eq!(free_name(|_| false), "sqz");
    assert_eq!(free_name(|n| n == "sqz"), "sqz-mcp");
    assert_eq!(
        free_name(|n| n == "sqz" || n == "sqz-mcp"),
        "sqz-mcp-self"
    );
    // 三个默认名都被占（但编号候选可用）→ sqz-mcp-self-2（有限判定，不构造恒真闭包）
    assert_eq!(
        free_name(|n| n == "sqz" || n == "sqz-mcp" || n == "sqz-mcp-self"),
        "sqz-mcp-self-2"
    );
}

#[test]
fn ledger_undo_only_restores_matching_content() {
    let mut ledger = SqzLedger::default();
    ledger.before.insert(
        "claude:a".to_string(),
        Some(("node".to_string(), vec!["srv.js".to_string()])),
    );
    ledger.after.insert(
        "claude:a".to_string(),
        (
            "sqz-mcp".to_string(),
            vec!["proxy".to_string(), "--".to_string(), "node".to_string(), "srv.js".to_string()],
        ),
    );
    // 当前内容 == 写后 → 还原写前
    assert_eq!(
        ledger_undo(
            "claude:a",
            "sqz-mcp",
            &["proxy".to_string(), "--".to_string(), "node".to_string(), "srv.js".to_string()],
            &ledger
        ),
        Some(("node".to_string(), vec!["srv.js".to_string()]))
    );
    // 当前内容被用户改过 → None
    assert_eq!(ledger_undo("claude:a", "sqz-mcp", &["other".to_string()], &ledger), None);
    // 无记录 → None
    assert_eq!(ledger_undo("claude:zz", "sqz-mcp", &[], &ledger), None);
    // before=None（新增条目）→ flatten 后 None
    ledger.before.insert("claude:sqz".to_string(), None);
    ledger
        .after
        .insert("claude:sqz".to_string(), ("sqz-mcp".to_string(), vec!["--transport".to_string(), "stdio".to_string()]));
    assert_eq!(
        ledger_undo("claude:sqz", "sqz-mcp", &["--transport".to_string(), "stdio".to_string()], &ledger),
        None
    );
}

#[test]
fn inserted_removal_plan_filters_prefix_and_inserted_only() {
    let mut ledger = SqzLedger::default();
    // 插入（before=None）+ codex 前缀
    ledger.before.insert("codex:sqz".to_string(), None);
    ledger
        .after
        .insert("codex:sqz".to_string(), ("sqz-mcp".to_string(), vec!["--transport".to_string(), "stdio".to_string()]));
    // 插入 + claude 前缀（项目内）
    ledger.before.insert("claude:/p:sqz".to_string(), None);
    ledger
        .after
        .insert("claude:/p:sqz".to_string(), ("sqz-mcp".to_string(), vec![]));
    // 包装条目（before=Some）不算插入
    ledger.before.insert(
        "codex:up".to_string(),
        Some(("x".to_string(), vec![])),
    );
    let plan = inserted_removal_plan(&ledger, "codex:");
    assert_eq!(plan.len(), 1);
    assert_eq!(plan[0].0.as_deref(), Some("sqz"));
    assert_eq!(plan[0].1 .0, "sqz-mcp");
    let plan_claude = inserted_removal_plan(&ledger, "claude:");
    assert_eq!(plan_claude.len(), 1);
    assert_eq!(plan_claude[0].0.as_deref(), Some("sqz"));
}

#[test]
fn json_and_toml_stdio_edge_cases() {
    // url 键 → None（HTTP/SSE 不碰）
    assert_eq!(
        json_stdio(&json!({"url": "http://x", "command": "n"})),
        None
    );
    // type 非 stdio → None
    assert_eq!(
        json_stdio(&json!({"type": "http", "command": "n"})),
        None
    );
    // args 非字符串数组 → None
    assert_eq!(json_stdio(&json!({"command": "n", "args": [1]})), None);
    // 无 args → 空数组
    assert_eq!(
        json_stdio(&json!({"command": "n"})),
        Some(("n".to_string(), Vec::<String>::new()))
    );
    // 缺 command → None
    assert_eq!(json_stdio(&json!({"args": []})), None);
    // 非 object → None
    assert_eq!(json_stdio(&json!("str")), None);

    let t: toml::Table = toml::from_str(
        "[a]\ncommand = \"x\"\nargs = [\"y\"]\n[b]\nurl = \"http://z\"\n[c]\ncommand = \"n\"\n",
    )
    .unwrap();
    assert_eq!(
        toml_stdio(&t["a"]),
        Some(("x".to_string(), vec!["y".to_string()]))
    );
    assert_eq!(toml_stdio(&t["b"]), None);
    assert_eq!(
        toml_stdio(&t["c"]),
        Some(("n".to_string(), Vec::<String>::new()))
    );
    // json_is / toml_is 走 kind 判定
    assert!(json_is(&json!({"command": "sqz-mcp", "args": ["--transport", "stdio"]}), Kind::SelfServer));
    assert!(!json_is(&json!({"command": "sqz-mcp", "args": ["--transport", "stdio"]}), Kind::Plain));
    assert!(toml_is(&t["c"], Kind::Plain));
}

#[test]
fn read_helpers_handle_missing_empty_and_invalid() {
    let tmp = tempfile::tempdir().unwrap();
    let p = |n: &str| tmp.path().join(n);
    // read_original：缺 → None；有 → Some
    assert_eq!(read_original(&p("nope")).unwrap(), None);
    std::fs::write(p("a"), "content").unwrap();
    assert_eq!(read_original(&p("a")).unwrap().as_deref(), Some("content"));
    // read_opt：空串 / 纯空白 → None
    std::fs::write(p("empty"), "  \n").unwrap();
    assert_eq!(read_opt(&p("empty")).unwrap(), None);
    assert_eq!(read_opt(&p("nope")).unwrap(), None);
    // read_json_file：缺 → {}；非法 → Err
    assert_eq!(read_json_file(&p("nope")).unwrap(), json!({}));
    std::fs::write(p("bad.json"), "{nope").unwrap();
    assert!(read_json_file(&p("bad.json")).is_err());
    // read_toml_file：缺 → 空 table；非法 → Err
    assert_eq!(read_toml_file(&p("nope")).unwrap().len(), 0);
    std::fs::write(p("bad.toml"), "[unclosed").unwrap();
    assert!(read_toml_file(&p("bad.toml")).is_err());
}

#[cfg(unix)]
#[test]
fn write_keep_mode_preserves_permissions() {
    use std::os::unix::fs::PermissionsExt;
    let tmp = tempfile::tempdir().unwrap();
    let p = tmp.path().join("f");
    std::fs::write(&p, "old").unwrap();
    std::fs::set_permissions(&p, std::fs::Permissions::from_mode(0o600)).unwrap();
    write_keep_mode(&p, "new").unwrap();
    assert_eq!(std::fs::read_to_string(&p).unwrap(), "new");
    let mode = std::fs::metadata(&p).unwrap().permissions().mode() & 0o777;
    assert_eq!(mode, 0o600, "原子写必须保留原权限位");
}

#[test]
fn remove_if_exists_is_idempotent() {
    let tmp = tempfile::tempdir().unwrap();
    let p = tmp.path().join("gone");
    assert!(remove_if_exists(&p).is_ok(), "不存在的文件删除 = Ok");
    std::fs::write(&p, "x").unwrap();
    assert!(remove_if_exists(&p).is_ok());
    assert!(!p.exists());
}

#[test]
fn write_transaction_reports_rollback_failure() {
    let tmp = tempfile::tempdir().unwrap();
    let f2 = tmp.path().join("f2");
    // 第一步写成功、第二步写失败、且对已完成项的回滚也失败 → 错误含 rollback failed
    let f1 = tmp.path().join("f1");
    let result = write_transaction(
        vec![
            (f1, "a".to_string(), None),
            (f2.clone(), "b".to_string(), None),
        ],
        |path, content| {
            if path == f2 {
                return Err("primary failure".to_string());
            }
            std::fs::write(path, content).map_err(|e| e.to_string())
        },
        |_path| Err("rollback failure".to_string()),
    );
    let err = result.unwrap_err();
    assert!(err.contains("primary failure"), "{err}");
    assert!(err.contains("rollback failed for"), "{err}");
    assert!(err.contains("rollback failure"), "{err}");
}

#[tokio::test]
async fn version_returns_none_for_missing_binary() {
    assert_eq!(
        version("aidog-definitely-not-installed-cmd").await,
        None
    );
}

#[tokio::test]
async fn status_reports_off_by_default_in_isolated_home() {
    let g = aidog_db::test_support::HomeGuard::new();
    let db = aidog_db::test_support::test_db().await;
    let s = status(&db).await.unwrap();
    assert!(!s.rtk_claude, "无钩子 → rtk_claude=false");
    assert!(!s.sqz_enabled, "有缺项 → sqz 未全启用");
    assert!(
        s.sqz_missing
            .iter()
            .all(|m| m.starts_with("hook:") || m.starts_with("wrap:") || m == "self:claude" || m == "self:codex" || m == "codex:unavailable"),
        "缺项键照 sqz_missing idiom: {:?}",
        s.sqz_missing
    );
    // rtk / sqz 未装 → 版本 None（spawn 失败降级，不 panic）
    assert_eq!(s.rtk_version, None);
    assert_eq!(s.sqz_version, None);
    assert_eq!(s.sqz_mcp_version, None);
    let _ = g;
}

#[tokio::test]
async fn claude_cfg_store_and_load_round_trip_via_db() {
    let g = aidog_db::test_support::HomeGuard::new();
    let db = aidog_db::test_support::test_db().await;
    // DB 空 → 回落内置 oss 预设（非空 object）
    let fallback = load_claude_cfg(&db).await;
    assert!(fallback.as_object().is_some_and(|o| !o.is_empty()));
    // 存 → 读回一致
    let cfg = json!({"hooks": {}, "model": "test"});
    store_claude_cfg(&db, cfg.clone()).await.unwrap();
    let got = load_claude_cfg(&db).await;
    assert_eq!(got, cfg);
    let _ = g;
}

#[tokio::test]
async fn rtk_record_and_sqz_ledgers_round_trip() {
    let db = aidog_db::test_support::test_db().await;
    assert_eq!(load_record(&db).await, RtkCodexRecord::default());
    let mut rec = RtkCodexRecord::default();
    rec.insert(
        "AGENTS.md".to_string(),
        FileRec {
            before: Some("user\n".to_string()),
            after: Some("user\n@rtk\n".to_string()),
        },
    );
    store_record(&db, &rec).await.unwrap();
    assert_eq!(load_record(&db).await, rec);

    let (l0, h0) = load_sqz_ledger(&db).await;
    assert!(l0.is_empty() && h0.preexisting.is_empty());
    let mut ledger = SqzLedger::default();
    ledger.before.insert("codex:sqz".to_string(), None);
    ledger.after.insert(
        "codex:sqz".to_string(),
        ("sqz-mcp".to_string(), vec!["--transport".to_string(), "stdio".to_string()]),
    );
    let hooks = SqzHookLedger {
        preexisting: vec![("PreCompact".to_string(), "sqz hook precompact".to_string())],
    };
    store_sqz_ledger(&db, &ledger, &hooks).await.unwrap();
    let (l1, h1) = load_sqz_ledger(&db).await;
    assert_eq!(l1, ledger);
    assert_eq!(h1, hooks);
    // rtk_codex 键与 sqz_ledger 键互不覆盖（同 setting key 分键存储）
    assert_eq!(load_record(&db).await, rec);
}

/// hooks.json 开启前已有 rtk 钩子（用户自装）→ 关闭时保留现状不删。
#[test]
fn rtk_codex_disable_keeps_hooks_when_user_had_rtk_hook_before() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    // 用户开启前 hooks.json 就带 rtk 钩子（compact 写入 → 与 fake_rtk_init 的
    // pretty 写后内容不同 → record_changes 会记下 hooks.json）
    let mut before_hooks = json!({});
    add_hook(&mut before_hooks, "PreToolUse", Some("Bash"), RTK_CODEX_CMD).unwrap();
    std::fs::write(codex.join("hooks.json"), serde_json::to_string(&before_hooks).unwrap()).unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));
    // 用户事后又改了 hooks.json（与记录的写后不一致 → 走 hooks.json 分支）
    let mut cur: Value =
        serde_json::from_str(&std::fs::read_to_string(codex.join("hooks.json")).unwrap()).unwrap();
    add_hook(&mut cur, "Stop", None, "user-stop").unwrap();
    std::fs::write(
        codex.join("hooks.json"),
        serde_json::to_string_pretty(&cur).unwrap(),
    )
    .unwrap();

    rtk_codex_disable(&codex, &rec).unwrap();
    let after: Value =
        serde_json::from_str(&std::fs::read_to_string(codex.join("hooks.json")).unwrap()).unwrap();
    assert!(
        has_hook(&after, "PreToolUse", RTK_CODEX_CMD),
        "开启前已有 rtk 钩子 → 保留"
    );
    assert!(has_hook(&after, "Stop", "user-stop"), "用户钩子保留");
}

/// AGENTS.md 的 @RTK.md 引用行在开启前已存在（用户自写）→ 关闭时保留该行。
#[test]
fn rtk_codex_disable_keeps_agents_line_user_had_before() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    let line = format!("@{}", codex.join("RTK.md").display());
    std::fs::write(codex.join("AGENTS.md"), format!("mine\n{line}\n")).unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));
    // 用户改了 AGENTS.md（加一行）→ 与写后不一致 → 走分支；但 line 在 before 里已有 → 保留
    let agents = std::fs::read_to_string(codex.join("AGENTS.md")).unwrap();
    std::fs::write(codex.join("AGENTS.md"), format!("{agents}extra\n")).unwrap();

    rtk_codex_disable(&codex, &rec).unwrap();
    let after = std::fs::read_to_string(codex.join("AGENTS.md")).unwrap();
    assert!(after.lines().any(|l| l == line), "用户原有引用行保留: {after}");
}

/// RTK.md 用户在中插内容（前后都有）→ rtk 段按段边界精确删除，两侧内容保留。
#[test]
fn rtk_codex_disable_removes_middle_inserted_rtk_block() {
    let tmp = tempfile::tempdir().unwrap();
    let codex = paths_in(tmp.path()).codex;
    std::fs::write(codex.join("AGENTS.md"), "user agents line\n").unwrap();

    let mut rec = RtkCodexRecord::default();
    let before = snapshot(&codex);
    fake_rtk_init(&codex);
    record_changes(&mut rec, before, snapshot(&codex));

    let rtk = std::fs::read_to_string(codex.join("RTK.md")).unwrap();
    std::fs::write(codex.join("RTK.md"), format!("head note\n{rtk}tail note\n")).unwrap();

    rtk_codex_disable(&codex, &rec).unwrap();
    assert_eq!(
        std::fs::read_to_string(codex.join("RTK.md")).unwrap(),
        "head note\ntail note\n"
    );
}

// ─── 批次 5 补测：命令体（经测试态 AppCtx；rtk/sqz 未装走守卫与降级分支）──────

mod batch5_ctx_commands {
    use super::*;
    use crate::test_app_ctx::{ctx_tests_lock, test_db};

    /// ctx 命令体测试三件套：串行锁 + 内存 DB + 隔离 HOME。
    async fn ctx_env() -> (tokio::sync::MutexGuard<'static, ()>, Db, aidog_db::test_support::HomeGuard) {
        let lock = ctx_tests_lock().await;
        let db = test_db().await;
        let g = aidog_db::test_support::HomeGuard::new();
        (lock, db.clone(), g)
    }

    #[tokio::test]
    async fn status_and_stats_commands_round_trip_via_ctx() {
        let (_lock, _db, _g) = ctx_env().await;
        // status：rtk/sqz 未装 → 版本 None、双侧 off
        let st = context_compress_status().await.unwrap();
        assert!(!st.rtk_claude);
        assert!(!st.sqz_enabled);
        assert_eq!(st.rtk_version, None);
        // stats：rtk / sqz 均未装 → 全空统计但命令成功；缓存写入 ctx DB
        let stats = context_compress_stats().await.unwrap();
        assert!(stats.rtk.is_none());
        assert!(stats.sqz.is_none());
        assert!(stats.rtk_daily.is_empty());
        assert!(stats.sqz_daily.is_empty());
        assert!(stats.context_mode.is_none(), "fakehome 无 context-mode 会话目录");
        // cached：stats 刚跑完应有缓存
        let cached = context_compress_stats_cached().await.unwrap();
        assert!(cached.is_some(), "stats 拉取后应留缓存");
        assert!(cached.unwrap().fetched_at > 0);
        // 会话徽标：目录不存在 → 空数组
        assert!(context_mode_sessions().await.unwrap().is_empty());
    }

    #[tokio::test]
    async fn rtk_set_guard_and_disable_path_via_ctx() {
        let (_lock, _db, _g) = ctx_env().await;
        // rtk 未装 → 开启被守卫挡下
        let err = context_compress_rtk_set(true).await.unwrap_err();
        assert!(err.contains("rtk is not installed"), "{err}");
        // 关闭：双侧卸载在空配置上是 no-op 成功
        let result = context_compress_rtk_set(false).await.unwrap();
        assert!(result.claude_error.is_none());
        assert!(result.codex_error.is_none());
        assert!(!result.status.rtk_claude);
    }

    #[tokio::test]
    async fn sqz_set_guard_and_disable_path_via_ctx() {
        let (_lock, _db, _g) = ctx_env().await;
        // sqz / sqz-mcp 未装 → 开启被守卫挡下
        let err = context_compress_sqz_set(true).await.unwrap_err();
        assert!(err.contains("not installed"), "{err}");
        // 关闭：空配置 ledger 路径走通（无改动、无残留报告）
        let st = context_compress_sqz_set(false).await.unwrap();
        assert!(!st.sqz_enabled);
        assert!(
            st.sqz_missing
                .iter()
                .all(|m| !m.starts_with("stale-wrap:")),
            "空配置不应报 wrap 残留: {:?}",
            st.sqz_missing
        );
    }
}

// ── T0c：按客户端状态 / 开关 ──

#[test]
fn sqz_client_flags_split_missing_by_side() {
    let s = |v: &[&str]| v.iter().map(|x| x.to_string()).collect::<Vec<_>>();
    assert_eq!(sqz_client_flags(&[]), (true, true));
    assert_eq!(sqz_client_flags(&s(&["hook:PreToolUse"])), (false, true));
    assert_eq!(sqz_client_flags(&s(&["wrap:claude:mcpServers/x", "self:claude"])), (false, true));
    assert_eq!(sqz_client_flags(&s(&["wrap:codex:foo"])), (true, false));
    assert_eq!(sqz_client_flags(&s(&["self:codex"])), (true, false));
    assert_eq!(sqz_client_flags(&s(&["codex:unavailable"])), (true, false));
    assert_eq!(sqz_client_flags(&s(&["stale-wrap:codex:foo", "hook:Stop"])), (false, false));
}

#[test]
fn rtk_client_accepts_only_known_clients() {
    assert_eq!(rtk_client("claude_code"), Ok(true));
    assert_eq!(rtk_client("codex"), Ok(false));
    assert!(rtk_client("gemini_cli").is_err());
}

#[test]
fn install_script_knows_context_mode() {
    assert!(install_script("context-mode", true).is_some());
    assert!(install_script("context-mode", false).is_some());
    assert!(install_script("nope", true).is_none());
}
