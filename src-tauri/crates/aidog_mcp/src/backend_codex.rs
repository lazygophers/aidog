//! Codex agent 配置后端：`~/.codex/config.toml` 的 `[mcp_servers.<name>]`（TOML，stdio + streamable http）。
//!
//! 写路径走统一入口 `cfgwrite::update_toml`（issue #269）：读 → 合并 → 原子写；
//! toml_edit 保留无关段落的格式与注释，解析错误带 path、不覆盖。

use std::collections::BTreeMap;
use std::path::PathBuf;

use super::McpAgentBackend;
use super::types::{McpConfigRaw, McpTransport};

pub(super) struct CodexBackend;

fn codex_config_path() -> Result<PathBuf, String> {
    Ok(aidog_db::codex_home()?.join("config.toml"))
}

fn read_codex_toml(path: &PathBuf) -> Result<toml::Value, String> {
    if !path.exists() {
        return Ok(toml::Value::Table(toml::map::Map::new()));
    }
    let content = std::fs::read_to_string(path).map_err(|e| format!("read config.toml: {e}"))?;
    if content.trim().is_empty() {
        return Ok(toml::Value::Table(toml::map::Map::new()));
    }
    toml::from_str(&content).map_err(|e| format!("parse config.toml: {e}"))
}

fn toml_table_to_map(
    tbl: Option<&toml::map::Map<String, toml::Value>>,
) -> BTreeMap<String, String> {
    tbl.map(|m| {
        m.iter()
            .filter_map(|(k, v)| v.as_str().map(|s| (k.clone(), s.to_string())))
            .collect()
    })
    .unwrap_or_default()
}

/// 解析 codex `[mcp_servers.<name>]` 段 → McpConfigRaw（带 `url` = http，否则 stdio）。
fn parse_codex_entry(v: &toml::Value) -> Option<McpConfigRaw> {
    let tbl = v.as_table()?;
    if let Some(url) = tbl.get("url").and_then(|u| u.as_str()) {
        return Some(McpConfigRaw {
            transport: McpTransport::Http,
            command: String::new(),
            args: vec![],
            env: BTreeMap::new(),
            url: url.to_string(),
            headers: toml_table_to_map(tbl.get("http_headers").and_then(|e| e.as_table())),
        });
    }
    let command = tbl
        .get("command")
        .and_then(|c| c.as_str())
        .unwrap_or("")
        .to_string();
    let args = tbl
        .get("args")
        .and_then(|a| a.as_array())
        .map(|arr| {
            arr.iter()
                .filter_map(|x| x.as_str().map(String::from))
                .collect()
        })
        .unwrap_or_default();
    let env = toml_table_to_map(tbl.get("env").and_then(|e| e.as_table()));
    Some(McpConfigRaw {
        transport: McpTransport::Stdio,
        command,
        args,
        env,
        url: String::new(),
        headers: BTreeMap::new(),
    })
}

fn build_codex_entry(cfg: &McpConfigRaw) -> toml_edit::Table {
    let mut tbl = toml_edit::Table::new();
    if cfg.transport == McpTransport::Http {
        tbl.insert("url", toml_edit::value(cfg.url.clone()));
        for (k, v) in &cfg.headers {
            tbl["http_headers"][k.as_str()] = toml_edit::value(v.clone());
        }
        return tbl;
    }
    tbl.insert("command", toml_edit::value(cfg.command.clone()));
    let mut arr = toml_edit::Array::new();
    for a in &cfg.args {
        arr.push(a.as_str());
    }
    tbl.insert("args", toml_edit::Item::Value(toml_edit::Value::Array(arr)));
    for (k, v) in &cfg.env {
        tbl["env"][k.as_str()] = toml_edit::value(v.clone());
    }
    tbl
}

impl McpAgentBackend for CodexBackend {
    fn read_raw(&self, name: &str) -> Result<Option<String>, String> {
        let path = codex_config_path()?;
        if !path.exists() {
            return Ok(None);
        }
        let root = read_codex_toml(&path)?;
        Ok(root
            .get("mcp_servers")
            .and_then(|v| v.get(name))
            .map(|v| v.to_string()))
    }

    fn read_all(&self) -> Result<Vec<(String, McpConfigRaw)>, String> {
        let path = codex_config_path()?;
        if !path.exists() {
            return Ok(vec![]);
        }
        let root = read_codex_toml(&path)?;
        let mut out = vec![];
        if let Some(servers) = root.get("mcp_servers").and_then(|v| v.as_table()) {
            for (name, val) in servers {
                if let Some(cfg) = parse_codex_entry(val) {
                    out.push((name.clone(), cfg));
                }
            }
        }
        Ok(out)
    }

    fn write(&self, name: &str, cfg: &McpConfigRaw) -> Result<(), String> {
        // codex 不支持 sse；调用方应已过滤，这里再保底跳过。
        if cfg.transport == McpTransport::Sse {
            return Ok(());
        }
        let path = codex_config_path()?;
        crate::cfgwrite::update_toml(&path, |doc| {
            let servers = doc["mcp_servers"]
                .or_insert(toml_edit::table())
                .as_table_mut()
                .ok_or("mcp_servers is not a table")?;
            servers.insert(name, toml_edit::Item::Table(build_codex_entry(cfg)));
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }

    fn remove(&self, name: &str) -> Result<(), String> {
        let path = codex_config_path()?;
        if !path.exists() {
            return Ok(());
        }
        crate::cfgwrite::update_toml(&path, |doc| {
            if let Some(servers) = doc.get_mut("mcp_servers").and_then(|i| i.as_table_mut()) {
                servers.remove(name);
            }
            Ok(())
        })
        .map(|_| ())
        .map_err(|e| e.to_string())
    }
}

#[cfg(test)]
#[path = "test_backend_codex.rs"]
mod test_backend_codex;
