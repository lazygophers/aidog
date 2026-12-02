//! 插件包登记（#259）：包 + 条目落库（主库），平台条目写镜像表（`source='sideload'`）。
//!
//! 写入语义：
//! - 整包激活原子化：包行、条目行、镜像表 upsert、旧版本残留清理在**同一事务**内完成；
//!   校验（合法性 / 冲突 / 前缀归属）在调用方安装层完成后再进来，进来即全写。
//! - 镜像行显式赋 `source='sideload'`（#264 注释的插件写入路径约定）；内置灌种
//!   （`gateway/price_sync.rs`）的 diff / prune 只碰 `source='bundled'` 行，
//!   两不相扰。内置 code 被官方包覆盖时，行所有权随 ON CONFLICT 转为 sideload，
//!   卸载恢复（#275）负责写回。
//! - 升级（同包 id 再装）：先读旧条目行得旧 code 集，事务内删掉新清单没有的
//!   sideload 镜像行；用户 `platform` 表行零接触（用户覆盖天然保留）。
//! - middleware 条目只落 `plugin_entry`，status='registered'（已登记、未执行）；
//!   宿主不认识 type 不报错（schema 校验仅最小字段，类型语义归对应票）。

use rusqlite::params;
use serde::{Deserialize, Serialize};
use ts_rs::TS;

use crate::{now, Db};

/// 一条已登记包。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginPackageRow {
    pub id: String,
    pub version: String,
    /// minisign 验签通过（官方）。
    pub official: bool,
    /// 非官方包命中受信作者公钥时记录其指纹；官方包为空串（#273）。
    pub trusted_author_fp: String,
    /// 包清单原文（确认页 / 管理界面与卸载恢复都从这里读）。
    pub manifest_json: String,
    pub installed_at: i64,
    pub updated_at: i64,
}

/// 一条已登记条目。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct PluginEntryRow {
    pub package_id: String,
    pub entry_id: String,
    /// platform / middleware。
    pub kind: String,
    /// `active` = 平台条目（声明式配置已生效）；`registered` = 已登记、未执行
    /// （宿主尚不执行的条目类型，如未知 middleware）。
    pub status: String,
    /// platform 条目的平台 code；middleware 为空串。
    pub code: String,
    /// middleware 条目的类型名；platform 为空串。
    pub r#type: String,
    /// middleware 类型专属声明块 JSON；platform 为 "{}"。
    pub config_json: String,
}

/// 安装入参（安装层已校验合法）。
pub struct PluginPackageInstall {
    pub package: PluginPackageRow,
    pub entries: Vec<PluginEntryRow>,
    /// platform 条目：code → platform.json 形状 preset 文本。
    pub presets: Vec<(String, String)>,
    /// platform 条目的模型镜像行（platform_code 已填）。
    pub models: Vec<crate::models::ModelEntry>,
}

/// 安装 / 升级：单事务完成包行 + 条目行 + 镜像行 + 旧版本残留清理。
#[track_caller]
pub fn install_plugin_package(
    db: &Db,
    input: PluginPackageInstall,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            let tx = conn.transaction()?;
            let ts = now();
            tx.execute(
                "INSERT INTO plugin_package (id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp)
                 VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)
                 ON CONFLICT(id) DO UPDATE SET
                   version = ?2, official = ?3, manifest_json = ?4, updated_at = ?6, trusted_author_fp = ?7",
                params![
                    input.package.id,
                    input.package.version,
                    input.package.official as i64,
                    input.package.manifest_json,
                    input.package.installed_at,
                    ts,
                    input.package.trusted_author_fp
                ],
            )?;

            // 旧版本条目的平台 code 集：新清单不再携带的，事务内清掉其 sideload 镜像行。
            let old_codes: Vec<String> = {
                let mut stmt = tx.prepare(
                    "SELECT DISTINCT code FROM plugin_entry WHERE package_id = ?1 AND code != ''",
                )?;
                stmt
                    .query_map(params![input.package.id], |r| r.get::<_, String>(0))?
                    .collect::<std::result::Result<Vec<_>, _>>()?
            };
            let new_codes: std::collections::HashSet<String> = input
                .entries
                .iter()
                .filter(|e| e.kind == "platform")
                .map(|e| e.code.clone())
                .collect();
            for code in &old_codes {
                if new_codes.contains(code) {
                    continue;
                }
                tx.execute(
                    "DELETE FROM platform_preset WHERE code = ?1 AND source = 'sideload'",
                    params![code],
                )?;
                tx.execute(
                    "DELETE FROM model_entry WHERE platform_code = ?1 AND source = 'sideload'",
                    params![code],
                )?;
            }

            tx.execute(
                "DELETE FROM plugin_entry WHERE package_id = ?1",
                params![input.package.id],
            )?;
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO plugin_entry (package_id, entry_id, kind, status, code, type, config_json)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7)",
                )?;
                for e in &input.entries {
                    stmt.execute(params![
                        e.package_id,
                        e.entry_id,
                        e.kind,
                        e.status,
                        e.code,
                        e.r#type,
                        e.config_json
                    ])?;
                }
            }

            // 镜像表 upsert：显式 source='sideload'（含 ON CONFLICT 分支——内置 code 被
            // 官方包覆盖时行所有权随之转移，灌种不再触碰，#275 卸载时写回）。
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO platform_preset (code, preset_data, created_at, updated_at, deleted_at, source)
                     VALUES (?1, ?2, ?3, ?3, 0, 'sideload')
                     ON CONFLICT(code) DO UPDATE SET
                       preset_data = ?2, updated_at = ?3, deleted_at = 0, source = 'sideload'",
                )?;
                for (code, preset) in &input.presets {
                    stmt.execute(params![code, preset, ts])?;
                }
            }
            {
                let mut stmt = tx.prepare(
                    "INSERT INTO model_entry (platform_code, model_id, canonical_model, family, version, predecessor,
                        capabilities, builtin_tools_excluded, max_input_tokens, max_output_tokens, context_window,
                        official, price_data, created_at, updated_at, deleted_at, display_name, source)
                     VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?14, 0, ?15, 'sideload')
                     ON CONFLICT(platform_code, model_id) DO UPDATE SET
                       canonical_model = ?3, family = ?4, version = ?5, predecessor = ?6,
                       capabilities = ?7, builtin_tools_excluded = ?8,
                       max_input_tokens = ?9, max_output_tokens = ?10, context_window = ?11,
                       official = ?12, price_data = ?13, updated_at = ?14, display_name = ?15,
                       deleted_at = 0, source = 'sideload'",
                )?;
                for e in &input.models {
                    stmt.execute(params![
                        e.platform_code,
                        e.model_id,
                        e.canonical_model,
                        e.family,
                        e.version,
                        e.predecessor,
                        serde_json::to_string(&e.capabilities).unwrap_or_else(|_| "[]".into()),
                        serde_json::to_string(&e.builtin_tools_excluded).unwrap_or_else(|_| "[]".into()),
                        e.max_input_tokens,
                        e.max_output_tokens,
                        e.context_window,
                        e.official as i64,
                        e.price_data,
                        ts,
                        e.display_name
                    ])?;
                }
            }
            tx.commit()?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
        // 写成功才失效计费缓存（镜像行被改写，同 upsert_model_entries 的钩子位置）。
        .inspect(|_| db.invalidate_model_entry_cache())
    }
}

/// 全部已登记包（installed_at 升序）。
#[track_caller]
pub fn list_plugin_packages(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<PluginPackageRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT id, version, official, manifest_json, installed_at, updated_at, trusted_author_fp
                 FROM plugin_package ORDER BY installed_at ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(PluginPackageRow {
                        id: r.get(0)?,
                        version: r.get(1)?,
                        official: r.get::<_, i64>(2)? != 0,
                        manifest_json: r.get(3)?,
                        installed_at: r.get(4)?,
                        updated_at: r.get(5)?,
                        trusted_author_fp: r.get(6)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 用户导入的受信作者公钥（#273）：指纹即身份，包内公钥不自证身份。
#[derive(Debug, Clone, Serialize, Deserialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct TrustedAuthorRow {
    /// SHA-256(ed25519 原始公钥) 前 16 hex（`aidog_plugin::fingerprint_from_b64`）。
    pub fingerprint: String,
    pub alias: String,
    /// minisign 公钥文件全文的 base64（同官方公钥存储形态）。
    pub pubkey_b64: String,
    pub added_at: i64,
}

/// 导入 / 更新受信作者（指纹同键覆盖：同钥重导改别名，异钥异指纹并存）。
#[track_caller]
pub fn upsert_trusted_author(
    db: &Db,
    row: TrustedAuthorRow,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            conn.execute(
                "INSERT INTO plugin_trusted_author (fingerprint, alias, pubkey_b64, added_at)
                 VALUES (?1, ?2, ?3, ?4)
                 ON CONFLICT(fingerprint) DO UPDATE SET alias = ?2, pubkey_b64 = ?3, added_at = ?4",
                params![row.fingerprint, row.alias, row.pubkey_b64, row.added_at],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 全部受信作者（导入时间升序）。
#[track_caller]
pub fn list_trusted_authors(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<TrustedAuthorRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT fingerprint, alias, pubkey_b64, added_at
                 FROM plugin_trusted_author ORDER BY added_at ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(TrustedAuthorRow {
                        fingerprint: r.get(0)?,
                        alias: r.get(1)?,
                        pubkey_b64: r.get(2)?,
                        added_at: r.get(3)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 移除受信作者（按指纹）。
#[track_caller]
pub fn remove_trusted_author(
    db: &Db,
    fingerprint: String,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_traced(None, __db_caller, move |conn| {
            conn.execute(
                "DELETE FROM plugin_trusted_author WHERE fingerprint = ?1",
                params![fingerprint],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 某包的全部条目。
#[track_caller]
pub fn plugin_entries_of(
    db: &Db,
    package_id: String,
) -> impl std::future::Future<Output = Result<Vec<PluginEntryRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT package_id, entry_id, kind, status, code, type, config_json
                 FROM plugin_entry WHERE package_id = ?1 ORDER BY entry_id ASC",
            )?;
            let rows = stmt
                .query_map(params![package_id], |r| {
                    Ok(PluginEntryRow {
                        package_id: r.get(0)?,
                        entry_id: r.get(1)?,
                        kind: r.get(2)?,
                        status: r.get(3)?,
                        code: r.get(4)?,
                        r#type: r.get(5)?,
                        config_json: r.get(6)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 全部条目（管理界面 / 冲突检查用）。
#[track_caller]
pub fn list_plugin_entries(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<PluginEntryRow>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT package_id, entry_id, kind, status, code, type, config_json
                 FROM plugin_entry ORDER BY package_id ASC, entry_id ASC",
            )?;
            let rows = stmt
                .query_map([], |r| {
                    Ok(PluginEntryRow {
                        package_id: r.get(0)?,
                        entry_id: r.get(1)?,
                        kind: r.get(2)?,
                        status: r.get(3)?,
                        code: r.get(4)?,
                        r#type: r.get(5)?,
                        config_json: r.get(6)?,
                    })
                })?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 非 bundled 来源的 preset code 集（灌种 diff 跳过与安装冲突检查共用）。
#[track_caller]
pub fn sideload_preset_codes(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<String>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn
                .prepare("SELECT code FROM platform_preset WHERE deleted_at = 0 AND source != 'bundled'")?;
            let rows = stmt
                .query_map([], |r| r.get::<_, String>(0))?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 非 bundled 来源的模型镜像键集（灌种 diff 跳过用）。
#[track_caller]
pub fn sideload_model_keys(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<(String, String)>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_traced(None, __db_caller, move |conn| {
            let mut stmt = conn.prepare(
                "SELECT platform_code, model_id FROM model_entry WHERE deleted_at = 0 AND source != 'bundled'",
            )?;
            let rows = stmt
                .query_map([], |r| Ok((r.get::<_, String>(0)?, r.get::<_, String>(1)?)))?
                .collect::<std::result::Result<Vec<_>, _>>()?;
            Ok(rows)
        })
        .await
        .map_err(|e| e.to_string())
    }
}
