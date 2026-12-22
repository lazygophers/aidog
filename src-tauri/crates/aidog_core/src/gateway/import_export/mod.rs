//! 导入导出子系统。
//!
//! 把 aidog 的可配置数据（platform / group / group_platform / setting / codex / claude-code
//! settings / skills / mcp / middleware / model_price）序列化为加密单文件 `.aidogx`，
//! 供用户跨机器迁移。文件密钥经字节混淆隐藏在头部，程序可重组、人眼无法分辨。
//! `SCOPE_MODEL_PRICE`：collect 只导已同步进 DB 的裸行（collect.rs 票 13-K 注），apply
//! 兼容旧备份的 model_price 行静默迁移（apply/mod.rs 旧备份注）。
//!
//! 模块：
//! - [`container`]：`.aidogx` 二进制格式加解密。
//! - [`collect`]：导出 — 从 db + 文件系统收集各 scope 数据 → payload。
//! - [`apply`]：导入 — payload → db 写入 + 文件回写 + 冲突检测。
//! - [`skills_sync`]：skills 自动化（npx add/enable/disable）。
//! - [`ccswitch`]：cc-switch 本地配置（SQLite / 旧 JSON）异源导入 → [`CcProvider`] 中间表示。
//! - [`sub2api`]：sub2api 管理后台导出 JSON 异源导入 → [`Sub2ApiAccount`] DTO。

pub mod apply;
pub mod ccswitch;
pub mod collect;
pub mod container;
pub mod skills_sync;
pub mod sub2api;

pub use ccswitch::{CcswitchDetection, CcswitchReadResult};
pub use container::{decrypt, encrypt};
pub use sub2api::Sub2ApiReadResult;

#[cfg(test)]
#[path = "test_collect.rs"]
mod test_collect;

use serde::{Deserialize, Serialize};

/// 导出 / 导入范围标识（前端勾选框 value 与此后端枚举字符串一致）。
pub const SCOPE_PLATFORM: &str = "platform";
pub const SCOPE_GROUP: &str = "group";
pub const SCOPE_GROUP_PLATFORM: &str = "group_platform";
pub const SCOPE_SETTING: &str = "setting";
pub const SCOPE_CODEX: &str = "codex";
pub const SCOPE_CLAUDE_CODE: &str = "claude_code";
pub const SCOPE_SKILLS: &str = "skills";
pub const SCOPE_MCP: &str = "mcp";
pub const SCOPE_MIDDLEWARE: &str = "middleware";
pub const SCOPE_MODEL_PRICE: &str = "model_price";

/// 不随备份走的内部设置：内置工作台开关只经 workbench_enabled_set 改写；
/// 'plugin'/'auto_update_default_on' 是数据库升级的一次性标记行，每个库都有。
/// 导出不收、导入预览不报冲突、导入不写回。
pub(crate) fn is_internal_setting(scope: &str, key: &str) -> bool {
    (scope == "global" && (key == "workbench_enabled" || key.starts_with("workbench_enabled_")))
        || (scope == "plugin" && key == "auto_update_default_on")
}

/// 命名文本对（group name → 文件内容）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct NamedText {
    pub name: String,
    pub text: String,
}

/// 容器 manifest（元数据 + 完整性校验）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Manifest {
    pub format_version: u32,
    pub aidog_version: String,
    pub created_at: String,
    pub source_machine: String,
    pub scopes: Vec<String>,
    /// SHA256(明文 payload JSON，本字段置空时算)。解密后必比对。
    pub checksum: String,
}

/// 完整 payload（明文 JSON，加密前）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct Payload {
    pub manifest: Manifest,
    #[serde(default)]
    pub platform: Vec<serde_json::Value>,
    #[serde(default)]
    pub group: Vec<serde_json::Value>,
    /// (group_key, platform_name) — 按名称存，跨机迁移友好。
    #[serde(default)]
    pub group_platform: Vec<[String; 2]>,
    /// (scope, key, value_json) — setting 表原始行。
    #[serde(default)]
    pub setting: Vec<[String; 3]>,
    /// `~/.codex/config.toml` 文本（None = 源机不存在）。
    #[serde(default)]
    pub codex_global: Option<String>,
    /// `{group}.config.toml` 各 profile。
    #[serde(default)]
    pub codex_profiles: Vec<NamedText>,
    /// `~/.claude/settings.json` 文本（None = 源机不存在）。
    #[serde(default)]
    pub claude_code_global: Option<String>,
    /// `~/.aidog/settings.{group}.json` 各 group。
    #[serde(default)]
    pub claude_code_group_settings: Vec<NamedText>,
    #[serde(default)]
    pub skills: Vec<skills_sync::SkillExportEntry>,
    /// `mcp_server` 表原始行（含敏感 env/headers JSON）。
    #[serde(default)]
    pub mcp: Vec<serde_json::Value>,
    /// `middleware_rule` 表原始行。
    #[serde(default)]
    pub middleware: Vec<serde_json::Value>,
    /// `model_entry` 表完整行（`price_data` 全量）。字段名与 scope 字符串沿用
    /// 历史的 `model_price`（前端勾选框 value 不变），行形状自票 T4 起是 `ModelEntry`：
    /// 旧备份里的 `model_price` 行没有 `platform_code`，导入时静默跳过。
    #[serde(default)]
    pub model_price: Vec<serde_json::Value>,
}

impl Payload {
    /// payload 是否带显示币种 setting（导入走原始 SQL 写库，不经 display_currency_set，需调用方补发事件）。
    pub fn touches_display_currency(&self) -> bool {
        use aidog_db::currency::{DISPLAY_KEY, DISPLAY_SCOPE};
        self.setting.iter().any(|[s, k, _]| s == DISPLAY_SCOPE && k == DISPLAY_KEY)
    }

    /// 序列化为 JSON 字节并填 manifest.checksum（SHA256 over 自身 checksum 置空版）。
    pub fn serialize_with_checksum(&mut self) -> Result<Vec<u8>, String> {
        self.manifest.checksum.clear();
        let bytes = serde_json::to_vec(self).map_err(|e| format!("serialize payload: {e}"))?;
        let hash = container::sha256_hex(&bytes);
        self.manifest.checksum = hash;
        // 再次序列化（checksum 已填）。
        serde_json::to_vec(self).map_err(|e| format!("serialize payload (final): {e}"))
    }

    /// 从 JSON 字节解析并校验 checksum。
    pub fn from_bytes_verified(bytes: &[u8]) -> Result<Self, String> {
        let mut payload: Payload =
            serde_json::from_slice(bytes).map_err(|e| format!("parse payload: {e}"))?;
        let stored = payload.manifest.checksum.clone();
        payload.manifest.checksum.clear();
        let rebytes =
            serde_json::to_vec(&payload).map_err(|e| format!("reserialize for checksum: {e}"))?;
        let calc = container::sha256_hex(&rebytes);
        if stored != calc {
            return Err(format!(
                "checksum mismatch: stored {stored} != calculated {calc}"
            ));
        }
        payload.manifest.checksum = stored;
        Ok(payload)
    }
}

/// 冲突项（前端弹窗逐项决策用）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ConflictItem {
    pub scope: String,
    /// 唯一键：platform/group=名称；setting=scope:key；
    /// codex/claude_code 文件=文件名。
    pub key: String,
    pub existing_summary: String,
    pub incoming_summary: String,
}

/// 单个可导入条目（前端逐项勾选用）。
///
/// `scope` + `key` 组合唯一标识一条可导入数据；`apply` 时按 (scope, key) 白名单过滤。
/// 各 scope 的 key 约定（与 apply 迭代时构造的键严格一致）：
/// - platform: `idx:<N>`（platform.name 非唯一，用 payload 数组下标作稳定标识）
/// - group: group_key（fallback name）
/// - group_platform: `<g_name>::<p_name>`
/// - setting: `<scope>:<key>`
/// - codex: `codex_global` | `codex_profile:<name>`
/// - claude_code: `claude_code_global` | `claude_code_group:<name>`
/// - skills: skill name
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ImportItem {
    pub scope: String,
    pub key: String,
    /// 人类可读标签（平台名 / 分组名 / 设置键 / 文件名）。
    pub label: String,
    /// 是否与现有数据冲突（前端把冲突项关联到 conflicts 决策子流程）。
    pub conflict: bool,
}

/// 导入预览（解密后返回前端，供冲突弹窗收集决策）。
#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ImportPreview {
    pub manifest: Manifest,
    pub scopes: Vec<String>,
    pub conflicts: Vec<ConflictItem>,
    /// 各 scope 待导入条目数（信息展示用）。
    pub counts: std::collections::BTreeMap<String, usize>,
    /// 全部可导入条目（按 scope 分组前端逐项勾选）。
    #[serde(default)]
    pub items: Vec<ImportItem>,
}

/// 选中条目白名单（apply 时传入）：仅 (scope, key) 命中的条目被导入。
/// `None` = 不过滤（导入全部，旧行为；ccswitch / sub2api 异源路径用）。
pub type Selection = std::collections::BTreeSet<(String, String)>;

/// 单条冲突决策。
#[derive(Debug, Clone, Serialize, Deserialize)]
#[serde(tag = "kind", rename_all = "snake_case")]
pub enum Decision {
    Overwrite,
    Skip,
    Rename { new_key: String },
}

#[derive(Debug, Clone, Serialize, Deserialize)]
pub struct ConflictDecision {
    pub scope: String,
    pub key: String,
    pub decision: Decision,
}

/// 导入结果报告。
#[derive(Debug, Clone, Default, Serialize, Deserialize)]
pub struct ImportReport {
    pub applied: std::collections::BTreeMap<String, usize>,
    pub skipped: std::collections::BTreeMap<String, usize>,
    pub errors: Vec<String>,
}
