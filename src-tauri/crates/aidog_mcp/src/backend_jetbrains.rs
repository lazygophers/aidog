//! JetBrains AI Assistant agent 配置后端：`~/.jetbrains/mcp/mcp.json` 的 `mcpServers`（JSON object）。
//!
//! 条目形状（官方文档 https://www.jetbrains.com/help/ai-assistant/mcp.html）：
//! stdio = `command` / `args` / `env`；streamable HTTP 与 legacy SSE 都只写 `url`（无 type 字段），
//! 读回归一为 Http（same_cfg 对 http/sse 互认，不产生假漂移）。

use std::path::PathBuf;

use super::McpAgentBackend;
use super::backend_claude::json_object_to_map;
use super::types::{McpConfigRaw, McpTransport};

pub(super) struct JetbrainsBackend;

fn mcp_json_path() -> Result<PathBuf, String> {
    let home = dirs::home_dir().ok_or("cannot resolve home directory")?;
    Ok(home.join(".jetbrains").join("mcp").join("mcp.json"))
}

fn read_root(path: &PathBuf) -> Result<serde_json::Value, String> {
    if !path.exists() {
        return Ok(serde_json::json!({}));
    }
    let content =
        std::fs::read_to_string(path).map_err(|e| format!("read ~/.jetbrains/mcp/mcp.json: {e}"))?;
    if content.trim().is_empty() {
        return Ok(serde_json::json!({}));
    }
    serde_json::from_str(&content).map_err(|e| format!("parse ~/.jetbrains/mcp/mcp.json: {e}"))
}

pub(super) fn parse_jetbrains_entry(v: &serde_json::Value) -> Option<McpConfigRaw> {
    let obj = v.as_object()?;
    let s = |k: &str| obj.get(k).and_then(|x| x.as_str()).unwrap_or("").to_string();
    // 文件里 http 与 sse 都只有 `url`；带 type 字段时按它分，否则归 http（官方 streamable 默认）。
    let (transport, url) = if !s("url").is_empty() {
        match obj.get("type").and_then(|t| t.as_str()) {
            Some("sse") => (McpTransport::Sse, s("url")),
            _ => (McpTransport::Http, s("url")),
        }
    } else {
        (McpTransport::Stdio, String::new())
    };
    let args = obj
        .get("args")
        .and_then(|a| a.as_array())
        .map(|arr| arr.iter().filter_map(|x| x.as_str().map(String::from)).collect())
        .unwrap_or_default();
    Some(McpConfigRaw {
        transport,
        command: s("command"),
        args,
        env: json_object_to_map(obj.get("env")),
        url,
        headers: json_object_to_map(obj.get("headers")),
    })
}

pub(super) fn build_jetbrains_entry(cfg: &McpConfigRaw) -> serde_json::Value {
    let mut obj = serde_json::Map::new();
    match cfg.transport {
        McpTransport::Stdio => {
            obj.insert("command".into(), cfg.command.clone().into());
            if !cfg.args.is_empty() {
                obj.insert("args".into(), serde_json::Value::Array(
                    cfg.args.iter().map(|a| serde_json::Value::String(a.clone())).collect(),
                ));
            }
            if !cfg.env.is_empty() {
                obj.insert("env".into(), serde_json::Value::Object(
                    cfg.env.iter().map(|(k, v)| (k.clone(), serde_json::Value::String(v.clone()))).collect(),
                ));
            }
        }
        McpTransport::Http | McpTransport::Sse => {
            obj.insert("url".into(), cfg.url.clone().into());
            if !cfg.headers.is_empty() {
                obj.insert("headers".into(), serde_json::Value::Object(
                    cfg.headers.iter().map(|(k, v)| (k.clone(), serde_json::Value::String(v.clone()))).collect(),
                ));
            }
        }
    }
    serde_json::Value::Object(obj)
}

impl McpAgentBackend for JetbrainsBackend {
    fn read_raw(&self, name: &str) -> Result<Option<String>, String> {
        let root = read_root(&mcp_json_path()?)?;
        Ok(root.get("mcpServers").and_then(|v| v.get(name)).map(serde_json::Value::to_string))
    }

    fn read_all(&self) -> Result<Vec<(String, McpConfigRaw)>, String> {
        let root = read_root(&mcp_json_path()?)?;
        let mut out = vec![];
        if let Some(servers) = root.get("mcpServers").and_then(|v| v.as_object()) {
            for (name, val) in servers {
                if let Some(cfg) = parse_jetbrains_entry(val) {
                    out.push((name.clone(), cfg));
                }
            }
        }
        Ok(out)
    }

    fn write(&self, name: &str, cfg: &McpConfigRaw) -> Result<(), String> {
        let path = mcp_json_path()?;
        if let Some(dir) = path.parent() {
            std::fs::create_dir_all(dir).map_err(|e| format!("create {}: {e}", dir.display()))?;
        }
        crate::cfgwrite::update_json(&path, |root| {
            let servers = root
                .as_object_mut()
                .ok_or("~/.jetbrains/mcp/mcp.json root is not an object")?
                .entry("mcpServers".to_string())
                .or_insert_with(|| serde_json::json!({}));
            servers
                .as_object_mut()
                .ok_or("mcpServers is not an object")?
                .insert(name.to_string(), build_jetbrains_entry(cfg));
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }

    fn remove(&self, name: &str) -> Result<(), String> {
        let path = mcp_json_path()?;
        if !path.exists() {
            return Ok(());
        }
        crate::cfgwrite::update_json(&path, |root| {
            if let Some(servers) = root.get_mut("mcpServers").and_then(|v| v.as_object_mut()) {
                servers.remove(name);
            }
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }
}

#[cfg(test)]
#[path = "test_backend_jetbrains.rs"]
mod test_backend_jetbrains;
