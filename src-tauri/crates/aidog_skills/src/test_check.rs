use super::*;

#[test]
fn check_args_global_adds_g_project_does_not() {
    assert_eq!(check_args(&SkillScope::Global), ["check", "-g"]);
    assert_eq!(check_args(&SkillScope::Project { path: "/p".into() }), ["check"]);
}

#[test]
fn parse_new_skills_line_observed_format() {
    let out = "Checking for skill updates…\n\nFetching 1 source…\nChecking skills from source: https://x.example/skills\n  18 new skill(s) available from this source: lark-a, lark-b\n    To install: npx skills add https://x.example/skills --skill lark-a lark-b -g\n";
    let (updates, fresh) = parse_check_output(out);
    assert!(updates.is_empty(), "新装行不算更新: {updates:?}");
    assert_eq!(fresh, ["lark-a", "lark-b"]);
}

#[test]
fn parse_update_lines_strips_ansi_and_dedups() {
    let out = "\u{1b}[32m✓\u{1b}[0m my-skill  update available (abc -> def)\n- other  outdated\n- my-skill update available\n";
    let (updates, _) = parse_check_output(out);
    assert_eq!(updates, ["my-skill", "other"]);
}

#[test]
fn check_updates_with_fake_runner_never_touches_network() {
    let r = check_updates_with(&SkillScope::Global, |args| {
        assert_eq!(args, ["check", "-g"]);
        SkillsOpResult { success: true, stdout: "- a update available\n".into(), stderr: String::new() }
    });
    assert!(r.ok);
    assert_eq!(r.updates, ["a"]);
    let r = check_updates_with(&SkillScope::Global, |_| SkillsOpResult { success: false, stdout: String::new(), stderr: "boom".into() });
    assert!(!r.ok && r.updates.is_empty());
    assert_eq!(r.error, "boom");
}
