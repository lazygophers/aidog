use super::*;
use crate::McpAgent;
use aidog_db::test_support::HomeGuard;
use std::collections::BTreeMap;

fn http_cfg(url: &str) -> McpConfigRaw {
    McpConfigRaw {
        transport: McpTransport::Http,
        command: String::new(),
        args: vec![],
        env: BTreeMap::new(),
        url: url.into(),
        headers: BTreeMap::from([("Authorization".to_string(), "Bearer t".to_string())]),
    }
}

#[test]
fn jetbrains_entry_url_reads_back_as_http() {
    // 官方文件里 http/sse 都只有 url；读回归一 http（same_cfg 互认），带 type:"sse" 时归 sse。
    let e = build_jetbrains_entry(&http_cfg("https://a.example/mcp"));
    assert_eq!(e["url"], "https://a.example/mcp");
    assert!(e.get("httpUrl").is_none());
    assert_eq!(e["headers"]["Authorization"], "Bearer t");
    assert_eq!(parse_jetbrains_entry(&e).unwrap().transport, McpTransport::Http);
    assert_eq!(
        parse_jetbrains_entry(&serde_json::json!({"url": "https://a/sse", "type": "sse"}))
            .unwrap()
            .transport,
        McpTransport::Sse
    );
    // sse 写出与 http 同形（只有 url），读回 http——与 same_cfg 互认口径一致。
    let mut sse = http_cfg("https://a.example/sse");
    sse.transport = McpTransport::Sse;
    let e = build_jetbrains_entry(&sse);
    assert_eq!(e["url"], "https://a.example/sse");
    assert_eq!(parse_jetbrains_entry(&e).unwrap().transport, McpTransport::Http);
}

#[test]
fn jetbrains_backend_write_read_remove_keeps_other_keys() {
    let home = HomeGuard::new();
    let path = home.home().join(".jetbrains").join("mcp").join("mcp.json");
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(&path, r#"{"other":1,"mcpServers":{"keep":{"command":"x","args":[]}}}"#).unwrap();
    let be = JetbrainsBackend;
    let cfg = McpConfigRaw {
        transport: McpTransport::Stdio,
        command: "npx".into(),
        args: vec!["-y".into(), "pkg".into()],
        env: BTreeMap::from([("K".to_string(), "v".to_string())]),
        url: String::new(),
        headers: BTreeMap::new(),
    };
    be.write("srv", &cfg).unwrap();
    let all = be.read_all().unwrap();
    assert!(all.iter().any(|(n, c)| n == "srv" && c.command == "npx" && c.args == ["-y", "pkg"] && c.env["K"] == "v"));
    assert!(all.iter().any(|(n, _)| n == "keep"));
    let root: serde_json::Value = serde_json::from_str(&std::fs::read_to_string(&path).unwrap()).unwrap();
    assert_eq!(root["other"], 1, "其余键保留");
    be.remove("srv").unwrap();
    assert!(!be.read_all().unwrap().iter().any(|(n, _)| n == "srv"));
    assert!(be.read_all().unwrap().iter().any(|(n, _)| n == "keep"));
}

#[test]
fn jetbrains_backend_creates_missing_file_and_dirs() {
    let _home = HomeGuard::new();
    let be = JetbrainsBackend;
    let cfg = McpConfigRaw {
        transport: McpTransport::Stdio,
        command: "cmd".into(),
        args: vec![],
        env: BTreeMap::new(),
        url: String::new(),
        headers: BTreeMap::new(),
    };
    be.write("srv", &cfg).unwrap();
    assert!(be.read_all().unwrap().iter().any(|(n, c)| n == "srv" && c.command == "cmd"));
}

#[test]
fn jetbrains_agent_slug_roundtrip() {
    assert_eq!(McpAgent::from_slug("jetbrains"), Some(McpAgent::Jetbrains));
    assert_eq!(McpAgent::Jetbrains.slug(), "jetbrains");
}
