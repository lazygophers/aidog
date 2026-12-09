//! 扩展 → 上下文压缩（RTK / sqz）。
//!
//! - Claude 侧钩子一律改「设置 → Claude Code」全局配置（DB `setting` global/claude_code，空时同
//!   `do_sync_group_settings` 回落内置 oss 预设），改完触发同一分组同步；不直接写
//!   `~/.claude/settings.json`（默认分组同步会全量覆盖，`sync_settings.rs:109`）。开关状态 = 配置里有该命令。
//! - RTK Codex：跑 `rtk init -g --codex`（rtk 1.2.0 无 `--agent codex`，隔离 HOME 实测），写入前后快照
//!   `$CODEX_HOME/{RTK.md,hooks.json,AGENTS.md}` 记入 DB（global/context_compress）。关闭：文件仍等于
//!   记录的写后内容 → 原样恢复写前内容；被改过 → 只删 rtk 的那部分。不用 `rtk init --uninstall`：
//!   实测会吞掉 AGENTS.md 结尾换行、留下空 hooks.json 与 hooks.json.bak。
//! - sqz：单一总开关。开 = 两个 Claude 钩子 + 所有 stdio MCP 包成 `sqz-mcp proxy -- <原命令>`
//!   （~/.claude.json 顶层与各 project、`$CODEX_HOME/config.toml`）+ 各加一个 `sqz-mcp --transport stdio`；
//!   关 = 反向。HTTP/SSE 不动；命令已是 sqz-mcp 的不再包。任一项缺 = 未启用。
//!   文件解析失败一律拒写；写走原子替换并保留原权限位。

use std::collections::BTreeMap;
use std::path::{Path, PathBuf};

use aidog_db::Db;
use aidog_db::models::SetSettingInput;
use serde::{Deserialize, Serialize};
use serde_json::{Value, json};

pub const RTK_CLAUDE_CMD: &str = "rtk hook claude";
pub const RTK_CODEX_CMD: &str = "rtk hook codex";
/// (事件, matcher, 命令)：形状对齐用户 ~/.claude/settings.json 与 lazygophers 预设。
const SQZ_HOOKS: [(&str, Option<&str>, &str); 2] = [
    ("PostToolUse", Some("Bash"), "sqz hook claude-post"),
    ("PreCompact", None, "sqz hook precompact"),
];
const SQZ_BIN: &str = "sqz-mcp";
const SQZ_SELF_ARGS: [&str; 2] = ["--transport", "stdio"];
/// `sqz-mcp proxy [--no-desc] [--no-cache] [--lazy-tools] -- <upstream...>`（sqz-mcp 2.2.0 usage）。
const PROXY_FLAGS: [&str; 3] = ["--no-desc", "--no-cache", "--lazy-tools"];
const RTK_CODEX_FILES: [&str; 3] = ["RTK.md", "hooks.json", "AGENTS.md"];
const SETTING_KEY: &str = "context_compress";

pub struct Paths {
    pub claude_json: PathBuf,
    pub codex: PathBuf,
}

impl Paths {
    pub fn resolve() -> Result<Self, String> {
        Ok(Self {
            claude_json: dirs::home_dir()
                .ok_or("cannot resolve home directory")?
                .join(".claude.json"),
            codex: aidog_db::codex_home()?,
        })
    }
}

#[derive(Serialize, Deserialize, Clone, Debug, Default, PartialEq)]
pub struct FileRec {
    pub before: Option<String>,
    pub after: Option<String>,
}
/// 文件名 → aidog 开 RTK Codex 时该文件的写前 / 写后内容。
pub type RtkCodexRecord = BTreeMap<String, FileRec>;

#[derive(Serialize, Clone, Debug, Default)]
pub struct ContextCompressStatus {
    pub rtk_version: Option<String>,
    pub rtk_claude: bool,
    pub rtk_codex: bool,
    pub codex_present: bool,
    pub sqz_version: Option<String>,
    pub sqz_mcp_version: Option<String>,
    pub sqz_enabled: bool,
    pub sqz_missing: Vec<String>,
    /// Claude Code 侧 sqz 项齐全（钩子 + MCP 包装 + 自身服务器）。
    pub sqz_claude: bool,
    /// Codex 侧 sqz 项齐全；Codex 目录不存在 = false。
    pub sqz_codex: bool,
    /// `context-mode --version`；未安装 = None。
    pub context_mode_version: Option<String>,
}

/// 从 `sqz_missing` 清单拆出两侧是否齐全：`hook:*` / `wrap:claude:*` / `self:claude` 属 Claude，
/// `wrap:codex:*` / `self:codex` / `codex:unavailable` 属 Codex（`stale-` 前缀的残留项按其后缀归侧）。
pub(crate) fn sqz_client_flags(missing: &[String]) -> (bool, bool) {
    let side = |m: &str| -> Option<bool> {
        let m = m.strip_prefix("stale-").unwrap_or(m);
        if m.starts_with("hook:") || m.contains(":claude") || m.ends_with(":claude") {
            Some(true)
        } else if m.contains(":codex") || m.starts_with("codex:") || m.ends_with(":codex") {
            Some(false)
        } else {
            None
        }
    };
    let claude_missing = missing.iter().any(|m| side(m) == Some(true));
    let codex_missing = missing.iter().any(|m| side(m) == Some(false));
    (!claude_missing, !codex_missing)
}

// ─── Claude 钩子（全局配置 JSON）────────────────────────────────

fn group_cmds(g: &Value) -> impl Iterator<Item = &str> {
    g.get("hooks")
        .and_then(Value::as_array)
        .into_iter()
        .flatten()
        .filter_map(|h| h.get("command").and_then(Value::as_str))
}

pub(crate) fn has_hook(cfg: &Value, event: &str, cmd: &str) -> bool {
    cfg.get("hooks")
        .and_then(|h| h.get(event))
        .and_then(Value::as_array)
        .is_some_and(|gs| gs.iter().any(|g| group_cmds(g).any(|c| c == cmd)))
}

pub(crate) fn add_hook(
    cfg: &mut Value,
    event: &str,
    matcher: Option<&str>,
    cmd: &str,
) -> Result<(), String> {
    if has_hook(cfg, event, cmd) {
        return Ok(());
    }
    let root = cfg.as_object_mut().ok_or("config is not an object")?;
    let hooks = root
        .entry("hooks")
        .or_insert_with(|| json!({}))
        .as_object_mut()
        .ok_or("hooks is not an object")?;
    let groups = hooks
        .entry(event)
        .or_insert_with(|| json!([]))
        .as_array_mut()
        .ok_or_else(|| format!("hooks.{event} is not an array"))?;
    let mut group = json!({"hooks": [{"type": "command", "command": cmd}]});
    if let Some(m) = matcher {
        group["matcher"] = m.into();
    }
    groups.push(group);
    Ok(())
}

/// 只删命令等于 `cmd` 的钩子项；只剪本次删空的组 / 事件 / hooks 对象。
pub(crate) fn remove_hook(cfg: &mut Value, event: &str, cmd: &str) {
    let Some(hooks) = cfg.get_mut("hooks").and_then(Value::as_object_mut) else {
        return;
    };
    let Some(groups) = hooks.get_mut(event).and_then(Value::as_array_mut) else {
        return;
    };
    let before = groups.len();
    groups.retain_mut(|g| {
        let Some(hs) = g.get_mut("hooks").and_then(Value::as_array_mut) else {
            return true;
        };
        let n = hs.len();
        hs.retain(|h| h.get("command").and_then(Value::as_str) != Some(cmd));
        !(hs.is_empty() && n > 0)
    });
    if groups.is_empty() && before > 0 {
        hooks.remove(event);
        if hooks.is_empty()
            && let Some(o) = cfg.as_object_mut()
        {
            o.remove("hooks");
        }
    }
}

/// 钩子 ledger 版：开启时记下开启前已有的 (event, command)（这些是用户自己的，关闭不删）；
/// 关闭时只删「开启前不存在、且现在仍在」的钩子。
pub(crate) fn sqz_apply_hooks_ledger(
    cfg: &mut Value,
    on: bool,
    ledger: &mut SqzHookLedger,
) -> Result<(), String> {
    if on {
        for (ev, matcher, cmd) in SQZ_HOOKS {
            if has_hook(cfg, ev, cmd)
                && !ledger.preexisting.iter().any(|(e, c)| e == ev && c == cmd)
            {
                ledger.preexisting.push((ev.to_string(), cmd.to_string()));
            }
            add_hook(cfg, ev, matcher, cmd)?;
        }
    } else {
        for (ev, _, cmd) in SQZ_HOOKS {
            let was_user = ledger.preexisting.iter().any(|(e, c)| e == ev && c == cmd);
            if !was_user {
                remove_hook(cfg, ev, cmd);
            }
        }
    }
    Ok(())
}

// ─── sqz MCP 包装 ──────────────────────────────────────────────

/// sqz own-write 账本：开启时记下 aidog 改过的每个条目（路径 + 写前/写后内容），
/// 关闭时只还原「当前内容仍等于写后内容」的条目；用户改过 / 用户自写的条目一律不动。
/// 持久化在 DB setting `context_compress` 的 `sqz_ledger` 键（与 rtk_codex 同 key 同 idiom）。
#[derive(Serialize, Deserialize, Clone, Debug, Default, PartialEq)]
pub struct SqzLedger {
    /// `claude:<前缀><名>` / `codex:<名>`：该条目 aidog 写入前的 (command, args)。
    /// None = 关闭时新增的条目（如 self server），删除即可。
    pub before: BTreeMap<String, Option<(String, Vec<String>)>>,
    /// aidog 写入该条目时的 (command, args)（关闭时用来确认内容未被用户改过）。
    pub after: BTreeMap<String, (String, Vec<String>)>,
}

impl SqzLedger {
    fn is_empty(&self) -> bool {
        self.before.is_empty() && self.after.is_empty()
    }
}

/// sqz 钩子账本：记录开启前 `hooks` 已含哪些 (event, command)——这些是用户自己的，关闭时跳过。
#[derive(Serialize, Deserialize, Clone, Debug, Default, PartialEq)]
pub struct SqzHookLedger {
    pub preexisting: Vec<(String, String)>,
}

#[derive(PartialEq)]
enum Kind {
    Plain,
    Wrapped,
    SelfServer,
}

/// `—`（em dash）宽容归一：用户手写配置经排版常把 `--` 排成 `—` / `——`，前导连字符
/// 一律归成 `--`（`—transport` / `-transport` / `——transport` → `--transport`）。
fn dash_norm(s: &str) -> String {
    match s.trim_start_matches(['-', '—']) {
        t if t.len() < s.len() => format!("--{t}"),
        _ => s.to_string(),
    }
}

fn kind(cmd: &str, args: &[String]) -> Kind {
    if Path::new(cmd).file_name().is_none_or(|n| n != SQZ_BIN) {
        Kind::Plain
    } else if is_known_proxy_shape(args) {
        Kind::Wrapped
    } else if args.len() == SQZ_SELF_ARGS.len()
        && args
            .iter()
            .zip(SQZ_SELF_ARGS)
            .all(|(a, s)| dash_norm(a) == *s)
    {
        Kind::SelfServer
    } else {
        Kind::Plain
    }
}

fn wrap(cmd: &str, args: &[String]) -> (String, Vec<String>) {
    let mut a = vec!["proxy".to_string(), "--".to_string(), cmd.to_string()];
    a.extend_from_slice(args);
    (SQZ_BIN.to_string(), a)
}

/// 只有 aidog 自己写的已知形状 `proxy [已知旗标] -- <上游...>` 才判 Wrapped：
/// 用户自装的 `sqz-mcp proxy --custom x` 等未知旗标组合不还原（会撕坏用户配置）、
/// 开启时照普通命令再包一层（可还原）。
fn is_known_proxy_shape(args: &[String]) -> bool {
    if args.first().map(String::as_str) != Some("proxy") {
        return false;
    }
    let mut i = 1;
    while args
        .get(i)
        .is_some_and(|a| PROXY_FLAGS.contains(&dash_norm(a).as_str()))
    {
        i += 1;
    }
    args.get(i)
        .is_some_and(|a| !a.is_empty() && a.chars().all(|c| c == '-' || c == '—'))
}

/// 还原 `proxy [flags] -- <cmd> <args...>`。用户手写配置里分隔符与旗标有 em dash 变体，
/// 经 dash_norm 归一后认；其后各参数原样保留。
fn unwrap(args: &[String]) -> Option<(String, Vec<String>)> {
    let mut i = 1;
    while args
        .get(i)
        .is_some_and(|a| PROXY_FLAGS.contains(&dash_norm(a).as_str()))
    {
        i += 1;
    }
    if args
        .get(i)
        .is_some_and(|a| !a.is_empty() && a.chars().all(|c| c == '-' || c == '—'))
    {
        i += 1;
    }
    let (cmd, rest) = args.get(i..)?.split_first()?;
    Some((cmd.clone(), rest.to_vec()))
}

fn next_cmd(cmd: &str, args: &[String], on: bool) -> Option<(String, Vec<String>)> {
    match (kind(cmd, args), on) {
        (Kind::Plain, true) => Some(wrap(cmd, args)),
        (Kind::Wrapped, false) => unwrap(args),
        _ => None,
    }
}

/// 关闭时：仅当条目当前内容 == ledger 记的写后内容才还原；用户改过 / 无记录 → None（不动）。
fn ledger_undo(
    key: &str,
    cmd: &str,
    args: &[String],
    ledger: &SqzLedger,
) -> Option<(String, Vec<String>)> {
    let after = ledger.after.get(key)?;
    if after.0 != cmd || after.1 != args {
        return None;
    }
    ledger.before.get(key).cloned().flatten()
}

/// before=None 记录（关闭时新增的条目）的删除计划：`(同名优先的条目名, 写后内容)`。
/// 应用方每条记录至多删一条：先试同名同内容（未改名直删），再按内容找第一条匹配
/// （改名 / 同内容多份逐条消费）；记录耗尽后剩余同形条目（用户自写）保留。
type RemovalPlanEntry = (Option<String>, (String, Vec<String>));

fn inserted_removal_plan(ledger: &SqzLedger, prefix: &str) -> Vec<RemovalPlanEntry> {
    ledger
        .before
        .iter()
        .filter(|(k, b)| b.is_none() && k.starts_with(prefix))
        .filter_map(|(k, _)| ledger.after.get(k).map(|a| (k.clone(), a.clone())))
        .map(|(k, a)| {
            let name = k.rsplit(':').next().unwrap_or("");
            (Some(name).filter(|n| !n.is_empty()).map(String::from), a)
        })
        .collect()
}

fn free_name(taken: impl Fn(&str) -> bool) -> String {
    ["sqz", "sqz-mcp", "sqz-mcp-self"]
        .into_iter()
        .find(|n| !taken(n))
        .map(str::to_string)
        .unwrap_or_else(|| {
            (2..)
                .map(|n| format!("sqz-mcp-self-{n}"))
                .find(|n| !taken(n))
                .expect("an unused sqz server name exists")
        })
}

/// stdio 条目的 (command, args)；HTTP/SSE、args 非字符串数组 → None（不碰）。
fn json_stdio(e: &Value) -> Option<(String, Vec<String>)> {
    let o = e.as_object()?;
    if o.contains_key("url")
        || o.get("type")
            .and_then(Value::as_str)
            .is_some_and(|t| t != "stdio")
    {
        return None;
    }
    let cmd = o.get("command")?.as_str()?.to_string();
    let args = match o.get("args") {
        None => Vec::new(),
        Some(a) => a
            .as_array()?
            .iter()
            .map(|x| x.as_str().map(String::from))
            .collect::<Option<Vec<_>>>()?,
    };
    Some((cmd, args))
}

fn json_is(e: &Value, k: Kind) -> bool {
    json_stdio(e).is_some_and(|(c, a)| kind(&c, &a) == k)
}

/// ~/.claude.json 里所有 mcpServers：(前缀, map)，顶层前缀为空，project 为 `<路径>:`。
fn claude_maps(root: &mut Value) -> Vec<(String, &mut serde_json::Map<String, Value>)> {
    let mut out = Vec::new();
    let Some(obj) = root.as_object_mut() else {
        return out;
    };
    for (k, v) in obj.iter_mut() {
        if k == "mcpServers" {
            if let Some(m) = v.as_object_mut() {
                out.push((String::new(), m));
            }
        } else if k == "projects"
            && let Some(ps) = v.as_object_mut()
        {
            for (p, pv) in ps.iter_mut() {
                if let Some(m) = pv.get_mut("mcpServers").and_then(Value::as_object_mut) {
                    out.push((format!("{p}:"), m));
                }
            }
        }
    }
    out
}

/// ledger 版：开启时写记录，关闭时只还原记录内且未被用户改动的条目。返回是否有改动。
pub(crate) fn sqz_apply_claude_json_ledger(
    root: &mut Value,
    on: bool,
    ledger: &mut SqzLedger,
) -> Result<bool, String> {
    let obj = root
        .as_object_mut()
        .ok_or("~/.claude.json root is not an object")?;
    if on {
        obj.entry("mcpServers")
            .or_insert_with(|| json!({}))
            .as_object()
            .ok_or("mcpServers is not an object")?;
    }
    let mut changed = false;
    for (p, m) in claude_maps(root) {
        for (n, e) in m.iter_mut() {
            let Some((c, a)) = json_stdio(e) else {
                continue;
            };
            let key = format!("claude:{p}{n}");
            if on {
                let Some((c2, a2)) = next_cmd(&c, &a, true) else {
                    continue;
                };
                if c2 == c && a2 == a {
                    continue;
                }
                let lr = ledger.before.entry(key.clone()).or_insert(None);
                *lr = Some((c.clone(), a.clone()));
                ledger.after.insert(key.clone(), (c2.clone(), a2.clone()));
                e["command"] = c2.into();
                e["args"] = a2.into();
                changed = true;
            } else if let Some((c2, a2)) = ledger_undo(&key, &c, &a, ledger) {
                e["command"] = c2.into();
                e["args"] = a2.into();
                changed = true;
            }
        }
    }
    if let Some(top) = root.get_mut("mcpServers").and_then(Value::as_object_mut) {
        if on {
            if !top.values().any(|e| json_is(e, Kind::SelfServer)) {
                let name = free_name(|n| top.contains_key(n));
                top.insert(
                    name.clone(),
                    json!({"type": "stdio", "command": SQZ_BIN, "args": SQZ_SELF_ARGS}),
                );
                ledger
                    .before
                    .entry(format!("claude:{name}"))
                    .or_insert(None);
                ledger.after.insert(
                    format!("claude:{name}"),
                    (
                        SQZ_BIN.to_string(),
                        SQZ_SELF_ARGS.map(String::from).to_vec(),
                    ),
                );
                changed = true;
            }
        } else {
            // 新增条目（before=None）按计数删：每条记录至多删一条内容匹配条目；
            // 同名（未改名）优先，记录耗尽后剩余同形条目（用户自写）保留。
            for (pref_name, content) in inserted_removal_plan(ledger, "claude:") {
                let hit = pref_name
                    .and_then(|n| {
                        top.get(&n)
                            .and_then(json_stdio)
                            .filter(|x| x == &content)
                            .map(|_| n)
                    })
                    .or_else(|| {
                        let (rc, ra) = (&content.0, &content.1);
                        top.iter()
                            .find(|(_, e)| json_stdio(e).is_some_and(|x| x.0 == *rc && x.1 == *ra))
                            .map(|(n, _)| n.clone())
                    });
                if let Some(n) = hit {
                    top.remove(&n);
                    changed = true;
                }
            }
        }
    }
    Ok(changed)
}

/// 返回是否有改动。
pub(crate) fn sqz_apply_claude_json(root: &mut Value, on: bool) -> Result<bool, String> {
    let obj = root
        .as_object_mut()
        .ok_or("~/.claude.json root is not an object")?;
    if on {
        obj.entry("mcpServers")
            .or_insert_with(|| json!({}))
            .as_object()
            .ok_or("mcpServers is not an object")?;
    }
    let mut changed = false;
    for (_, m) in claude_maps(root) {
        for e in m.values_mut() {
            let Some((c, a)) = json_stdio(e) else {
                continue;
            };
            if let Some((c, a)) = next_cmd(&c, &a, on) {
                e["command"] = c.into();
                e["args"] = a.into();
                changed = true;
            }
        }
    }
    if let Some(top) = root.get_mut("mcpServers").and_then(Value::as_object_mut) {
        if on && !top.values().any(|e| json_is(e, Kind::SelfServer)) {
            let name = free_name(|n| top.contains_key(n));
            top.insert(
                name,
                json!({"type": "stdio", "command": SQZ_BIN, "args": SQZ_SELF_ARGS}),
            );
            changed = true;
        } else if !on {
            let n = top.len();
            top.retain(|_, e| !json_is(e, Kind::SelfServer));
            changed |= top.len() != n;
        }
    }
    Ok(changed)
}

fn toml_stdio(e: &toml::Value) -> Option<(String, Vec<String>)> {
    let t = e.as_table()?;
    if t.contains_key("url") {
        return None;
    }
    let cmd = t.get("command")?.as_str()?.to_string();
    let args = match t.get("args") {
        None => Vec::new(),
        Some(a) => a
            .as_array()?
            .iter()
            .map(|x| x.as_str().map(String::from))
            .collect::<Option<Vec<_>>>()?,
    };
    Some((cmd, args))
}

fn toml_is(e: &toml::Value, k: Kind) -> bool {
    toml_stdio(e).is_some_and(|(c, a)| kind(&c, &a) == k)
}

fn toml_args(a: Vec<String>) -> toml::Value {
    toml::Value::Array(a.into_iter().map(toml::Value::String).collect())
}

/// codex 侧 ledger 版：语义同 sqz_apply_claude_json_ledger。
pub(crate) fn sqz_apply_codex_ledger(
    root: &mut toml::Table,
    on: bool,
    ledger: &mut SqzLedger,
) -> Result<bool, String> {
    if on {
        root.entry("mcp_servers")
            .or_insert_with(|| toml::Value::Table(toml::Table::new()));
    }
    let Some(servers) = root.get_mut("mcp_servers") else {
        return Ok(false);
    };
    let servers = servers.as_table_mut().ok_or("mcp_servers is not a table")?;
    let names: Vec<String> = servers.keys().cloned().collect();
    let mut changed = false;
    for n in &names {
        let Some(e) = servers.get_mut(n) else {
            continue;
        };
        let Some((c, a)) = toml_stdio(e) else {
            continue;
        };
        let key = format!("codex:{n}");
        if on {
            let Some((c2, a2)) = next_cmd(&c, &a, true) else {
                continue;
            };
            if c2 == c && a2 == a {
                continue;
            }
            let lr = ledger.before.entry(key.clone()).or_insert(None);
            *lr = Some((c.clone(), a.clone()));
            ledger.after.insert(key.clone(), (c2.clone(), a2.clone()));
            if let Some(t) = e.as_table_mut() {
                t.insert("command".into(), c2.into());
                t.insert("args".into(), toml_args(a2));
                changed = true;
            }
        } else if let Some((c2, a2)) = ledger_undo(&key, &c, &a, ledger)
            && let Some(t) = e.as_table_mut()
        {
            t.insert("command".into(), c2.into());
            t.insert("args".into(), toml_args(a2));
            changed = true;
        }
    }
    if on {
        if !servers.values().any(|e| toml_is(e, Kind::SelfServer)) {
            let name = free_name(|n| servers.contains_key(n));
            let mut t = toml::Table::new();
            t.insert("command".into(), SQZ_BIN.into());
            t.insert(
                "args".into(),
                toml_args(SQZ_SELF_ARGS.map(String::from).to_vec()),
            );
            servers.insert(name.clone(), toml::Value::Table(t));
            ledger.before.entry(format!("codex:{name}")).or_insert(None);
            ledger.after.insert(
                format!("codex:{name}"),
                (
                    SQZ_BIN.to_string(),
                    SQZ_SELF_ARGS.map(String::from).to_vec(),
                ),
            );
            changed = true;
        }
    } else {
        // 新增条目（before=None）按计数删，同 claude 侧。
        for (pref_name, content) in inserted_removal_plan(ledger, "codex:") {
            let hit = pref_name
                .and_then(|n| {
                    servers
                        .get(&n)
                        .and_then(toml_stdio)
                        .filter(|x| x == &content)
                        .map(|_| n)
                })
                .or_else(|| {
                    let (rc, ra) = (&content.0, &content.1);
                    servers
                        .iter()
                        .find(|(_, e)| toml_stdio(e).is_some_and(|x| x.0 == *rc && x.1 == *ra))
                        .map(|(n, _)| n.clone())
                });
            if let Some(n) = hit {
                servers.remove(&n);
                changed = true;
            }
        }
    }
    Ok(changed)
}

pub(crate) fn sqz_apply_codex(root: &mut toml::Table, on: bool) -> Result<bool, String> {
    if on {
        root.entry("mcp_servers")
            .or_insert_with(|| toml::Value::Table(toml::Table::new()));
    }
    let Some(servers) = root.get_mut("mcp_servers") else {
        return Ok(false);
    };
    let servers = servers.as_table_mut().ok_or("mcp_servers is not a table")?;
    let mut changed = false;
    for (_, e) in servers.iter_mut() {
        let Some((c, a)) = toml_stdio(e) else {
            continue;
        };
        if let Some((c, a)) = next_cmd(&c, &a, on)
            && let Some(t) = e.as_table_mut()
        {
            t.insert("command".into(), c.into());
            t.insert("args".into(), toml_args(a));
            changed = true;
        }
    }
    if on && !servers.values().any(|e| toml_is(e, Kind::SelfServer)) {
        let name = free_name(|n| servers.contains_key(n));
        let mut t = toml::Table::new();
        t.insert("command".into(), SQZ_BIN.into());
        t.insert(
            "args".into(),
            toml_args(SQZ_SELF_ARGS.map(String::from).to_vec()),
        );
        servers.insert(name, toml::Value::Table(t));
        changed = true;
    } else if !on {
        let n = servers.len();
        servers.retain(|_, e| !toml_is(e, Kind::SelfServer));
        changed |= servers.len() != n;
    }
    Ok(changed)
}

/// 缺的项（空 = 已启用）：`hook:<事件>`、`wrap:claude:<前缀><名>`、`self:claude`、`wrap:codex:<名>`、`self:codex`。
pub(crate) fn sqz_missing(
    cfg: &Value,
    claude_json: &Value,
    codex: Option<&toml::Table>,
) -> Vec<String> {
    let mut out = Vec::new();
    for (ev, _, cmd) in SQZ_HOOKS {
        if !has_hook(cfg, ev, cmd) {
            out.push(format!("hook:{ev}"));
        }
    }
    let mut cj = claude_json.clone();
    for (p, m) in claude_maps(&mut cj) {
        out.extend(
            m.iter()
                .filter(|(_, e)| json_is(e, Kind::Plain))
                .map(|(n, _)| format!("wrap:claude:{p}{n}")),
        );
    }
    let top_self = claude_json
        .get("mcpServers")
        .and_then(Value::as_object)
        .is_some_and(|m| m.values().any(|e| json_is(e, Kind::SelfServer)));
    if !top_self {
        out.push("self:claude".into());
    }
    if let Some(t) = codex {
        let servers = t.get("mcp_servers").and_then(toml::Value::as_table);
        if let Some(s) = servers {
            out.extend(
                s.iter()
                    .filter(|(_, e)| toml_is(e, Kind::Plain))
                    .map(|(n, _)| format!("wrap:codex:{n}")),
            );
        }
        if !servers.is_some_and(|s| s.values().any(|e| toml_is(e, Kind::SelfServer))) {
            out.push("self:codex".into());
        }
    } else {
        out.push("codex:unavailable".into());
    }
    out
}

/// wrap 残留（复核④）：关闭路径还原不了的 wrapped 条目——内容与 ledger 写后一致
/// 但键名对不上（用户改名）。报告而非静默残留；可正常还原的与用户自写同形包装
/// （内容无记录）不报。键照 sqz_missing idiom 加 `stale-` 前缀。
pub(crate) fn sqz_wrap_residue(
    cj: &Value,
    codex: Option<&toml::Table>,
    ledger: &SqzLedger,
) -> Vec<String> {
    let after: Vec<(String, Vec<String>)> = ledger.after.values().cloned().collect();
    let mut out = Vec::new();
    let mut c = cj.clone();
    for (p, m) in claude_maps(&mut c) {
        for (n, e) in m.iter() {
            let Some((cmd, args)) = json_stdio(e) else {
                continue;
            };
            if kind(&cmd, &args) != Kind::Wrapped {
                continue;
            }
            if ledger_undo(&format!("claude:{p}{n}"), &cmd, &args, ledger).is_some() {
                continue;
            }
            if after.iter().any(|x| x.0 == cmd && x.1 == args) {
                out.push(format!("stale-wrap:claude:{p}{n}"));
            }
        }
    }
    if let Some(servers) = codex.and_then(|t| t.get("mcp_servers").and_then(toml::Value::as_table))
    {
        for (n, e) in servers {
            let Some((cmd, args)) = toml_stdio(e) else {
                continue;
            };
            if kind(&cmd, &args) != Kind::Wrapped {
                continue;
            }
            if ledger_undo(&format!("codex:{n}"), &cmd, &args, ledger).is_some() {
                continue;
            }
            if after.iter().any(|x| x.0 == cmd && x.1 == args) {
                out.push(format!("stale-wrap:codex:{n}"));
            }
        }
    }
    out
}

// ─── 文件读写 ──────────────────────────────────────────────────

fn read_original(path: &Path) -> Result<Option<String>, String> {
    match std::fs::read_to_string(path) {
        Ok(s) => Ok(Some(s)),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(format!("read {}: {e}", path.display())),
    }
}

fn read_opt(path: &Path) -> Result<Option<String>, String> {
    match std::fs::read_to_string(path) {
        Ok(s) if s.trim().is_empty() => Ok(None),
        Ok(s) => Ok(Some(s)),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(format!("read {}: {e}", path.display())),
    }
}

fn read_json_file(path: &Path) -> Result<Value, String> {
    read_opt(path)?
        .map_or(Ok(json!({})), |s| serde_json::from_str(&s))
        .map_err(|e| format!("parse {}: {e}", path.display()))
}

fn read_toml_file(path: &Path) -> Result<toml::Table, String> {
    read_opt(path)?
        .map_or(Ok(toml::Table::new()), |s| toml::from_str(&s))
        .map_err(|e| format!("parse {}: {e}", path.display()))
}

/// 原子写并保留原文件权限位。
fn write_keep_mode(path: &Path, content: &str) -> Result<(), String> {
    #[cfg(unix)]
    let mode = {
        use std::os::unix::fs::PermissionsExt;
        std::fs::metadata(path).ok().map(|m| m.permissions().mode())
    };
    #[cfg(not(unix))]
    let mode = None;
    super::profile::atomic_write(path, content, mode)
}

fn remove_if_exists(path: &Path) -> Result<(), String> {
    match std::fs::remove_file(path) {
        Err(e) if e.kind() != std::io::ErrorKind::NotFound => {
            Err(format!("remove {}: {e}", path.display()))
        }
        _ => Ok(()),
    }
}

fn write_transaction(
    updates: Vec<(PathBuf, String, Option<String>)>,
    mut write: impl FnMut(&Path, &str) -> Result<(), String>,
    mut remove: impl FnMut(&Path) -> Result<(), String>,
) -> Result<(), String> {
    let mut completed: Vec<(PathBuf, Option<String>)> = Vec::new();
    for (path, content, before) in updates {
        if let Err(error) = write(&path, &content) {
            let rollback_errors: Vec<_> = completed
                .iter()
                .rev()
                .filter_map(|(path, before)| {
                    let result = match before {
                        Some(content) => write(path, content),
                        None => remove(path),
                    };
                    result.err().map(|e| format!("{}: {e}", path.display()))
                })
                .collect();
            return if rollback_errors.is_empty() {
                Err(error)
            } else {
                Err(format!(
                    "{error}; rollback failed for {}",
                    rollback_errors.join("; ")
                ))
            };
        }
        completed.push((path, before));
    }
    Ok(())
}

fn pretty(v: &Value) -> Result<String, String> {
    serde_json::to_string_pretty(v).map_err(|e| e.to_string())
}

/// Codex 只在 `$CODEX_HOME` 目录存在时参与。
fn codex_cfg(p: &Paths) -> Option<PathBuf> {
    p.codex.is_dir().then(|| p.codex.join("config.toml"))
}

/// ledger 版文件应用：解析两文件 → ledger 应用 → 落库账本 → 写文件。
/// 关闭时无记录（存量已开启状态）→ 回落形状判定（旧 sqz_apply_claude_json / codex 路径）：
/// 按形状直接删 sqz 项 / 解包装（含用户自写同形条目——已知偏差，2026-11-17 拍板维持；
/// 复活条件：用户要求绝对精确还原时重开 ledger 化迁移），并非「回报残留清单」。
async fn sqz_apply_files_ledger(p: &Paths, on: bool, db: &Db) -> Result<(), String> {
    let claude_before = read_original(&p.claude_json)?;
    let mut cj = claude_before
        .as_deref()
        .filter(|s| !s.trim().is_empty())
        .map(serde_json::from_str)
        .transpose()
        .map_err(|e| format!("parse {}: {e}", p.claude_json.display()))?
        .unwrap_or_else(|| json!({}));
    let cx_path = (p.codex.is_dir() || on).then(|| p.codex.join("config.toml"));
    let cx_before = cx_path.as_deref().map(read_original).transpose()?.flatten();
    let mut cx = cx_path
        .as_deref()
        .map(|path| {
            cx_before
                .as_deref()
                .filter(|s| !s.trim().is_empty())
                .map(toml::from_str)
                .transpose()
                .map_err(|e| format!("parse {}: {e}", path.display()))
                .map(|table| table.unwrap_or_default())
        })
        .transpose()?;
    let (mut ledger, _hooks) = load_sqz_ledger(db).await;
    let legacy = ledger.is_empty() && !on;
    let claude_changed = if legacy {
        sqz_apply_claude_json(&mut cj, false)?
    } else {
        sqz_apply_claude_json_ledger(&mut cj, on, &mut ledger)?
    };
    let codex_changed = match cx.as_mut() {
        Some(t) if legacy => sqz_apply_codex(t, false)?,
        Some(t) => sqz_apply_codex_ledger(t, on, &mut ledger)?,
        None => false,
    };
    if on {
        std::fs::create_dir_all(&p.codex)
            .map_err(|e| format!("create {}: {e}", p.codex.display()))?;
    }

    let mut updates = Vec::new();
    if claude_changed {
        updates.push((p.claude_json.clone(), pretty(&cj)?, claude_before));
    }
    if let (Some(path), Some(t)) = (cx_path, cx.as_ref())
        && codex_changed
    {
        let content =
            toml::to_string_pretty(t).map_err(|e| format!("serialize {}: {e}", path.display()))?;
        updates.push((path, content, cx_before));
    }
    write_transaction(updates, write_keep_mode, remove_if_exists)?;
    if !legacy {
        let (_, hooks) = load_sqz_ledger(db).await;
        store_sqz_ledger(db, &ledger, &hooks).await?;
    }
    Ok(())
}

pub(crate) fn sqz_file_missing(p: &Paths, cfg: &Value) -> Result<Vec<String>, String> {
    let cj = read_json_file(&p.claude_json)?;
    let cx = codex_cfg(p).as_deref().map(read_toml_file).transpose()?;
    Ok(sqz_missing(cfg, &cj, cx.as_ref()))
}

// ─── RTK Codex ────────────────────────────────────────────────

pub(crate) fn snapshot(codex: &Path) -> BTreeMap<&'static str, Option<String>> {
    RTK_CODEX_FILES
        .iter()
        .map(|f| (*f, std::fs::read_to_string(codex.join(f)).ok()))
        .collect()
}

/// 记下变化的文件；已有记录保留最早的 `before`（重复开启不丢用户原文）。
pub(crate) fn record_changes(
    rec: &mut RtkCodexRecord,
    before: BTreeMap<&'static str, Option<String>>,
    after: BTreeMap<&'static str, Option<String>>,
) {
    for (f, a) in after {
        let b = before.get(f).cloned().flatten();
        if b == a {
            continue;
        }
        rec.entry(f.to_string())
            .or_insert_with(|| FileRec {
                before: b,
                after: None,
            })
            .after = a;
    }
}

pub(crate) fn rtk_codex_on(codex: &Path) -> bool {
    std::fs::read_to_string(codex.join("hooks.json"))
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .is_some_and(|v| has_hook(&v, "PreToolUse", RTK_CODEX_CMD))
}

/// 与记录写后内容一致 → 恢复写前；否则仅删除可精确识别的 RTK hook / 引用。
pub(crate) fn rtk_codex_disable(codex: &Path, rec: &RtkCodexRecord) -> Result<(), String> {
    for f in RTK_CODEX_FILES {
        let path = codex.join(f);
        let Ok(cur) = std::fs::read_to_string(&path) else {
            continue;
        };
        let Some(r) = rec.get(f) else {
            continue;
        };
        if r.after.as_deref() == Some(cur.as_str()) {
            match &r.before {
                Some(b) => write_keep_mode(&path, b)?,
                None => remove_if_exists(&path)?,
            }
            continue;
        }
        if r.after.is_none() {
            continue;
        }
        match f {
            "hooks.json" => {
                let originally_had_hook = r
                    .before
                    .as_deref()
                    .and_then(|s| serde_json::from_str::<Value>(s).ok())
                    .is_some_and(|v| has_hook(&v, "PreToolUse", RTK_CODEX_CMD));
                if originally_had_hook {
                    continue;
                }
                let mut v: Value = serde_json::from_str(&cur)
                    .map_err(|e| format!("parse {}: {e}", path.display()))?;
                if !has_hook(&v, "PreToolUse", RTK_CODEX_CMD) {
                    continue;
                }
                remove_hook(&mut v, "PreToolUse", RTK_CODEX_CMD);
                if v.as_object().is_some_and(|o| o.is_empty()) {
                    remove_if_exists(&path)?;
                } else {
                    write_keep_mode(&path, &pretty(&v)?)?;
                }
            }
            "AGENTS.md" => {
                let line = format!("@{}", codex.join("RTK.md").display());
                if r.before
                    .as_deref()
                    .is_some_and(|before| before.lines().any(|l| l == line))
                {
                    continue;
                }
                if cur.lines().any(|l| l == line) {
                    let kept: String = cur
                        .split_inclusive('\n')
                        .filter(|l| l.trim_end_matches(['\n', '\r']) != line)
                        .collect();
                    write_keep_mode(&path, &kept)?;
                }
            }
            "RTK.md" => {
                let Some(rtk_content) = rec.get(f).and_then(|r| r.after.as_deref()) else {
                    continue;
                };
                if let Some(user_content) = cur.strip_prefix(rtk_content) {
                    if user_content.is_empty() {
                        remove_if_exists(&path)?;
                    } else {
                        write_keep_mode(&path, user_content)?;
                    }
                    continue;
                }
                // 前插 / 中插：按段边界（行首行尾）定位 rtk 段后精确删除。
                let removed = cur.find(rtk_content).and_then(|pos| {
                    let end = pos + rtk_content.len();
                    let (before, after) = (&cur[..pos], &cur[end..]);
                    let aligned = (pos == 0 || before.ends_with('\n'))
                        && (end == cur.len()
                            || rtk_content.ends_with('\n')
                            || after.starts_with('\n'));
                    aligned.then(|| {
                        let mut out = String::with_capacity(cur.len() - rtk_content.len());
                        out.push_str(before);
                        if out.ends_with('\n') && after.starts_with('\n') {
                            out.pop();
                        }
                        out.push_str(after);
                        out
                    })
                });
                match removed {
                    Some(s) if s.trim().is_empty() => remove_if_exists(&path)?,
                    Some(s) => write_keep_mode(&path, &s)?,
                    None => {
                        return Err(
                            "RTK.md: cannot locate the recorded rtk block; re-run `rtk init -g --codex` or restore it manually"
                                .to_string(),
                        );
                    }
                }
            }
            _ => {}
        }
    }
    Ok(())
}

// ─── 命令 ─────────────────────────────────────────────────────

async fn run_cmd(program: &str, args: &[&str], envs: &[(&str, &Path)]) -> Result<String, String> {
    let mut c = tokio::process::Command::new(program);
    c.args(args).stdin(std::process::Stdio::null());
    // GUI 进程 PATH 极简，补登录 shell PATH（同 skills 的 npx 探测）
    // 测试覆盖优先：rtk / sqz 探测按名字查找，宿主机装了真工具时测试无法模拟「未装」，
    // 用空目录 PATH 钉死探测结果（见 test_context_compress::hermetic_tool_path）。
    #[cfg(test)]
    let spawn_path: Option<String> = test_tool_path();
    #[cfg(not(test))]
    let spawn_path: Option<String> = aidog_skills::runtime_path().map(str::to_string);
    if let Some(p) = spawn_path {
        c.env("PATH", p);
    }
    for (k, v) in envs {
        c.env(k, v);
    }
    let out = c.output().await.map_err(|e| format!("{program}: {e}"))?;
    let text = format!(
        "{}{}",
        String::from_utf8_lossy(&out.stdout),
        String::from_utf8_lossy(&out.stderr)
    );
    if out.status.success() {
        Ok(text)
    } else {
        Err(format!("{program} {}: {}", args.join(" "), text.trim()))
    }
}

async fn version(bin: &str) -> Option<String> {
    let out = run_cmd(bin, &["--version"], &[]).await.ok()?;
    out.split_whitespace().last().map(str::to_string)
}

/// 安装命令（一手来源）：
/// - rtk：https://github.com/rtk-ai/rtk README「brew install rtk」/
///   `curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh`
/// - sqz：https://github.com/ojuschugh1/sqz README「brew install ojuschugh1/sqz/sqz」/
///   `curl -fsSL https://raw.githubusercontent.com/ojuschugh1/sqz/main/install.sh | sh`（含 sqz-mcp）
fn install_script(tool: &str, brew: bool) -> Option<&'static str> {
    Some(match (tool, brew) {
        ("rtk", true) => "brew install rtk",
        ("rtk", false) => {
            "curl -fsSL https://raw.githubusercontent.com/rtk-ai/rtk/refs/heads/master/install.sh | sh"
        }
        ("sqz", true) => "brew install ojuschugh1/sqz/sqz",
        ("sqz", false) => {
            "curl -fsSL https://raw.githubusercontent.com/ojuschugh1/sqz/main/install.sh | sh"
        }
        // context-mode 的 npm 包名与全局安装方式未在官方文档核实（推测），失败时错误原样回传前端。
        ("context-mode", _) => "npm install -g context-mode",
        _ => return None,
    })
}

/// 有效全局配置：同 `do_sync_group_settings`，DB 空时回落内置 oss 预设。
#[allow(dead_code)] // plugin distribution reuses this DB-backed global config reader
pub(crate) async fn load_claude_cfg_pub(db: &Db) -> Value {
    load_claude_cfg(db).await
}

async fn load_claude_cfg(db: &Db) -> Value {
    aidog_db::get_setting(db, "global", "claude_code")
        .await
        .ok()
        .flatten()
        .filter(|v| v.as_object().is_some_and(|o| !o.is_empty()))
        .unwrap_or_else(crate::sync_settings::bundled_oss_preset)
}

async fn set_setting(db: &Db, key: &str, value: Value) -> Result<(), String> {
    aidog_db::set_setting(
        db,
        SetSettingInput {
            scope: "global".to_string(),
            key: key.to_string(),
            value,
        },
    )
    .await
    .map(|_| ())
}

/// 存全局配置 + 触发与设置页保存相同的分组同步。
async fn store_claude_cfg(db: &Db, cfg: Value) -> Result<(), String> {
    store_claude_cfg_pub(db, cfg).await
}

/// 插件模块复用：存全局配置 + 触发分组同步。
pub(crate) async fn store_claude_cfg_pub(db: &Db, cfg: Value) -> Result<(), String> {
    set_setting(db, "claude_code", cfg).await?;
    crate::sync_settings::try_sync_settings(db).await;
    Ok(())
}

async fn load_record(db: &Db) -> RtkCodexRecord {
    aidog_db::get_setting(db, "global", SETTING_KEY)
        .await
        .ok()
        .flatten()
        .and_then(|v| v.get("rtk_codex").cloned())
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default()
}

async fn store_record(db: &Db, rec: &RtkCodexRecord) -> Result<(), String> {
    // 保留 sqz ledger 键（store_setting 是整值覆盖，不能只写 rtk_codex）
    let cur = aidog_db::get_setting(db, "global", SETTING_KEY)
        .await
        .ok()
        .flatten()
        .unwrap_or_else(|| json!({}));
    let mut v = cur;
    v["rtk_codex"] = json!(rec);
    set_setting(db, SETTING_KEY, v).await
}

/// sqz 账本读写（同 key 下 `sqz_ledger` / `sqz_hooks` 两键）。
async fn load_sqz_ledger(db: &Db) -> (SqzLedger, SqzHookLedger) {
    let v = aidog_db::get_setting(db, "global", SETTING_KEY)
        .await
        .ok()
        .flatten()
        .unwrap_or_else(|| json!({}));
    let l = v
        .get("sqz_ledger")
        .and_then(|x| serde_json::from_value(x.clone()).ok())
        .unwrap_or_default();
    let h = v
        .get("sqz_hooks")
        .and_then(|x| serde_json::from_value(x.clone()).ok())
        .unwrap_or_default();
    (l, h)
}

async fn store_sqz_ledger(
    db: &Db,
    ledger: &SqzLedger,
    hooks: &SqzHookLedger,
) -> Result<(), String> {
    let cur = aidog_db::get_setting(db, "global", SETTING_KEY)
        .await
        .ok()
        .flatten()
        .unwrap_or_else(|| json!({}));
    let mut v = cur;
    v["sqz_ledger"] = json!(ledger);
    v["sqz_hooks"] = json!(hooks);
    set_setting(db, SETTING_KEY, v).await
}

async fn status(db: &Db) -> Result<ContextCompressStatus, String> {
    let p = Paths::resolve()?;
    let cfg = load_claude_cfg(db).await;
    let mut sqz_missing = sqz_file_missing(&p, &cfg)?;
    if !sqz_missing.is_empty() {
        // 未全启用时补报 wrap 残留：用户改名后关闭还原不了的条目（复核④）。
        let (ledger, _) = load_sqz_ledger(db).await;
        if !ledger.is_empty() {
            let cj = read_json_file(&p.claude_json)?;
            let cx = codex_cfg(&p).as_deref().map(read_toml_file).transpose()?;
            sqz_missing.extend(sqz_wrap_residue(&cj, cx.as_ref(), &ledger));
        }
    }
    let (sqz_claude, sqz_codex) = sqz_client_flags(&sqz_missing);
    Ok(ContextCompressStatus {
        rtk_version: version("rtk").await,
        rtk_claude: has_hook(&cfg, "PreToolUse", RTK_CLAUDE_CMD),
        rtk_codex: rtk_codex_on(&p.codex),
        codex_present: p.codex.is_dir(),
        sqz_version: version("sqz").await,
        sqz_mcp_version: version(SQZ_BIN).await,
        sqz_enabled: sqz_missing.is_empty(),
        sqz_claude,
        sqz_codex,
        context_mode_version: version("context-mode").await,
        sqz_missing,
    })
}

crate::tauri_command! {
    pub async fn context_compress_status() -> Result<ContextCompressStatus, String> {
        status(aidog_ctx::db()).await
    }
}

crate::tauri_command! {
    /// 一键安装 rtk / sqz（有 brew 用 brew，否则官方 install.sh）。
    pub async fn context_compress_install(tool: String) -> Result<ContextCompressStatus, String> {
        let brew = run_cmd("brew", &["--version"], &[]).await.is_ok();
        let script = install_script(&tool, brew).ok_or_else(|| format!("unknown tool: {tool}"))?;
        run_cmd("sh", &["-c", script], &[]).await?;
        status(aidog_ctx::db()).await
    }
}

/// RTK 按客户端开关的目标侧；只认 `claude_code` / `codex`。
pub(crate) fn rtk_client(client: &str) -> Result<bool, String> {
    match client {
        "claude_code" => Ok(true),
        "codex" => Ok(false),
        other => Err(format!("unknown client: {other}")),
    }
}

/// RTK 双侧开关结果：`status` 照实反映两侧状态；一侧失败时错误单独回传，
/// 不影响另一侧（前端按侧显示）。
#[derive(Serialize, Clone, Debug, Default)]
pub struct RtkSetResult {
    pub status: ContextCompressStatus,
    pub claude_error: Option<String>,
    pub codex_error: Option<String>,
}

async fn rtk_set_claude(db: &Db, on: bool) -> Result<(), String> {
    let mut cfg = load_claude_cfg(db).await;
    if on {
        add_hook(&mut cfg, "PreToolUse", None, RTK_CLAUDE_CMD)?;
    } else {
        remove_hook(&mut cfg, "PreToolUse", RTK_CLAUDE_CMD);
    }
    store_claude_cfg(db, cfg).await
}

async fn rtk_set_codex(db: &Db, on: bool) -> Result<(), String> {
    let codex = Paths::resolve()?.codex;
    let mut rec = load_record(db).await;
    if on {
        if !codex.is_dir() {
            return Err(format!("{} does not exist", codex.display()));
        }
        let before = snapshot(&codex);
        let res = run_cmd("rtk", &["init", "-g", "--codex"], &[("CODEX_HOME", &codex)]).await;
        // 失败也记下已写的部分，关闭时能撤
        record_changes(&mut rec, before, snapshot(&codex));
        store_record(db, &rec).await?;
        res.map(|_| ())
    } else {
        rtk_codex_disable(&codex, &rec)?;
        store_record(db, &RtkCodexRecord::default()).await
    }
}

crate::tauri_command! {
    /// RTK 按客户端开关：`client` = `claude_code`（全局配置 PreToolUse 钩子）或 `codex`（`rtk init -g --codex`）。
    /// 只动所选一侧，另一侧原样保留；返回结构同 `context_compress_rtk_set`（未动的一侧 error 恒为 null）。
    pub async fn context_compress_rtk_set_client(client: String, on: bool) -> Result<RtkSetResult, String> {
        let claude_side = rtk_client(&client)?;
        let db = aidog_ctx::db();
        if on && version("rtk").await.is_none() {
            return Err("rtk is not installed".into());
        }
        let err = if claude_side { rtk_set_claude(db, on).await } else { rtk_set_codex(db, on).await }.err();
        let status = status(db).await?;
        Ok(if claude_side {
            RtkSetResult { status, claude_error: err, codex_error: None }
        } else {
            RtkSetResult { status, claude_error: None, codex_error: err }
        })
    }
}

/// Run both independent writes and return each side's error without cancelling its sibling.
async fn rtk_apply_both<C, D>(claude: C, codex: D) -> (Option<String>, Option<String>)
where
    C: std::future::Future<Output = Result<(), String>>,
    D: std::future::Future<Output = Result<(), String>>,
{
    let (claude, codex) = tokio::join!(claude, codex);
    (claude.err(), codex.err())
}

crate::tauri_command! {
    /// RTK 总开关：开 = Claude Code（全局配置 PreToolUse 钩子）与 Codex（`rtk init -g --codex`）
    /// 两侧同时安装；关 = 两侧同时卸载。一侧失败记录该侧错误并继续另一侧。
    pub async fn context_compress_rtk_set(on: bool) -> Result<RtkSetResult, String> {
        let db = aidog_ctx::db();
        if on && version("rtk").await.is_none() {
            return Err("rtk is not installed".into());
        }
        let (claude_error, codex_error) =
            rtk_apply_both(rtk_set_claude(db, on), rtk_set_codex(db, on)).await;
        let status = status(db).await?;
        Ok(RtkSetResult { status, claude_error, codex_error })
    }
}

crate::tauri_command! {
    /// sqz 总开关：开 = 补齐全部缺项；关 = 撤掉全部 sqz 项（其余钩子 / 服务器不动）。
    pub async fn context_compress_sqz_set(on: bool) -> Result<ContextCompressStatus, String> {
        let db = aidog_ctx::db();
        if on && (version("sqz").await.is_none() || version(SQZ_BIN).await.is_none()) {
            return Err("sqz / sqz-mcp is not installed".into());
        }
        sqz_apply_files_ledger(&Paths::resolve()?, on, db).await?;
        let mut cfg = load_claude_cfg(db).await;
        let (mut ledger, mut hooks_ledger) = load_sqz_ledger(db).await;
        let before = cfg.clone();
        sqz_apply_hooks_ledger(&mut cfg, on, &mut hooks_ledger)?;
        if cfg != before || on {
            store_claude_cfg(db, cfg).await?;
        }
        if on || !ledger.is_empty() || !hooks_ledger.preexisting.is_empty() {
            if !on {
                ledger = SqzLedger::default();
                hooks_ledger = SqzHookLedger::default();
            }
            store_sqz_ledger(db, &ledger, &hooks_ledger).await?;
        }
        status(db).await
    }
}

// ─── 统计（rtk gain / sqz stats 实际接口，聚合口径）─────────────

/// `rtk gain --format json` 的 summary（一手 CLI 输出，2026-11-17 实测）。
#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct RtkGainStats {
    pub total_commands: u64,
    pub total_input: u64,
    pub total_output: u64,
    pub total_saved: u64,
    pub avg_savings_pct: f64,
}

/// `sqz stats --json`（聚合，无 session 参数时默认 agent 全量）。
#[derive(Serialize, Deserialize, Clone, Debug)]
#[serde(rename_all = "camelCase")]
pub struct SqzStats {
    pub total_compressions: u64,
    pub tokens_in: u64,
    pub tokens_out: u64,
    pub tokens_saved: u64,
    pub avg_reduction: f64,
}

/// `rtk gain -d --format json` 的 daily[] 一项（一手 CLI 输出，2026-11-18 实测）。
#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
pub struct RtkDaily {
    pub date: String,
    pub commands: u64,
    pub input_tokens: u64,
    pub output_tokens: u64,
    pub saved_tokens: u64,
    pub savings_pct: f64,
}

/// sqz 的一日。首选 `~/.sqz/sessions.db` 的 `compression_log` 按 UTC 日聚合：
/// used = Σtokens_original、saved = Σ(original − compressed)、compressions = 行数。
/// 回退 `sqz gain --days N` 文本（MM-DD 年份按当天推定）时只有 saved，used / compressions 为 None。
#[derive(Serialize, Deserialize, Clone, Debug, PartialEq)]
pub struct SqzDaily {
    pub date: String,
    pub saved_tokens: u64,
    pub used_tokens: Option<u64>,
    pub compressions: Option<u64>,
}

/// 只读打开 sqz 自己的 SQLite（明文库，不设 key），按日聚合 compression_log。
/// 库不存在 / 表或列缺失 / 查询失败 → None，由调用方回退 `sqz gain` 文本。
fn sqz_daily_from_db(path: &std::path::Path) -> Option<Vec<SqzDaily>> {
    use rusqlite::OpenFlags;
    let conn = rusqlite::Connection::open_with_flags(
        path,
        OpenFlags::SQLITE_OPEN_READ_ONLY | OpenFlags::SQLITE_OPEN_NO_MUTEX,
    )
    .ok()?;
    let mut stmt = conn
        .prepare(
            "SELECT substr(created_at, 1, 10) AS d, SUM(tokens_original), \
             SUM(tokens_original - tokens_compressed), COUNT(*) \
             FROM compression_log GROUP BY d ORDER BY d",
        )
        .ok()?;
    let rows = stmt
        .query_map([], |r| {
            Ok(SqzDaily {
                date: r.get(0)?,
                used_tokens: Some(r.get::<_, i64>(1)?.max(0) as u64),
                saved_tokens: r.get::<_, i64>(2)?.max(0) as u64,
                compressions: Some(r.get::<_, i64>(3)? as u64),
            })
        })
        .ok()?;
    rows.collect::<Result<Vec<_>, _>>().ok()
}

/// context-mode 单份会话统计（`~/.claude/context-mode/sessions/stats-<sessionId>.json`，
/// schemaVersion 2）里用到的字段，其余忽略。`*_lifetime` 是插件写入的全局快照（各份相同）。
#[derive(Serialize, Deserialize, Clone, Debug, Default)]
pub struct ContextModeStatsFile {
    pub total_calls: u64,
    pub kept_out: u64,
    pub total_processed: u64,
    pub tokens_saved: u64,
    pub dollars_saved_session: f64,
    pub tokens_saved_lifetime: u64,
    pub dollars_saved_lifetime: f64,
}

/// context-mode 聚合：压缩比 = Σkept_out ÷ Σtotal_processed；lifetime 取各份快照的最大值。
#[derive(Serialize, Deserialize, Clone, Debug, Default)]
pub struct ContextModeStats {
    pub total_calls: u64,
    pub kept_out: u64,
    pub total_processed: u64,
    pub tokens_saved: u64,
    pub dollars_saved: f64,
    pub tokens_saved_lifetime: u64,
    pub dollars_saved_lifetime: f64,
    pub sessions: u64,
}

/// 会话列表徽标：一份 stats JSON 的压缩比；session_id 取文件名 `stats-<id>.json` 的 `<id>`
/// （与 Claude Code 会话 UUID 一致，其他客户端无此数据）。
#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct ContextModeSessionRatio {
    pub session_id: String,
    pub reduction_pct: f64,
    pub tokens_saved: u64,
    pub total_calls: u64,
}

/// 聚合目录下全部 stats-*.json；目录不存在 / 无一份可解析 → None。
fn context_mode_stats_from_dir(dir: &std::path::Path) -> Option<ContextModeStats> {
    let mut agg = ContextModeStats::default();
    let mut seen = false;
    for entry in std::fs::read_dir(dir).ok()?.flatten() {
        let path = entry.path();
        if path.extension().and_then(|e| e.to_str()) != Some("json") {
            continue;
        }
        let Ok(f) = serde_json::from_str::<ContextModeStatsFile>(&std::fs::read_to_string(&path).ok()?) else {
            continue;
        };
        seen = true;
        agg.sessions += 1;
        agg.total_calls += f.total_calls;
        agg.kept_out += f.kept_out;
        agg.total_processed += f.total_processed;
        agg.tokens_saved += f.tokens_saved;
        agg.dollars_saved += f.dollars_saved_session;
        agg.tokens_saved_lifetime = agg.tokens_saved_lifetime.max(f.tokens_saved_lifetime);
        agg.dollars_saved_lifetime = agg.dollars_saved_lifetime.max(f.dollars_saved_lifetime);
    }
    seen.then_some(agg)
}

/// 逐份读 stats-*.json 出每会话压缩比；目录不存在 → 空数组。
fn context_mode_sessions_from_dir(dir: &std::path::Path) -> Vec<ContextModeSessionRatio> {
    let mut out = Vec::new();
    let Ok(entries) = std::fs::read_dir(dir) else { return out };
    for entry in entries.flatten() {
        let path = entry.path();
        let Some(id) = path
            .file_name()
            .and_then(|n| n.to_str())
            .and_then(|n| n.strip_prefix("stats-"))
            .and_then(|n| n.strip_suffix(".json"))
        else {
            continue;
        };
        let Ok(text) = std::fs::read_to_string(&path) else { continue };
        let Ok(f) = serde_json::from_str::<ContextModeStatsFile>(&text) else { continue };
        let pct = if f.total_processed > 0 { f.kept_out as f64 / f.total_processed as f64 * 100.0 } else { 0.0 };
        out.push(ContextModeSessionRatio {
            session_id: id.to_string(),
            reduction_pct: (pct * 10.0).round() / 10.0,
            tokens_saved: f.tokens_saved,
            total_calls: f.total_calls,
        });
    }
    out.sort_by(|a, b| a.session_id.cmp(&b.session_id));
    out
}

#[derive(Serialize, Deserialize, Clone, Debug, Default)]
#[serde(default)]
pub struct ContextCompressStats {
    pub rtk: Option<RtkGainStats>,
    pub sqz: Option<SqzStats>,
    pub rtk_daily: Vec<RtkDaily>,
    pub sqz_daily: Vec<SqzDaily>,
    pub context_mode: Option<ContextModeStats>,
}

/// 上次成功拉取的统计（整份）+ 拉取时刻 Unix ms；页面打开先显示它，后台再拉新的。
#[derive(Serialize, Deserialize, Clone, Debug)]
pub struct CachedContextCompressStats {
    pub stats: ContextCompressStats,
    pub fetched_at: i64,
}

/// 独立 setting 键：`context_compress` 键是整值覆盖的 ledger，缓存不与它混写。
const STATS_CACHE_KEY: &str = "context_compress_stats_cache";

async fn store_stats_cache(db: &Db, stats: &ContextCompressStats, fetched_at: i64) -> Result<(), String> {
    let v = serde_json::to_value(CachedContextCompressStats { stats: stats.clone(), fetched_at })
        .map_err(|e| e.to_string())?;
    set_setting(db, STATS_CACHE_KEY, v).await
}

/// 缺失 / 无法解析 → None（页面按无缓存走加载态）。
async fn load_stats_cache(db: &Db) -> Option<CachedContextCompressStats> {
    aidog_db::get_setting(db, "global", STATS_CACHE_KEY)
        .await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
}

/// 解析 `rtk gain -d --format json` 的 daily 数组；无效输出返回空（统计缺失不报错）。
fn parse_rtk_daily(out: &str) -> Vec<RtkDaily> {
    serde_json::from_str::<Value>(out)
        .ok()
        .and_then(|v| v.get("daily").cloned())
        .and_then(|d| serde_json::from_value(d).ok())
        .unwrap_or_default()
}

/// 解析 `sqz gain --days N` 文本行 `MM-DD │████│ 123 saved`；年份按 today 推定
/// （晚于今天的月日归上一年）。无法识别的行跳过，不伪造数据。
fn parse_sqz_gain(out: &str, today: chrono::NaiveDate) -> Vec<SqzDaily> {
    use chrono::Datelike;
    let cur = today.year();
    out.lines()
        .filter_map(|line| {
            let parts: Vec<&str> = line.split('│').collect();
            if parts.len() < 3 {
                return None;
            }
            let (m, d) = parts[0].trim().split_once('-')?;
            let (m, d) = (m.parse().ok()?, d.parse().ok()?);
            let saved = parts[2]
                .trim()
                .strip_suffix(" saved")?
                .trim()
                .replace(',', "")
                .parse()
                .ok()?;
            let date = chrono::NaiveDate::from_ymd_opt(cur, m, d)
                .map(|date| if date > today { date.with_year(cur - 1).unwrap_or(date) } else { date })?;
            Some(SqzDaily { date: date.to_string(), saved_tokens: saved, used_tokens: None, compressions: None })
        })
        .collect()
}

/// 解析 `sqz stats --json` 输出；无法解析返回 None（统计缺失不报错）。
fn parse_sqz_stats(out: &str) -> Option<SqzStats> {
    serde_json::from_str(out).ok()
}

/// 解析 `rtk gain --format json` 输出（取 summary）；无法解析返回 None。
fn parse_rtk_gain(out: &str) -> Option<RtkGainStats> {
    serde_json::from_str::<Value>(out)
        .ok()?
        .get("summary")
        .and_then(|s| serde_json::from_value(s.clone()).ok())
}

crate::tauri_command! {
    /// 上下文压缩统计：rtk `gain -d --format json`（summary + 每日明细）+
    /// sqz `stats --json`（聚合）+ 每日：`~/.sqz/sessions.db` 的 compression_log（只读），
    /// 读不到时回退 `sqz gain --days 3650` 文本（仅节省 tokens）。
    /// 工具未装 / 输出解析失败的一侧 summary 为 null、daily 为空，不报错。
    pub async fn context_compress_stats() -> Result<ContextCompressStats, String> {
        let sqz_db = dirs::home_dir().map(|h| h.join(".sqz").join("sessions.db"));
        let ctx_sessions = dirs::home_dir().map(|h| h.join(".claude").join("context-mode").join("sessions"));
        let (rtk_out, sqz_stats_out, sqz_db_daily, ctx_mode) = tokio::join!(
            async { run_cmd("rtk", &["gain", "-d", "--format", "json"], &[]).await.ok() },
            async { run_cmd("sqz", &["stats", "--json"], &[]).await.ok() },
            async {
                let p = sqz_db?;
                tokio::task::spawn_blocking(move || sqz_daily_from_db(&p)).await.ok().flatten()
            },
            async {
                let d = ctx_sessions?;
                tokio::task::spawn_blocking(move || context_mode_stats_from_dir(&d)).await.ok().flatten()
            },
        );
        let sqz_gain_out = match sqz_db_daily {
            Some(_) => None,
            None => run_cmd("sqz", &["gain", "--days", "3650"], &[]).await.ok(),
        };
        let mut stats = ContextCompressStats {
            rtk: rtk_out.as_deref().and_then(parse_rtk_gain),
            sqz: sqz_stats_out.as_deref().and_then(parse_sqz_stats),
            context_mode: ctx_mode,
            ..Default::default()
        };
        if let Some(o) = rtk_out.as_deref() {
            stats.rtk_daily = parse_rtk_daily(o);
        }
        if let Some(d) = sqz_db_daily {
            stats.sqz_daily = d;
        } else if let Some(o) = sqz_gain_out.as_deref() {
            stats.sqz_daily = parse_sqz_gain(o, chrono::Utc::now().date_naive());
        }
        // 缓存写失败不影响本次结果，只是下次打开没有现成数据
        if let Err(e) = store_stats_cache(aidog_ctx::db(), &stats, chrono::Utc::now().timestamp_millis()).await {
            tracing::warn!("context_compress stats cache store failed: {e}");
        }
        Ok(stats)
    }
}

crate::tauri_command! {
    /// 上次成功拉取的统计 + 拉取时刻（Unix ms）；从未拉取过 / 缓存损坏 → null。
    pub async fn context_compress_stats_cached() -> Result<Option<CachedContextCompressStats>, String> {
        Ok(load_stats_cache(aidog_ctx::db()).await)
    }
}

crate::tauri_command! {
    /// 会话列表徽标：逐份 `~/.claude/context-mode/sessions/stats-<sessionId>.json` 出压缩比。
    /// 目录不存在 / 读失败 → 空数组，不报错。
    pub async fn context_mode_sessions() -> Result<Vec<ContextModeSessionRatio>, String> {
        let Some(dir) = dirs::home_dir().map(|h| h.join(".claude").join("context-mode").join("sessions")) else {
            return Ok(Vec::new());
        };
        tokio::task::spawn_blocking(move || context_mode_sessions_from_dir(&dir)).await.map_err(|e| e.to_string())
    }
}

/// 测试专用：rtk / sqz 探测用的空 PATH 目录（进程级一次创建，泄漏复用）。
/// 空目录 = 两个工具恒「未装」，测试不再受宿主机安装状态影响。
#[cfg(test)]
pub(crate) fn test_tool_path() -> Option<String> {
    static DIR: std::sync::OnceLock<PathBuf> = std::sync::OnceLock::new();
    let dir = DIR.get_or_init(|| {
        let d = tempfile::tempdir().expect("create hermetic tool path dir");
        let p = d.path().to_path_buf();
        std::mem::forget(d);
        p
    });
    Some(dir.to_string_lossy().into_owned())
}

#[cfg(test)]
#[path = "test_context_compress.rs"]
mod test_context_compress;
