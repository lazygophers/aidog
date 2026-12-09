use super::*;
use crate::McpAgent;
use aidog_db::test_support::HomeGuard;
use std::collections::BTreeMap;

#[test]
fn opencode_entry_local_merges_command_and_args() {
    let cfg = McpConfigRaw {
        transport: McpTransport::Stdio,
        command: "npx".into(),
        args: vec!["-y".into(), "pkg".into()],
        env: BTreeMap::from([("K".to_string(), "v".to_string())]),
        url: String::new(),
        headers: BTreeMap::new(),
    };
    let e = build_opencode_entry(&cfg);
    assert_eq!(e["type"], "local");
    assert_eq!(e["command"], serde_json::json!(["npx", "-y", "pkg"]));
    assert_eq!(e["environment"]["K"], "v");
    let back = parse_opencode_entry(&e).unwrap();
    assert_eq!(back.command, "npx");
    assert_eq!(back.args, ["-y", "pkg"]);
    assert_eq!(back.env["K"], "v");
}

#[test]
fn opencode_remote_reads_back_as_http_for_both_transports() {
    for t in [McpTransport::Http, McpTransport::Sse] {
        let cfg = McpConfigRaw {
            transport: t,
            command: String::new(),
            args: vec![],
            env: BTreeMap::new(),
            url: "https://a.example/mcp".into(),
            headers: BTreeMap::from([("X".to_string(), "1".to_string())]),
        };
        let e = build_opencode_entry(&cfg);
        assert_eq!(e["type"], "remote");
        let back = parse_opencode_entry(&e).unwrap();
        assert_eq!(back.transport, McpTransport::Http);
        assert_eq!(back.url, "https://a.example/mcp");
        assert_eq!(back.headers["X"], "1");
    }
}

#[test]
fn opencode_backend_write_remove_under_isolated_home() {
    let home = HomeGuard::new();
    let be = OpenCodeBackend;
    let cfg = McpConfigRaw {
        transport: McpTransport::Stdio,
        command: "uvx".into(),
        args: vec!["srv".into()],
        env: BTreeMap::new(),
        url: String::new(),
        headers: BTreeMap::new(),
    };
    be.write("srv", &cfg).unwrap();
    let path = home.home().join(".config").join("opencode").join("opencode.json");
    assert!(path.exists());
    assert_eq!(be.read_all().unwrap().len(), 1);
    be.remove("srv").unwrap();
    assert!(be.read_all().unwrap().is_empty());
}

#[test]
fn opencode_agent_slug_roundtrip() {
    assert_eq!(McpAgent::from_slug("opencode"), Some(McpAgent::OpenCode));
}
