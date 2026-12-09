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
fn gemini_entry_http_uses_http_url_and_sse_uses_url() {
    let http = build_gemini_entry(&http_cfg("https://a.example/mcp"));
    assert_eq!(http["httpUrl"], "https://a.example/mcp");
    assert!(http.get("url").is_none());
    let mut sse = http_cfg("https://a.example/sse");
    sse.transport = McpTransport::Sse;
    let e = build_gemini_entry(&sse);
    assert_eq!(e["url"], "https://a.example/sse");
    assert!(e.get("httpUrl").is_none());
    assert_eq!(parse_gemini_entry(&http).unwrap().transport, McpTransport::Http);
    assert_eq!(parse_gemini_entry(&e).unwrap().transport, McpTransport::Sse);
}

#[test]
fn gemini_backend_write_read_remove_keeps_other_keys() {
    let home = HomeGuard::new();
    let path = home.home().join(".gemini").join("settings.json");
    std::fs::create_dir_all(path.parent().unwrap()).unwrap();
    std::fs::write(&path, r#"{"theme":"dark","mcpServers":{"keep":{"command":"x","args":[]}}}"#).unwrap();
    let be = GeminiBackend;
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
    assert_eq!(root["theme"], "dark", "其余键保留");
    be.remove("srv").unwrap();
    assert!(!be.read_all().unwrap().iter().any(|(n, _)| n == "srv"));
    assert!(be.read_all().unwrap().iter().any(|(n, _)| n == "keep"));
}

#[test]
fn gemini_agent_slug_roundtrip() {
    assert_eq!(McpAgent::from_slug("gemini-cli"), Some(McpAgent::GeminiCli));
    assert_eq!(McpAgent::GeminiCli.slug(), "gemini-cli");
}
