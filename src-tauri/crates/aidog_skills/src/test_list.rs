use super::*;
use crate::types::{SkillAgent, SkillScope};
use aidog_db::test_support::HomeGuard;
use std::fs;
use std::os::unix::fs::symlink;
use tempfile::TempDir;

/// 构造合法锁文件 JSON 文本（含可选字段）。
fn lock_json(version: i64, skills_body: &str) -> String {
    format!(r#"{{"version":{version},"skills":{skills_body}}}"#)
}

#[test]
fn parse_lock_file_v3_ok() {
    let body = r#"{
        "foo":{"source":"o/r","sourceType":"github","sourceUrl":"https://github.com/o/r.git","skillPath":"skills/foo/SKILL.md","skillFolderHash":"abc","installedAt":"2026-06-01T00:00:00Z","updatedAt":"2026-06-02T00:00:00Z"},
        "bar":{"source":"  ","sourceType":"","pluginName":"plug"}
    }"#;
    let lf = parse_lock_file(&lock_json(3, body)).expect("v3 合法应解析成功");
    assert_eq!(lf.version, 3);
    assert_eq!(lf.skills.len(), 2);
    let foo = lf.skills.get("foo").unwrap();
    assert_eq!(foo.source.as_deref(), Some("o/r"));
    assert_eq!(foo.source_type.as_deref(), Some("github"));
    assert_eq!(foo.skill_folder_hash.as_deref(), Some("abc"));
    assert_eq!(foo.installed_at.as_deref(), Some("2026-06-01T00:00:00Z"));
    let bar = lf.skills.get("bar").unwrap();
    assert!(bar.source.as_deref().unwrap_or("").trim().is_empty()); // 空 source
    assert_eq!(bar.plugin_name.as_deref(), Some("plug"));
}

#[test]
fn parse_lock_file_bad_json_err() {
    assert!(parse_lock_file("not json {{{").is_err());
}

#[test]
fn parse_lock_file_wrong_version_err() {
    // version 2 应被守卫拒（仅支持 v3）。
    let body = r#"{"foo":{"source":"o/r"}}"#;
    assert!(parse_lock_file(&lock_json(2, body)).is_err());
}

#[test]
fn parse_lock_file_missing_version_err() {
    // 缺 version 字段 → 反序列化失败（无 default）。
    let body = r#"{"foo":{"source":"o/r"}}"#;
    assert!(parse_lock_file(&format!(r#"{{"skills":{body}}}"#)).is_err());
}

#[test]
fn build_skill_infos_emits_all_fields_and_filters_empty() {
    let body = r#"{
        "alpha":{"source":"o/r","sourceType":"github","sourceUrl":"https://github.com/o/r.git","skillFolderHash":"h1","pluginName":"plug","installedAt":"2026-01-01T00:00:00Z","updatedAt":"2026-02-01T00:00:00Z"},
        "beta":{"source":"  ","sourceType":""}
    }"#;
    let lf = parse_lock_file(&lock_json(3, body)).unwrap();
    let scope = SkillScope::Project {
        // tempdir 路径随便给（不真读 fs，build_skill_infos 只拼字符串路径）。
        path: "/tmp/nonexistent-test-project".to_string(),
    };
    let items = build_skill_infos(lf, &scope);
    assert_eq!(items.len(), 2);
    // name 按 sort 排（调用方排，这里顺序未定，逐个找）。
    let alpha = items.iter().find(|s| s.name == "alpha").unwrap();
    assert_eq!(alpha.source.as_deref(), Some("o/r"));
    assert_eq!(alpha.source_type.as_deref(), Some("github"));
    assert_eq!(
        alpha.source_url.as_deref(),
        Some("https://github.com/o/r.git")
    );
    assert_eq!(alpha.skill_folder_hash.as_deref(), Some("h1"));
    assert_eq!(alpha.plugin_name.as_deref(), Some("plug"));
    assert_eq!(alpha.installed_at.as_deref(), Some("2026-01-01T00:00:00Z"));
    assert_eq!(alpha.updated_at.as_deref(), Some("2026-02-01T00:00:00Z"));
    // project scope 未创建本地 symlink → enabled_agents 应为空。
    assert!(alpha.enabled_agents.is_empty());
    // installed_path 应含 .agents/skills/<name>。
    assert!(
        alpha
            .installed_path
            .as_deref()
            .unwrap()
            .ends_with("/.agents/skills/alpha")
    );

    // beta 空/whitespace source/sourceType → 这些字段过滤为 None。
    let beta = items.iter().find(|s| s.name == "beta").unwrap();
    assert!(beta.source.is_none());
    assert!(beta.source_type.is_none());
    assert!(beta.plugin_name.is_none());
    assert!(beta.installed_at.is_none());
}

#[test]
fn list_installed_reads_lockfile_and_detects_symlinks_global() {
    // 真 fs fixture：tempdir 作 HOME，~/.agents/.skill-lock.json + ~/.agents/skills/<n>/SKILL.md
    // + ~/.claude/skills/<n> symlink + ~/.codex/skills/<n> symlink。
    // HomeGuard 串行化（持 ENV_LOCK）+ Drop 还原 HOME/CLAUDE_CONFIG_DIR/CODEX_HOME。
    let g = HomeGuard::new();
    let home_path = g.home();

    let agents_dir = home_path.join(".agents");
    let skills_dir = agents_dir.join("skills");
    fs::create_dir_all(&skills_dir).unwrap();
    // 规范存储 alpha + beta（带 SKILL.md frontmatter description）。
    for name in ["alpha", "beta"] {
        let d = skills_dir.join(name);
        fs::create_dir_all(&d).unwrap();
        fs::write(
            d.join("SKILL.md"),
            format!("---\nname: {name}\ndescription: Desc for {name}\n---\nbody\n"),
        )
        .unwrap();
    }
    // alpha 启用 claude + codex（建 symlink），beta 仅 claude。
    let claude_skills = home_path.join(".claude").join("skills");
    let codex_skills = home_path.join(".codex").join("skills");
    fs::create_dir_all(&claude_skills).unwrap();
    fs::create_dir_all(&codex_skills).unwrap();
    symlink(skills_dir.join("alpha"), claude_skills.join("alpha")).unwrap();
    symlink(skills_dir.join("alpha"), codex_skills.join("alpha")).unwrap();
    symlink(skills_dir.join("beta"), claude_skills.join("beta")).unwrap();
    // codex/beta 不建 → codex 未启用。

    // 锁文件：仅 alpha + beta 条目。
    let lock_body = r#"{
        "alpha":{"source":"o/r"},
        "beta":{"source":"p/q"}
    }"#;
    fs::write(agents_dir.join(".skill-lock.json"), lock_json(3, lock_body)).unwrap();

    let (items, ok) = list_installed(&SkillScope::Global, None);
    assert!(ok);
    assert_eq!(items.len(), 2);
    let alpha = items.iter().find(|s| s.name == "alpha").unwrap();
    assert_eq!(
        alpha.enabled_agents,
        vec![SkillAgent::Claude, SkillAgent::Codex]
    );
    assert_eq!(alpha.source.as_deref(), Some("o/r"));
    assert_eq!(alpha.description.as_deref(), Some("Desc for alpha"));
    let beta = items.iter().find(|s| s.name == "beta").unwrap();
    assert_eq!(beta.enabled_agents, vec![SkillAgent::Claude]);
}

#[test]
fn list_installed_missing_lockfile_returns_empty_ok_global() {
    // 锁文件不存在 = 真空（非失败），返 ok=true + 空 vec。
    let _g = HomeGuard::new();
    let (items, ok) = list_installed(&SkillScope::Global, None);
    assert!(ok);
    assert!(items.is_empty());
}

#[test]
fn list_installed_bad_lockfile_returns_not_ok_global() {
    let g = HomeGuard::new();
    let agents_dir = g.home().join(".agents");
    fs::create_dir_all(&agents_dir).unwrap();
    fs::write(agents_dir.join(".skill-lock.json"), "not json {{{").unwrap();
    let (items, ok) = list_installed(&SkillScope::Global, None);
    assert!(!ok);
    assert!(items.is_empty());
}

#[test]
fn list_installed_wrong_version_returns_not_ok_global() {
    let g = HomeGuard::new();
    let agents_dir = g.home().join(".agents");
    fs::create_dir_all(&agents_dir).unwrap();
    fs::write(
        agents_dir.join(".skill-lock.json"),
        r#"{"version":99,"skills":{}}"#,
    )
    .unwrap();
    let (items, ok) = list_installed(&SkillScope::Global, None);
    assert!(!ok);
    assert!(items.is_empty());
}

#[test]
fn list_installed_project_scope_reads_project_lockfile() {
    // project scope 用 <project>/.agents/.skill-lock.json，不读 HOME（无 env 改动）。
    let project = TempDir::new().unwrap();
    let agents_dir = project.path().join(".agents");
    let skills_dir = agents_dir.join("skills");
    fs::create_dir_all(&skills_dir).unwrap();
    let foo = skills_dir.join("foo");
    fs::create_dir_all(&foo).unwrap();
    fs::write(foo.join("SKILL.md"), "---\nname: foo\n---\nbody\n").unwrap();
    fs::write(
        agents_dir.join(".skill-lock.json"),
        lock_json(3, r#"{"foo":{"source":"o/r"}}"#),
    )
    .unwrap();
    let scope = SkillScope::Project {
        path: project.path().to_string_lossy().into_owned(),
    };
    let (items, ok) = list_installed(&scope, None);
    assert!(ok);
    assert_eq!(items.len(), 1);
    assert_eq!(items[0].name, "foo");
    assert_eq!(items[0].source.as_deref(), Some("o/r"));
}

#[test]
fn frontmatter_description_plain() {
    let md = "---\nname: foo\ndescription: A great skill for stuff.\n---\nbody\n";
    assert_eq!(
        parse_skill_description_from_frontmatter(md).as_deref(),
        Some("A great skill for stuff.")
    );
}

#[test]
fn frontmatter_description_quoted() {
    let md = "---\nname: foo\ndescription: \"Quoted desc\"\n---\n";
    assert_eq!(
        parse_skill_description_from_frontmatter(md).as_deref(),
        Some("Quoted desc")
    );
}

#[test]
fn frontmatter_description_single_quoted() {
    let md = "---\ndescription: 'single'\n---\n";
    assert_eq!(
        parse_skill_description_from_frontmatter(md).as_deref(),
        Some("single")
    );
}

#[test]
fn frontmatter_no_frontmatter() {
    let md = "just plain markdown\nno frontmatter\n";
    assert!(parse_skill_description_from_frontmatter(md).is_none());
}

#[test]
fn frontmatter_no_description_field() {
    let md = "---\nname: foo\n---\nbody\n";
    assert!(parse_skill_description_from_frontmatter(md).is_none());
}

#[test]
fn frontmatter_empty_description() {
    let md = "---\ndescription: \"\"\n---\n";
    assert!(parse_skill_description_from_frontmatter(md).is_none());
}

#[test]
fn frontmatter_desc_only_inside_frontmatter() {
    // description 行在正文 (非 frontmatter) 不应被解析。
    let md = "---\nname: foo\n---\ndescription: fake in body\n";
    assert!(parse_skill_description_from_frontmatter(md).is_none());
}

#[test]
fn is_skill_enabled_for_agent_path_traversal_guard() {
    // 路径遍历输入被拒（不会去查 ~/.claude/skills/../etc）。
    let enabled = is_skill_enabled_for_agent("../etc", SkillAgent::Claude, &SkillScope::Global);
    assert!(!enabled);
    let enabled = is_skill_enabled_for_agent("a/b", SkillAgent::Claude, &SkillScope::Global);
    assert!(!enabled);
}

#[test]
fn agent_global_skills_dir_respects_env_override() {
    // CLAUDE_CONFIG_DIR / CODEX_HOME 优先于 HOME 推导。
    // HomeGuard 持 ENV_LOCK 串行；scoped_var 在其之上覆盖单 env，Drop 顺序：scoped_var 先还回 HomeGuard 值，HomeGuard 最后还回原值。
    let _g = HomeGuard::new();
    let tmp = TempDir::new().unwrap();
    let _env_claude = scoped_var("CLAUDE_CONFIG_DIR", tmp.path().join("custom-claude"));
    let d = agent_global_skills_dir(SkillAgent::Claude).unwrap();
    assert!(d.ends_with("custom-claude/skills"));

    let _env_codex = scoped_var("CODEX_HOME", tmp.path().join("custom-codex"));
    let d = agent_global_skills_dir(SkillAgent::Codex).unwrap();
    assert!(d.ends_with("custom-codex/skills"));
}

/// 辅助：scoped env var（Drop 时还原），用于单测试内 env 切换。
struct ScopedVar {
    key: &'static str,
    prev: Option<String>,
}
fn scoped_var(key: &'static str, value: std::path::PathBuf) -> ScopedVar {
    let prev = std::env::var(key).ok();
    unsafe { std::env::set_var(key, value) };
    ScopedVar { key, prev }
}
impl Drop for ScopedVar {
    fn drop(&mut self) {
        unsafe {
            match &self.prev {
                Some(v) => std::env::set_var(self.key, v),
                None => std::env::remove_var(self.key),
            }
        }
    }
}

// ═══ 合并自 aidog_skills/src/test_types.rs（原 super = crate::types） ═══
#[cfg(test)]
mod merged_from_types {
use crate::types::*;

#[test]
fn agent_slug() {
    // 关键修正：claude slug 必须 "claude-code"（旧值 "claude" 是错的）。
    assert_eq!(SkillAgent::Claude.cli_slug(), "claude-code");
    assert_eq!(SkillAgent::Codex.cli_slug(), "codex");
}

#[test]
fn cache_key_global_and_project_distinct() {
    assert_eq!(SkillScope::Global.cache_key(), "global");
    let p = SkillScope::Project {
        path: "/proj/a".to_string(),
    };
    assert_eq!(p.cache_key(), "project:/proj/a");
    // 不同项目 path 不串。
    let q = SkillScope::Project {
        path: "/proj/b".to_string(),
    };
    assert_ne!(p.cache_key(), q.cache_key());
    // global ≠ 任意 project。
    assert_ne!(SkillScope::Global.cache_key(), p.cache_key());
}

#[test]
fn cache_key_trims_project_path() {
    let p = SkillScope::Project {
        path: "  /proj/a  ".to_string(),
    };
    assert_eq!(p.cache_key(), "project:/proj/a");
}
}

// ═══ 合并自 aidog_skills/src/test_detail.rs（原 super = crate::detail） ═══
#[cfg(test)]
mod merged_from_detail {
use crate::detail::*;

#[test]
fn read_file_rejects_traversal() {
    let tmp = std::env::temp_dir().join("aidog_skill_read_test");
    let _ = std::fs::create_dir_all(&tmp);
    let _ = std::fs::write(tmp.join("SKILL.md"), "# skill\n");
    let path = tmp.to_string_lossy().to_string();
    // `..` 段 → 拒。
    assert!(read_file(&path, "../etc/passwd").is_err());
    assert!(read_file(&path, "sub/../../etc/passwd").is_err());
    // 绝对路径 → 拒。
    assert!(read_file(&path, "/etc/passwd").is_err());
    // 空 → 拒。
    assert!(read_file(&path, "").is_err());
    // 正常相对文件 → 成功。
    let r = read_file(&path, "SKILL.md").unwrap();
    assert_eq!(r.content.as_deref(), Some("# skill\n"));
    assert!(!r.truncated);
    let _ = std::fs::remove_dir_all(&tmp);
}

#[test]
fn detail_lists_files_skill_md_first() {
    let tmp = std::env::temp_dir().join("aidog_skill_detail_test");
    let _ = std::fs::remove_dir_all(&tmp);
    let _ = std::fs::create_dir_all(tmp.join("references"));
    std::fs::write(tmp.join("SKILL.md"), "# t\n").unwrap();
    std::fs::write(tmp.join("README.md"), "readme").unwrap();
    std::fs::write(tmp.join("references/x.md"), "x").unwrap();
    let d = detail(&tmp.to_string_lossy()).unwrap();
    assert_eq!(d.files[0].rel_path, "SKILL.md");
    assert!(d.files.iter().any(|f| f.rel_path == "references/x.md"));
    assert!(d.files.iter().any(|f| f.rel_path == "README.md"));
    let _ = std::fs::remove_dir_all(&tmp);
}
}

// ── T0c：gemini-cli / opencode ──

#[test]
fn skill_agent_serde_names_and_cli_slugs() {
    assert_eq!(serde_json::to_string(&SkillAgent::GeminiCli).unwrap(), "\"gemini-cli\"");
    assert_eq!(serde_json::to_string(&SkillAgent::OpenCode).unwrap(), "\"opencode\"");
    assert_eq!(serde_json::from_str::<SkillAgent>("\"gemini-cli\"").unwrap(), SkillAgent::GeminiCli);
    assert_eq!(serde_json::from_str::<SkillAgent>("\"claude\"").unwrap(), SkillAgent::Claude);
    assert_eq!(SkillAgent::GeminiCli.cli_slug(), "gemini-cli");
    assert_eq!(SkillAgent::OpenCode.cli_slug(), "opencode");
}

#[test]
fn global_enable_probe_covers_gemini_and_opencode_dirs() {
    let g = HomeGuard::new();
    let home = g.home().to_path_buf();
    for d in [".gemini/skills/s1", ".config/opencode/skills/s1"] {
        fs::create_dir_all(home.join(d)).unwrap();
    }
    assert!(is_skill_enabled_for_agent("s1", SkillAgent::GeminiCli, &SkillScope::Global));
    assert!(is_skill_enabled_for_agent("s1", SkillAgent::OpenCode, &SkillScope::Global));
    assert!(!is_skill_enabled_for_agent("s1", SkillAgent::Claude, &SkillScope::Global));
}
