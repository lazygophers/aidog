//! registry 灌种：编译期内置（`src-tauri/defaults/registry/`，include_str! 打包）upsert 进
//! `platform_preset` / `model_entry` 镜像表。2026-10-21 起远程同步已删（数据真值源 =
//! 构建内打包，不允许运行时更新）：本模块在内核启动时跑一次，内容未变的行跳过，
//! 清单里已不存在的旧行 prune 掉（内置清单即全量真值，无部分失败顾虑）。

use super::models::{ModelEntry, PlatformPreset, PriceSyncResult, SyncFailure};
use aidog_db::Db;
use std::collections::{HashMap, HashSet};

/// 启动灌种：bundled → diff 镜像表 → upsert 变更行 + prune 失效行 → 刷新 preset 缓存。
/// 有实际变更时 emit "registry-updated"（前端模型信息页 / defaults docPromise 失效重拉）。
#[tracing::instrument(skip_all, fields(trace_id = %crate::logging::new_trace_id()))]
pub async fn seed_registry_from_bundled(db: &Db) -> Result<PriceSyncResult, String> {
    tracing::info!("registry seed from bundled started");

    // 快速路径（票 04）：上次灌种戳 = 本版 bundled index 戳，且两张镜像表行数与内置清单
    // 一致 → 内置内容未变、无残留行，跳过 bundled 全量解析与全表 diff。内容变更必走
    // 盖戳脚本（CLAUDE.md 约定）推高 index 戳，故「戳同 ⇒ 内容同」由构建纪律保证；
    // 戳同但行数漂移（上一版二进制残留 / 行被删）走下方慢路径，prune 语义不变。
    // 注意：DB 侧库外改价（导入他机备份等）戳与行数不变时不会被快速路径修复，方向为
    // 保守保留导入内容；恢复内置价走盖戳脚本或清掉 registry_last_updated 戳短路。
    let bundled_stamp = aidog_db::registry::presets()
        .get("last_updated")
        .and_then(serde_json::Value::as_i64)
        .unwrap_or(0);
    let mut settings = get_sync_settings(db).await;
    let total = (aidog_db::registry::bundled_platform_files().len()
        + aidog_db::registry::bundled_model_files().len()) as u32;
    if bundled_stamp != 0
        && settings.registry_last_updated == bundled_stamp
        && aidog_db::count_platform_presets(db).await
            == Ok(aidog_db::registry::bundled_platform_files().len() as u32)
        && aidog_db::count_model_entries(db).await
            == Ok(aidog_db::registry::bundled_model_files().len() as u32)
    {
        tracing::info!(total, "registry seed: stamp+count match, diff skipped");
        return Ok(PriceSyncResult {
            added: 0,
            updated: 0,
            unchanged: total,
            failed: 0,
            total,
            failures: Vec::new(),
        });
    }

    let mut failures: Vec<SyncFailure> = Vec::new();
    let presets: Vec<PlatformPreset> = aidog_db::registry::bundled_platform_files()
        .iter()
        .map(|(code, json)| PlatformPreset {
            code: (*code).to_string(),
            preset_data: (*json).to_string(),
            updated_at: 0,
        })
        .collect();
    let entries: Vec<ModelEntry> = aidog_db::registry::bundled_model_files()
        .iter()
        .filter_map(|(code, _file, json)| aidog_db::model_entry_from_json(code, json))
        .collect();
    // include_str! 的源文件过得了 check-registry 门禁才会进构建；这里解析失败只可能
    // 是形状漂移（门禁没拦住的 bug），逐条记 failures 不静默吞。
    let bundled_model_total = aidog_db::registry::bundled_model_files().len();
    if entries.len() != bundled_model_total {
        failures.push(SyncFailure {
            file: "bundled model files".into(),
            error: format!(
                "{} of {} bundled model files parsed",
                entries.len(),
                bundled_model_total
            ),
        });
    }

    let (mut added, mut updated, mut unchanged) = (0u32, 0u32, 0u32);

    // 插件外装行（#259/#264）：source != 'bundled' 的行归插件包所有，bundled 灌种
    // 不 diff 不 upsert（内置内容冲掉插件覆盖 = 升级后默认配置回退）；prune 只删
    // bundled 行（prune_model_entries / prune_platform_presets 的来源守卫），两不相扰。
    // 注意：装了插件包后镜像表行数 > 内置清单数，上方的 stamp+count 快速路径因此
    // 必走慢路径 diff——保守正确（多一次全表 diff），不为它加计数补偿。
    let sideload_presets: HashSet<String> = aidog_db::sideload_preset_codes(db)
        .await?
        .into_iter()
        .collect();
    let sideload_keys: HashSet<(String, String)> = aidog_db::sideload_model_keys(db)
        .await?
        .into_iter()
        .collect();

    let old_presets: HashMap<String, String> = aidog_db::select_platform_presets(db)
        .await?
        .into_iter()
        .map(|p| (p.code, p.preset_data))
        .collect();
    let presets: Vec<PlatformPreset> = presets
        .into_iter()
        .filter(|p| {
            if sideload_presets.contains(&p.code) {
                unchanged += 1;
                return false;
            }
            match old_presets.get(&p.code) {
                None => {
                    added += 1;
                    true
                }
                Some(old) if *old == p.preset_data => {
                    unchanged += 1;
                    false
                }
                Some(_) => {
                    updated += 1;
                    true
                }
            }
        })
        .collect();

    let old_entries: HashMap<(String, String), String> = aidog_db::select_model_entries(db, None)
        .await?
        .into_iter()
        .map(|e| ((e.platform_code, e.model_id), e.price_data))
        .collect();
    // 内置清单是镜像表的真值；键集在 entries 被过滤消费前收齐（prune 不删仍在清单里的行）。
    let mut bundled_model_keys: HashSet<(String, String)> = entries
        .iter()
        .map(|e| (e.platform_code.clone(), e.model_id.clone()))
        .collect();
    let entries: Vec<ModelEntry> = entries
        .into_iter()
        .filter(
            |e| {
                if sideload_keys.contains(&(e.platform_code.clone(), e.model_id.clone())) {
                    unchanged += 1;
                    return false;
                }
                match old_entries.get(&(e.platform_code.clone(), e.model_id.clone())) {
                    None => {
                        added += 1;
                        true
                    }
                    Some(old) if *old == e.price_data => {
                        unchanged += 1;
                        false
                    }
                    Some(_) => {
                        updated += 1;
                        true
                    }
                }
            },
        )
        .collect();

    let migrated: HashSet<String> = migrated_platform_codes();
    let mut bundled_preset_codes = presets_all_codes();
    let migrated_absent = migrated_retention_codes(&migrated, &bundled_preset_codes);
    bundled_preset_codes.extend(old_presets.keys().filter(|code| migrated_absent.contains(*code)).cloned());
    bundled_model_keys.extend(old_entries.keys().filter(|(code, _)| migrated_absent.contains(code)).cloned());
    failures.extend(write_failures(
        "platform_preset",
        aidog_db::upsert_platform_presets(db, presets).await,
    ));
    failures.extend(write_failures(
        "model_entry",
        aidog_db::upsert_model_entries_best_effort(db, entries).await,
    ));
    // 内置清单即全量：镜像表里不在清单中的行 = 上一版二进制的残留，prune（计数在删前收）。
    // 迁出例外（#270）：明确随插件包迁出内置清单的平台（MIGRATED_PACKAGE_PLATFORM_CODES），
    // 其 bundled 镜像行是老用户的存量配置与计价数据，不随 registry 收缩被 prune——
    // 老用户保留已有平台/价格/限频/高峰配置，干净安装本就没有这些行、不凭空出现。
    // 正常被删（下架）过时平台不在此列，照旧 prune（DELISTED_PLATFORM_CODES 清理链）。
    let pruned: u32 = (old_entries.keys().filter(|k| !bundled_model_keys.contains(*k)).count()
        + old_presets.keys().filter(|c| !bundled_preset_codes.contains(*c)).count())
        as u32;
    if let Err(error) = aidog_db::prune_model_entries(db, &bundled_model_keys).await {
        failures.push(SyncFailure { file: "model_entry".into(), error });
    }
    if let Err(error) = aidog_db::prune_platform_presets(db, &bundled_preset_codes).await {
        failures.push(SyncFailure { file: "platform_preset".into(), error });
    }
    // preset 写入作废了热路径缓存，这里把新值装回去（路由/计费与前端读同一份）。
    if let Err(e) = aidog_db::refresh_presets_cache(db).await {
        tracing::warn!(error = %e, "registry seed: refresh presets cache failed");
    }

    // 诊断戳：灌种完成的 registry 版本（bundled index last_updated）。
    settings.registry_last_updated = bundled_stamp;
    save_sync_settings(db, &settings).await;

    tracing::info!(
        added,
        updated,
        unchanged,
        failed = failures.len(),
        pruned,
        total,
        "registry seed from bundled completed"
    );
    if added + updated + pruned > 0 {
        aidog_ctx::emit_unit("registry-updated");
    }
    Ok(PriceSyncResult {
        added,
        updated,
        unchanged,
        failed: failures.len() as u32,
        total,
        failures,
    })
}

/// 卸载插件包后恢复内置条目（#264）：删掉该插件来源的两表镜像行，再立即跑一轮 bundled
/// 灌种补回被覆盖 / 被 prune 的内置行——函数直调即生效，无需重启。卸载命令入口的接线
/// 属 #275；有实际变更时由灌种路径 emit "registry-updated"，通知行为与启动灌种一致。
/// 返回删除的镜像行总数。
pub async fn restore_bundled_after_uninstall(db: &Db, plugin_source: &str) -> Result<u64, String> {
    let removed = aidog_db::delete_mirror_rows_by_source(db, plugin_source).await?;
    let r = seed_registry_from_bundled(db).await?;
    tracing::info!(
        plugin_source,
        removed,
        added = r.added,
        updated = r.updated,
        failed = r.failed,
        "registry restored after plugin uninstall"
    );
    Ok(removed as u64)
}

fn migrated_platform_codes() -> HashSet<String> {
    aidog_db::schema::MIGRATED_PACKAGE_PLATFORM_CODES
        .iter()
        .map(|code| (*code).to_string())
        .collect()
}

/// 仅已从 bundled 移出的迁出平台保留旧模型；仍内置的平台照常清除过时模型。
fn migrated_retention_codes(migrated: &HashSet<String>, bundled: &HashSet<String>) -> HashSet<String> {
    migrated.difference(bundled).cloned().collect()
}

fn presets_all_codes() -> HashSet<String> {
    aidog_db::registry::bundled_platform_files()
        .iter()
        .map(|(code, _)| (*code).to_string())
        .collect()
}

/// DB 写入结果 → 失败清单：整个事务打不开记一条（`what` 定位到表），单行失败逐条记。
/// 返回空 = 全部写成功。
fn write_failures(
    what: &str,
    r: Result<(u32, Vec<aidog_db::WriteFailure>), String>,
) -> Vec<SyncFailure> {
    match r {
        Ok((_, rows)) => {
            for (file, error) in &rows {
                tracing::warn!(%file, %error, "registry seed: db row write failed");
            }
            rows.into_iter()
                .map(|(file, error)| SyncFailure { file, error })
                .collect()
        }
        Err(error) => {
            tracing::error!(table = what, %error, "registry seed: db write failed");
            vec![SyncFailure {
                file: what.to_string(),
                error,
            }]
        }
    }
}

/// Read price settings from DB
pub async fn get_sync_settings(db: &Db) -> super::models::PriceSyncSettings {
    aidog_db::get_setting(db, "pricing", "sync")
        .await
        .ok()
        .flatten()
        .and_then(|v| serde_json::from_value(v).ok())
        .unwrap_or_default()
}

/// Save price settings to DB
pub async fn save_sync_settings(db: &Db, settings: &super::models::PriceSyncSettings) {
    let value = match serde_json::to_value(settings) {
        Ok(v) => v,
        Err(e) => {
            tracing::warn!(error = %e, "save price settings: serialize failed");
            return;
        }
    };
    if let Err(e) = aidog_db::set_setting(
        db,
        super::models::SetSettingInput {
            scope: "pricing".into(),
            key: "sync".into(),
            value,
        },
    )
    .await
    {
        tracing::warn!(error = %e, "save price settings: db write failed");
    }
}

#[cfg(test)]
#[path = "test_price_sync.rs"]
mod test_price_sync;
