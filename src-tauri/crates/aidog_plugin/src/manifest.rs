//! manifest 解析与校验：宿主枚举词表 + 字段级业务错误。
//!
//! 词表（宿主枚举，词表外装前拒绝）：
//! - kind：`platform` / `middleware`
//! - badge slot：`platform_card` / `group_card`
//! - panel slot：`platform_detail`
//! - setting type：`string` / `number` / `boolean` / `select`
//!
//! ui{} 经 serde `deny_unknown_fields` 硬拒未知键——component / entry 等代码入口
//! 字段在格式层就不存在（前端零脚本注入的契约保障）。

use std::collections::BTreeMap;

use serde::{Deserialize, Serialize};

use crate::PluginError;

pub const KINDS: &[&str] = &["platform", "middleware"];
pub const BADGE_SLOTS: &[&str] = &["platform_card", "group_card"];
pub const PANEL_SLOTS: &[&str] = &["platform_detail"];
pub const FIELD_TYPES: &[&str] = &["string", "number", "boolean", "select"];

/// 插件类型（kind 词表）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum PluginKind {
    Platform,
    Middleware,
}

impl PluginKind {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::Platform => "platform",
            Self::Middleware => "middleware",
        }
    }
}

/// ui{} 内 badge 挂载槽位词表。
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum BadgeSlot {
    PlatformCard,
    GroupCard,
}

impl BadgeSlot {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::PlatformCard => "platform_card",
            Self::GroupCard => "group_card",
        }
    }
}

/// ui{} 内 panel 挂载槽位词表。
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum PanelSlot {
    PlatformDetail,
}

impl PanelSlot {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::PlatformDetail => "platform_detail",
        }
    }
}

/// ui.settings 字段类型词表（字段描述即小 schema，前端据此生成表单）。
#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
pub enum FieldType {
    String,
    Number,
    Boolean,
    Select,
}

impl FieldType {
    pub fn as_str(&self) -> &'static str {
        match self {
            Self::String => "string",
            Self::Number => "number",
            Self::Boolean => "boolean",
            Self::Select => "select",
        }
    }
}

/// 宿主引擎版本要求（engines 五件之一；只认 `aidog` 一个引擎键）。
#[derive(Debug, Clone, PartialEq)]
pub struct EngineReqs {
    pub aidog: semver::VersionReq,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Badge {
    pub slot: BadgeSlot,
    pub label: String,
    pub color: Option<String>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct SettingField {
    pub key: String,
    pub r#type: FieldType,
    pub label: String,
    /// `type: select` 必填且非空；其余类型必须为空。
    pub options: Vec<String>,
}

#[derive(Debug, Clone, PartialEq)]
pub struct Panel {
    pub slot: PanelSlot,
}

/// 声明式展示段。禁 component / entry 代码入口字段。
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Ui {
    pub badges: Vec<Badge>,
    pub settings: Vec<SettingField>,
    pub panels: Vec<Panel>,
    /// locale（如 `zh-Hans`）→ 文案 key → 文本。
    pub locales: BTreeMap<String, BTreeMap<String, String>>,
    /// simpleicons slug。
    pub logo: Option<String>,
    pub color: Option<String>,
}

/// 通过校验的插件 manifest（全部字段解析完成）。
#[derive(Debug, Clone, PartialEq)]
pub struct Manifest {
    pub name: String,
    pub version: semver::Version,
    pub author: String,
    pub description: String,
    pub engines: EngineReqs,
    pub kind: PluginKind,
    pub permissions: Vec<String>,
    pub ui: Ui,
}

// ── 原始结构（serde 边界）：slot / type 留 String 以便校验层报出精确字段路径 ──

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawManifest {
    name: String,
    version: String,
    author: String,
    description: String,
    engines: RawEngines,
    kind: String,
    permissions: Vec<String>,
    ui: RawUi,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawEngines {
    aidog: String,
}

#[derive(Serialize, Deserialize, Default)]
#[serde(deny_unknown_fields, default)]
struct RawUi {
    badges: Vec<RawBadge>,
    settings: Vec<RawSetting>,
    panels: Vec<RawPanel>,
    locales: BTreeMap<String, BTreeMap<String, String>>,
    logo: Option<String>,
    color: Option<String>,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawBadge {
    slot: String,
    label: String,
    color: Option<String>,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawSetting {
    key: String,
    r#type: String,
    label: String,
    #[serde(default)]
    options: Vec<String>,
}

#[derive(Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
struct RawPanel {
    slot: String,
}

fn invalid(field: &str, message: String) -> PluginError {
    PluginError::Invalid {
        field: field.to_string(),
        message,
    }
}

fn parse_vocab<T>(
    value: &str,
    vocab: &[&str],
    field: &str,
    map: impl Fn(&str) -> Option<T>,
) -> Result<T, PluginError> {
    map(value).ok_or_else(|| {
        invalid(
            field,
            format!("unknown value \"{value}\" (expected one of: {})", vocab.join(", ")),
        )
    })
}

fn check_non_empty(value: &str, field: &str) -> Result<(), PluginError> {
    if value.trim().is_empty() {
        Err(invalid(field, "must be non-empty".to_string()))
    } else {
        Ok(())
    }
}

/// 解析 + 全量校验 manifest JSON 文本。serde 层错误（缺字段 / 未知字段 / 类型错）
/// 原样入 `ManifestIo`/`Invalid` 消息，自带字段名与行列号。
pub(crate) fn parse_manifest(json: &str) -> Result<Manifest, PluginError> {
    let raw: RawManifest = serde_json::from_str(json)
        .map_err(|e| PluginError::Invalid {
            field: "manifest".to_string(),
            message: e.to_string(),
        })?;

    check_non_empty(&raw.name, "manifest.name")?;
    check_non_empty(&raw.author, "manifest.author")?;
    check_non_empty(&raw.description, "manifest.description")?;
    let version: semver::Version = raw.version.parse().map_err(|_| {
        invalid(
            "manifest.version",
            format!("\"{}\" is not a valid semver version", raw.version),
        )
    })?;
    let aidog: semver::VersionReq = raw.engines.aidog.parse().map_err(|_| {
        invalid(
            "manifest.engines.aidog",
            format!("\"{}\" is not a valid semver requirement", raw.engines.aidog),
        )
    })?;
    for (i, p) in raw.permissions.iter().enumerate() {
        check_non_empty(p, &format!("manifest.permissions[{i}]"))?;
    }

    let kind = parse_vocab(&raw.kind, KINDS, "manifest.kind", |v| match v {
        "platform" => Some(PluginKind::Platform),
        "middleware" => Some(PluginKind::Middleware),
        _ => None,
    })?;

    let ui = validate_ui(raw.ui)?;

    Ok(Manifest {
        name: raw.name,
        version,
        author: raw.author,
        description: raw.description,
        engines: EngineReqs { aidog },
        kind,
        permissions: raw.permissions,
        ui,
    })
}

fn validate_ui(raw: RawUi) -> Result<Ui, PluginError> {
    let mut badges = Vec::with_capacity(raw.badges.len());
    for (i, b) in raw.badges.into_iter().enumerate() {
        let slot = parse_vocab(
            &b.slot,
            BADGE_SLOTS,
            &format!("ui.badges[{i}].slot"),
            |v| match v {
                "platform_card" => Some(BadgeSlot::PlatformCard),
                "group_card" => Some(BadgeSlot::GroupCard),
                _ => None,
            },
        )?;
        check_non_empty(&b.label, &format!("ui.badges[{i}].label"))?;
        if let Some(color) = &b.color {
            check_non_empty(color, &format!("ui.badges[{i}].color"))?;
        }
        badges.push(Badge {
            slot,
            label: b.label,
            color: b.color,
        });
    }

    let mut settings = Vec::with_capacity(raw.settings.len());
    for (i, s) in raw.settings.into_iter().enumerate() {
        check_non_empty(&s.key, &format!("ui.settings[{i}].key"))?;
        check_non_empty(&s.label, &format!("ui.settings[{i}].label"))?;
        let ty = parse_vocab(
            &s.r#type,
            FIELD_TYPES,
            &format!("ui.settings[{i}].type"),
            |v| match v {
                "string" => Some(FieldType::String),
                "number" => Some(FieldType::Number),
                "boolean" => Some(FieldType::Boolean),
                "select" => Some(FieldType::Select),
                _ => None,
            },
        )?;
        if ty == FieldType::Select {
            if s.options.is_empty() {
                return Err(invalid(
                    &format!("ui.settings[{i}].options"),
                    "select fields require a non-empty options list".to_string(),
                ));
            }
            for (j, o) in s.options.iter().enumerate() {
                check_non_empty(o, &format!("ui.settings[{i}].options[{j}]"))?;
            }
        } else if !s.options.is_empty() {
            return Err(invalid(
                &format!("ui.settings[{i}].options"),
                format!("options only apply to type \"select\", not \"{}\"", ty.as_str()),
            ));
        }
        settings.push(SettingField {
            key: s.key,
            r#type: ty,
            label: s.label,
            options: s.options,
        });
    }

    let mut panels = Vec::with_capacity(raw.panels.len());
    for (i, p) in raw.panels.into_iter().enumerate() {
        let slot = parse_vocab(&p.slot, PANEL_SLOTS, &format!("ui.panels[{i}].slot"), |v| match v {
            "platform_detail" => Some(PanelSlot::PlatformDetail),
            _ => None,
        })?;
        panels.push(Panel { slot });
    }

    for (locale, entries) in &raw.locales {
        check_non_empty(locale, "ui.locales.<locale>")?;
        for key in entries.keys() {
            check_non_empty(key, &format!("ui.locales.{locale}.<key>"))?;
        }
    }
    if let Some(logo) = &raw.logo {
        check_non_empty(logo, "ui.logo")?;
    }
    if let Some(color) = &raw.color {
        check_non_empty(color, "ui.color")?;
    }

    Ok(Ui {
        badges,
        settings,
        panels,
        locales: raw.locales,
        logo: raw.logo,
        color: raw.color,
    })
}
