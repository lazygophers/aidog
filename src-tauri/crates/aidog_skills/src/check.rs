//! 更新检查：`npx skills check [-g]`（只读，需联网读各来源仓库）。
//!
//! 实测输出（skills CLI，2026-12-09 本机）：来源里有尚未装的新 skill 时打印
//! `  N new skill(s) available from this source: a, b, c`；已装 skill 有新版本时的行格式
//! 本机未能取到样例（命令在 170 秒内未跑完），解析按「行里含 update 字样、行首为 skill 名」的宽松规则，
//! 见 [`parse_check_output`]；原始输出整段随结果返回，前端不依赖解析也能展示。

use super::npx::{apply_scope, run_npx_in_scope};
use super::types::{SkillScope, SkillsOpResult, SkillsUpdateCheck};

/// `check [-g]` 命令 args（纯函数，便于断言，不真跑 npx）。
pub(super) fn check_args(scope: &SkillScope) -> Vec<String> {
    let mut args = vec!["check".to_string()];
    apply_scope(&mut args, scope);
    args
}

fn strip_ansi(s: &str) -> String {
    let mut out = String::with_capacity(s.len());
    let mut chars = s.chars().peekable();
    while let Some(c) = chars.next() {
        if c == '\u{1b}' && chars.peek() == Some(&'[') {
            for n in chars.by_ref() {
                if n.is_ascii_alphabetic() {
                    break;
                }
            }
        } else {
            out.push(c);
        }
    }
    out
}

/// 解析 `skills check` 输出 → (有新版本的已装 skill 名, 来源里可新装的 skill 名)。
/// - 新装：`N new skill(s) available from this source: a, b`（实测格式）。
/// - 有更新：含 `update` / `outdated` 字样且不含 `new skill` 的行，取行首去掉 `-` `•` `✓` `*` 与空白后的第一个词。
pub fn parse_check_output(out: &str) -> (Vec<String>, Vec<String>) {
    let mut updates = Vec::new();
    let mut fresh = Vec::new();
    for raw in strip_ansi(out).lines() {
        let line = raw.trim();
        if let Some((head, names)) = line.split_once(':')
            && head.contains("new skill(s) available")
        {
            fresh.extend(names.split(',').map(|n| n.trim().to_string()).filter(|n| !n.is_empty()));
            continue;
        }
        let low = line.to_ascii_lowercase();
        if (low.contains("update") || low.contains("outdated"))
            && !low.contains("new skill")
            && !low.starts_with("checking")
            && !low.starts_with("to ")
        {
            let first = line
                .trim_start_matches(|c: char| matches!(c, '-' | '•' | '✓' | '*' | '·') || c.is_whitespace())
                .split_whitespace()
                .next()
                .unwrap_or("");
            if !first.is_empty() && !updates.iter().any(|u| u == first) {
                updates.push(first.to_string());
            }
        }
    }
    (updates, fresh)
}

/// 检查更新；`run` 注入执行器（生产 = `run_npx_in_scope`，测试 = 假执行器，禁真实联网）。
pub(super) fn check_updates_with(
    scope: &SkillScope,
    run: impl Fn(&[String]) -> SkillsOpResult,
) -> SkillsUpdateCheck {
    let res = run(&check_args(scope));
    let (updates, new_available) = parse_check_output(&res.stdout);
    SkillsUpdateCheck { ok: res.success, updates, new_available, raw: res.stdout, error: res.stderr }
}

/// 检查已装 skills 是否有可更新项：`npx skills check [-g]`。尊重上游代理。
pub fn check_updates(scope: &SkillScope, proxy_url: Option<&str>) -> SkillsUpdateCheck {
    check_updates_with(scope, |args| run_npx_in_scope(args, scope, proxy_url))
}

#[cfg(test)]
#[path = "test_check.rs"]
mod test_check;
