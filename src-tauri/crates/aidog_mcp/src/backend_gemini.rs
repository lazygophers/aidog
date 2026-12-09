//! Gemini CLI agent 配置后端：`~/.gemini/settings.json` 的 `mcpServers`（JSON object）。
//!
//! 条目形状（官方文档 https://google-gemini.github.io/gemini-cli/docs/tools/mcp-server.html）：
//! stdio = `command` / `args` / `env`；streamable HTTP = `httpUrl`（+ `headers`）；SSE = `url`（+ `headers`）。

use std::path::PathBuf;

use super::McpAgentBackend;
use super::backend_claude::json_object_to_map;
use super::types::{McpConfigRaw, McpTransport};

pub(super) struct GeminiBackend;

fn settings_path() -> Result<PathBuf, String> {
    let home = dirs::home_dir().ok_or("cannot resolve home directory")?;
    Ok(home.join(".gemini").join("settings.json"))
}

fn read_root(path: &PathBuf) -> Result<serde_json::Value, String> {
    if !path.exists() {
        return Ok(serde_json::json!({}));
    }
    let content =
        std::fs::read_to_string(path).map_err(|e| format!("read ~/.gemini/settings.json: {e}"))?;
    if content.trim().is_empty() {
        return Ok(serde_json::json!({}));
    }
    serde_json::from_str(&content).map_err(|e| format!("parse ~/.gemini/settings.json: {e}"))
}

pub(super) fn parse_gemini_entry(v: &serde_json::Value) -> Option<McpConfigRaw> {
    let obj = v.as_object()?;
    let s = |k: &str| obj.get(k).and_then(|x| x.as_str()).unwrap_or("").to_string();
    let (transport, url) = if !s("httpUrl").is_empty() {
        (McpTransport::Http, s("httpUrl"))
    } else if !s("url").is_empty() {
        (McpTransport::Sse, s("url"))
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

pub(super) fn build_gemini_entry(cfg: &McpConfigRaw) -> serde_json::Value {
    let mut obj = serde_json::Map::new();
    match cfg.transport {
        McpTransport::Stdio => {
            obj.insert("command".into(), cfg.command.clone().into());
            obj.insert("args".into(), serde_json::json!(cfg.args));
            if !cfg.env.is_empty() {
                obj.insert("env".into(), serde_json::json!(cfg.env));
            }
        }
        McpTransport::Http | McpTransport::Sse => {
            let key = if cfg.transport == McpTransport::Http { "httpUrl" } else { "url" };
            obj.insert(key.into(), cfg.url.clone().into());
            if !cfg.headers.is_empty() {
                obj.insert("headers".into(), serde_json::json!(cfg.headers));
            }
        }
    }
    serde_json::Value::Object(obj)
}

impl McpAgentBackend for GeminiBackend {
    fn read_raw(&self, name: &str) -> Result<Option<String>, String> {
        let root = read_root(&settings_path()?)?;
        Ok(root.get("mcpServers").and_then(|v| v.get(name)).map(serde_json::Value::to_string))
    }

    fn read_all(&self) -> Result<Vec<(String, McpConfigRaw)>, String> {
        let root = read_root(&settings_path()?)?;
        let mut out = vec![];
        if let Some(servers) = root.get("mcpServers").and_then(|v| v.as_object()) {
            for (name, val) in servers {
                if let Some(cfg) = parse_gemini_entry(val) {
                    out.push((name.clone(), cfg));
                }
            }
        }
        Ok(out)
    }

    fn write(&self, name: &str, cfg: &McpConfigRaw) -> Result<(), String> {
        let path = settings_path()?;
        crate::cfgwrite::update_json(&path, |root| {
            let servers = root
                .as_object_mut()
                .ok_or("~/.gemini/settings.json root is not an object")?
                .entry("mcpServers".to_string())
                .or_insert_with(|| serde_json::json!({}));
            servers
                .as_object_mut()
                .ok_or("mcpServers is not an object")?
                .insert(name.to_string(), build_gemini_entry(cfg));
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }

    fn remove(&self, name: &str) -> Result<(), String> {
        let path = settings_path()?;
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
#[path = "test_backend_gemini.rs"]
mod test_backend_gemini;
