//! cfgwrite（统一客户端配置写入入口，issue #269）fixture 测试。
//!
//! 覆盖验收：无关键逐字节保留（Claude JSON / Codex TOML 各一 fixture）、
//! 损坏文件带 path 报错不覆盖、原子写不留半截、SHA-256 前后可核、篡改中止。

use std::fs;
use std::path::PathBuf;
use std::time::{SystemTime, UNIX_EPOCH};

use sha2::{Digest, Sha256};

use crate::cfgwrite::{
    commit, sibling, update_json, update_toml, verify_or_restore, ConfigErrorKind, ConfigWriteError,
};

fn tmp_dir(tag: &str) -> PathBuf {
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap()
        .subsec_nanos();
    let d = std::env::temp_dir().join(format!("aidog-cfgwrite-{}-{}-{}", std::process::id(), tag, nanos));
    fs::create_dir_all(&d).unwrap();
    d
}

fn sha256_hex(bytes: &[u8]) -> String {
    let mut h = Sha256::new();
    h.update(bytes);
    let out = h.finalize();
    out.iter().map(|b| format!("{b:02x}")).collect()
}

/// 与 backend_claude write 相同形状的合并闭包：只动 mcpServers.aidog-gw。
fn insert_claude_entry(root: &mut serde_json::Value) -> Result<(), String> {
    let servers = root
        .as_object_mut()
        .ok_or("root is not an object")?
        .entry("mcpServers".to_string())
        .or_insert_with(|| serde_json::json!({}));
    let s = servers.as_object_mut().ok_or("mcpServers is not an object")?;
    let mut obj = serde_json::Map::new();
    obj.insert("type".into(), serde_json::json!("stdio"));
    obj.insert("command".into(), serde_json::json!("aidog"));
    obj.insert("args".into(), serde_json::json!(["mcp"]));
    s.insert("aidog-gw".into(), serde_json::Value::Object(obj));
    Ok(())
}

/// 与 backend_codex write 相同形状的合并闭包：只动 mcp_servers.aidog-gw。
fn insert_codex_entry(doc: &mut toml_edit::DocumentMut) -> Result<(), String> {
    let servers = doc["mcp_servers"]
        .or_insert(toml_edit::table())
        .as_table_mut()
        .ok_or("mcp_servers is not a table")?;
    let mut t = toml_edit::Table::new();
    t.insert("command", toml_edit::value("aidog"));
    let mut arr = toml_edit::Array::new();
    arr.push("mcp");
    t.insert("args", toml_edit::Item::Value(toml_edit::Value::Array(arr)));
    servers.insert("aidog-gw", toml_edit::Item::Table(t));
    Ok(())
}

// ─── R1：插件键按意图更新，用户已改的无关键逐字节保留 ───────────────

#[test]
fn json_fixture_unrelated_keys_byte_preserved() {
    let dir = tmp_dir("json-preserve");
    let path = dir.join("claude.json");
    // Claude fixture：用户自有的顶层键 + 用户自改过的 mcpServers 条目。
    let original = r#"{
  "numStartups": 5,
  "projects": {
    "/home/user/proj": {
      "allowedTools": [
        "Bash"
      ]
    }
  },
  "mcpServers": {
    "user-own": {
      "type": "http",
      "url": "https://example.com/mcp",
      "headers": {
        "X-Key": "user-key"
      }
    }
  },
  "theme": "dark"
}"#;
    fs::write(&path, original).unwrap();

    let report = update_json(&path, insert_claude_entry).unwrap();
    let after = fs::read(&path).unwrap();

    // 全文件逐字节断言：除新增 aidog-gw 外其余原样（preserve_order + pretty 回写）。
    let expected = r#"{
  "numStartups": 5,
  "projects": {
    "/home/user/proj": {
      "allowedTools": [
        "Bash"
      ]
    }
  },
  "mcpServers": {
    "user-own": {
      "type": "http",
      "url": "https://example.com/mcp",
      "headers": {
        "X-Key": "user-key"
      }
    },
    "aidog-gw": {
      "type": "stdio",
      "command": "aidog",
      "args": [
        "mcp"
      ]
    }
  },
  "theme": "dark"
}"#;
    assert_eq!(String::from_utf8(after.clone()).unwrap(), expected);

    // 完整性：写前/写后 SHA-256 可核。
    assert_eq!(report.sha_before.as_deref(), Some(sha256_hex(original.as_bytes()).as_str()));
    assert_eq!(report.sha_after, sha256_hex(&after));
    // 备份：上一版逐字节保留。
    let bak = sibling(&path, ".aidog-bak");
    assert_eq!(fs::read(&bak).unwrap(), original.as_bytes());
    assert_eq!(report.backup.as_deref(), Some(bak.as_path()));

    fs::remove_dir_all(&dir).unwrap();
}

#[test]
fn toml_fixture_unrelated_keys_and_comments_preserved() {
    let dir = tmp_dir("toml-preserve");
    let path = dir.join("config.toml");
    // Codex fixture：用户注释 + 用户自有键 + 用户自改过的 mcp_servers 条目。
    let original = "# user comment\nmodel = \"gpt-5\"\n\n[mcp_servers.user-own]\nurl = \"https://example.com/mcp\"\n\n[mcp_servers.user-own.http_headers]\nX-Key = \"user-key\"\n\n[profile]\ndisabled = false\n";
    fs::write(&path, original).unwrap();

    let report = update_toml(&path, insert_codex_entry).unwrap();
    let after = fs::read(&path).unwrap();
    let after_s = String::from_utf8(after).unwrap();

    // 原有内容（含注释、用户键、用户条目）逐字节保留；新表插入后 [profile] 仍在末尾。
    let user_head = "# user comment\nmodel = \"gpt-5\"\n\n[mcp_servers.user-own]\nurl = \"https://example.com/mcp\"\n\n[mcp_servers.user-own.http_headers]\nX-Key = \"user-key\"\n";
    assert!(
        after_s.contains(user_head),
        "untouched sections changed:\n{after_s}"
    );
    assert!(
        after_s.ends_with("[profile]\ndisabled = false\n"),
        "user trailing section displaced:\n{after_s}"
    );
    assert!(
        after_s.contains("[mcp_servers.aidog-gw]\ncommand = \"aidog\"\nargs = [\"mcp\"]\n"),
        "plugin block mismatch:\n{after_s}"
    );
    assert_eq!(report.sha_before.as_deref(), Some(sha256_hex(original.as_bytes()).as_str()));
    assert_eq!(report.sha_after, sha256_hex(after_s.as_bytes()));

    fs::remove_dir_all(&dir).unwrap();
}

// ─── R2：损坏文件返回带 path 的错误，不覆盖 ─────────────────────────

#[test]
fn corrupt_json_returns_path_error_and_keeps_file() {
    let dir = tmp_dir("json-corrupt");
    let path = dir.join("claude.json");
    let broken = "{ \"mcpServers\": broken";
    fs::write(&path, broken).unwrap();

    let e = update_json(&path, insert_claude_entry).unwrap_err();
    assert_eq!(e.path, path, "error must carry the file path");
    assert!(matches!(e.kind, ConfigErrorKind::Parse(_)));
    // 文件内容未被覆盖。
    assert_eq!(fs::read(&path).unwrap(), broken.as_bytes());

    fs::remove_dir_all(&dir).unwrap();
}

#[test]
fn corrupt_toml_returns_path_error_and_keeps_file() {
    let dir = tmp_dir("toml-corrupt");
    let path = dir.join("config.toml");
    let broken = "[mcp_servers\nbroken =\n";
    fs::write(&path, broken).unwrap();

    let e = update_toml(&path, insert_codex_entry).unwrap_err();
    assert_eq!(e.path, path);
    assert!(matches!(e.kind, ConfigErrorKind::Parse(_)));
    assert_eq!(fs::read(&path).unwrap(), broken.as_bytes());

    fs::remove_dir_all(&dir).unwrap();
}

#[test]
fn merge_error_keeps_file() {
    let dir = tmp_dir("json-merge-err");
    let path = dir.join("claude.json");
    let original = "[1, 2]";
    fs::write(&path, original).unwrap();

    let e = update_json(&path, |_root| Err("root is not an object".to_string())).unwrap_err();
    assert_eq!(e.path, path);
    assert!(matches!(e.kind, ConfigErrorKind::Merge(_)));
    assert_eq!(fs::read(&path).unwrap(), original.as_bytes());

    fs::remove_dir_all(&dir).unwrap();
}

// ─── R3：原子写，中断不留半截配置 ───────────────────────────────────

#[test]
fn stale_tmp_file_leaves_no_partial_config() {
    let dir = tmp_dir("atomic");
    let path = dir.join("claude.json");
    let original = "{\n  \"theme\": \"dark\"\n}";
    fs::write(&path, original).unwrap();
    // 模拟上次进程写一半退出：残留半截临时文件。
    fs::write(sibling(&path, ".aidog-tmp"), "{ \"half").unwrap();

    update_json(&path, insert_claude_entry).unwrap();
    let after = fs::read(&path).unwrap();
    // 目标文件是完整新内容，不是半截。
    assert_eq!(String::from_utf8(after).unwrap(), "{\n  \"theme\": \"dark\",\n  \"mcpServers\": {\n    \"aidog-gw\": {\n      \"type\": \"stdio\",\n      \"command\": \"aidog\",\n      \"args\": [\n        \"mcp\"\n      ]\n    }\n  }\n}");
    // 临时文件已被 rename 消费，不残留。
    assert!(!sibling(&path, ".aidog-tmp").exists());

    fs::remove_dir_all(&dir).unwrap();
}

// ─── R4：写前/写后 SHA-256 可核，篡改任一侧即中止 ──────────────────

#[test]
fn hash_mismatch_aborts_and_restores_backup() {
    let dir = tmp_dir("hash-mismatch");
    let path = dir.join("claude.json");
    let original = "{\n  \"theme\": \"dark\"\n}";
    fs::write(&path, original).unwrap();
    let bak = sibling(&path, ".aidog-bak");
    fs::write(&bak, original).unwrap();
    // 篡改写后侧：磁盘内容与期望哈希不符（模拟写坏 / 篡改）。
    fs::write(&path, b"tampered").unwrap();

    let e = verify_or_restore(&path, Some(&bak), &sha256_hex(original.as_bytes())).unwrap_err();
    let ConfigWriteError { path: p, kind } = &e;
    assert_eq!(p, &path);
    assert_eq!(*kind, ConfigErrorKind::HashMismatch);
    // 回读哈希不符 → 中止并从备份恢复旧版，不留中间态。
    assert_eq!(fs::read(&path).unwrap(), original.as_bytes());
    assert_eq!(fs::read(&bak).unwrap(), original.as_bytes());

    fs::remove_dir_all(&dir).unwrap();
}

// ─── M1：写前复核——入口读与写之间目标被并发修改即中止不写 ──────────

#[test]
fn concurrent_modification_aborts_without_overwrite() {
    let dir = tmp_dir("concurrent");
    let path = dir.join("claude.json");
    let initial = "{\n  \"theme\": \"dark\"\n}";
    fs::write(&path, initial).unwrap();
    let sha_initial = sha256_hex(initial.as_bytes());
    // 并发方（如用户客户端）在入口读之后、写之前改写文件。
    let concurrent = "{\n  \"theme\": \"light\"\n}";
    fs::write(&path, concurrent).unwrap();
    let new_bytes = b"{\n  \"theme\": \"dark\",\n  \"aidog\": true\n}";

    let e = commit(&path, new_bytes, Some(sha_initial)).unwrap_err();
    let ConfigWriteError { path: p, kind } = &e;
    assert_eq!(p, &path);
    assert_eq!(*kind, ConfigErrorKind::ConcurrentModify);
    // 内容保持并发修改版，未被覆盖；不产生备份 / 临时文件。
    assert_eq!(fs::read(&path).unwrap(), concurrent.as_bytes());
    assert!(!sibling(&path, ".aidog-bak").exists());
    assert!(!sibling(&path, ".aidog-tmp").exists());

    fs::remove_dir_all(&dir).unwrap();
}

// ─── R5：空文件 / 不存在的目标文件走通 ─────────────────────────────

#[test]
fn missing_and_blank_files_bootstrap_empty_config() {
    let dir = tmp_dir("bootstrap");
    let path = dir.join("claude.json");
    let report = update_json(&path, insert_claude_entry).unwrap();
    assert_eq!(report.sha_before, None, "missing file has no before-hash");
    assert_eq!(report.backup, None);
    let after = fs::read(&path).unwrap();
    assert_eq!(report.sha_after, sha256_hex(&after));
    assert!(String::from_utf8(after).unwrap().contains("\"aidog-gw\""));

    let toml_path = dir.join("config.toml");
    fs::write(&toml_path, "   \n").unwrap();
    let report = update_toml(&toml_path, insert_codex_entry).unwrap();
    let after = fs::read(&toml_path).unwrap();
    assert_eq!(report.sha_after, sha256_hex(&after));
    assert!(String::from_utf8(after).unwrap().contains("[mcp_servers.aidog-gw]"));

    fs::remove_dir_all(&dir).unwrap();
}
