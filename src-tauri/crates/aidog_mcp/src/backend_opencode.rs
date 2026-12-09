//! OpenCode agent 配置后端：`~/.config/opencode/opencode.json` 的 `mcp`（JSON object）。
//!
//! 条目形状（官方文档 https://opencode.ai/docs/mcp-servers/）：
//! 本地 = `{"type":"local","command":[命令, 参数...],"environment":{..},"enabled":true}`；
//! 远程 = `{"type":"remote","url":..,"headers":{..},"enabled":true}`（HTTP 与 SSE 同一类型，读回统一为 http）。
//! 只认 `~/.config/opencode/`，不处理 `XDG_CONFIG_HOME` 与项目级 `opencode.json`。

use std::path::PathBuf;

use super::McpAgentBackend;
use super::backend_claude::json_object_to_map;
use super::types::{McpConfigRaw, McpTransport};

pub(super) struct OpenCodeBackend;

fn config_path() -> Result<PathBuf, String> {
    let home = dirs::home_dir().ok_or("cannot resolve home directory")?;
    Ok(home.join(".config").join("opencode").join("opencode.json"))
}

fn read_root(path: &PathBuf) -> Result<serde_json::Value, String> {
    if !path.exists() {
        return Ok(serde_json::json!({}));
    }
    let content = std::fs::read_to_string(path).map_err(|e| format!("read opencode.json: {e}"))?;
    if content.trim().is_empty() {
        return Ok(serde_json::json!({}));
    }
    serde_json::from_str(&content).map_err(|e| format!("parse opencode.json: {e}"))
}

pub(super) fn parse_opencode_entry(v: &serde_json::Value) -> Option<McpConfigRaw> {
    let obj = v.as_object()?;
    let remote = obj.get("type").and_then(|t| t.as_str()) == Some("remote");
    if remote {
        return Some(McpConfigRaw {
            transport: McpTransport::Http,
            command: String::new(),
            args: vec![],
            env: Default::default(),
            url: obj.get("url").and_then(|x| x.as_str()).unwrap_or("").to_string(),
            headers: json_object_to_map(obj.get("headers")),
        });
    }
    let mut parts: Vec<String> = obj
        .get("command")
        .and_then(|a| a.as_array())
        .map(|arr| arr.iter().filter_map(|x| x.as_str().map(String::from)).collect())
        .unwrap_or_default();
    let command = if parts.is_empty() { String::new() } else { parts.remove(0) };
    Some(McpConfigRaw {
        transport: McpTransport::Stdio,
        command,
        args: parts,
        env: json_object_to_map(obj.get("environment")),
        url: String::new(),
        headers: Default::default(),
    })
}

pub(super) fn build_opencode_entry(cfg: &McpConfigRaw) -> serde_json::Value {
    let mut obj = serde_json::Map::new();
    match cfg.transport {
        McpTransport::Stdio => {
            obj.insert("type".into(), "local".into());
            let mut cmd = vec![cfg.command.clone()];
            cmd.extend(cfg.args.iter().cloned());
            obj.insert("command".into(), serde_json::json!(cmd));
            if !cfg.env.is_empty() {
                obj.insert("environment".into(), serde_json::json!(cfg.env));
            }
        }
        McpTransport::Http | McpTransport::Sse => {
            obj.insert("type".into(), "remote".into());
            obj.insert("url".into(), cfg.url.clone().into());
            if !cfg.headers.is_empty() {
                obj.insert("headers".into(), serde_json::json!(cfg.headers));
            }
        }
    }
    obj.insert("enabled".into(), true.into());
    serde_json::Value::Object(obj)
}

impl McpAgentBackend for OpenCodeBackend {
    fn read_raw(&self, name: &str) -> Result<Option<String>, String> {
        let root = read_root(&config_path()?)?;
        Ok(root.get("mcp").and_then(|v| v.get(name)).map(serde_json::Value::to_string))
    }

    fn read_all(&self) -> Result<Vec<(String, McpConfigRaw)>, String> {
        let root = read_root(&config_path()?)?;
        let mut out = vec![];
        if let Some(servers) = root.get("mcp").and_then(|v| v.as_object()) {
            for (name, val) in servers {
                if let Some(cfg) = parse_opencode_entry(val) {
                    out.push((name.clone(), cfg));
                }
            }
        }
        Ok(out)
    }

    fn write(&self, name: &str, cfg: &McpConfigRaw) -> Result<(), String> {
        let path = config_path()?;
        crate::cfgwrite::update_json(&path, |root| {
            let servers = root
                .as_object_mut()
                .ok_or("opencode.json root is not an object")?
                .entry("mcp".to_string())
                .or_insert_with(|| serde_json::json!({}));
            servers
                .as_object_mut()
                .ok_or("mcp is not an object")?
                .insert(name.to_string(), build_opencode_entry(cfg));
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }

    fn remove(&self, name: &str) -> Result<(), String> {
        let path = config_path()?;
        if !path.exists() {
            return Ok(());
        }
        crate::cfgwrite::update_json(&path, |root| {
            if let Some(servers) = root.get_mut("mcp").and_then(|v| v.as_object_mut()) {
                servers.remove(name);
            }
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }
}

#[cfg(test)]
#[path = "test_backend_opencode.rs"]
mod test_backend_opencode;
