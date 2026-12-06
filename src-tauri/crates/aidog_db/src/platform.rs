use super::*;
use rusqlite::{OptionalExtension, Result as SqlResult, params};

/// SELECT 列序
/// quota_source 读侧语义（quota-ia spec 票 02）：空串与 'auto' 同义（存量未标一律当 auto），
/// 仅 'manual' 是手动预算。三镜像之一（Rust 此处 / React manual.ts / Flutter models.dart）。
pub fn is_manual_quota_source(s: &str) -> bool {
    s == "manual"
}

/// 切到 manual 时剥掉 extra 里的脚本侧两键（quota_custom_script / quota_script_id）。
/// extra 非 JSON / 无两键 → 原样返回（幂等）。breaker 等其它键不动。
pub fn strip_quota_script_extra_keys(extra: &str) -> String {
    let Ok(mut v) = serde_json::from_str::<serde_json::Value>(extra) else {
        return extra.to_string();
    };
    let Some(obj) = v.as_object_mut() else {
        return extra.to_string();
    };
    if obj.remove("quota_custom_script").is_none() && obj.remove("quota_script_id").is_none() {
        return extra.to_string(); // 无键不动，避免无谓的 JSON round-trip 改写字面
    }
    serde_json::to_string(&v).unwrap_or_else(|_| extra.to_string())
}

/// 归一化入参 source：'manual' 保留，其余（含空串 / 未知值）落 'auto'。
pub fn normalize_quota_source(s: &str) -> String {
    if s == "manual" { "manual".into() } else { "auto".into() }
}

pub const PLATFORM_COLUMNS: &str = "id, name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, est_balance_remaining, est_coding_plan, last_real_query_at, estimate_count, show_in_tray, tray_display, sort_order, manual_budgets, status, auto_disabled_until, auto_disable_strikes, expires_at, last_error, last_error_at, quota_script, rate_limit, quota_source";

/// 读取原始平台标识，避免未知协议经枚举转换后丢失。
/// `#[track_caller]` 须在返回 `impl Future` 的同步签名上（async fn 上是 no-op warning）。
#[track_caller]
pub fn platform_raw_type(db: &Db, id: u64) -> impl std::future::Future<Output = Result<Option<String>, String>> + '_ {
    let caller = std::panic::Location::caller();
    async move {
        db.call_read_platform_traced(None, caller, move |conn| {
            conn.query_row(
                "SELECT platform_type FROM platform WHERE id = ?1 AND deleted_at = 0",
                params![id as i64],
                |row| row.get(0),
            )
            .optional()
        })
        .await
        .map_err(|error| error.to_string())
    }
}

/// 原始类型字段解码：字段可能是 JSON 字符串或裸值，统一还原为裸 code。
pub fn decode_platform_type(raw: String) -> String {
    serde_json::from_str::<String>(&raw).unwrap_or(raw)
}

/// 从查询行构造 Platform
pub fn row_to_platform(row: &rusqlite::Row) -> SqlResult<Platform> {
    let platform_type_str: String = row.get(2)?;
    let models_str: String = row.get(6)?;
    let available_str: String = row.get(7)?;
    let endpoints_str: String = row.get(8)?;
    let platform_type = crate::models::Protocol::from_db_str(&platform_type_str);
    if matches!(platform_type, crate::models::Protocol::Unknown) {
        // 票 06（用户裁决 2026-10-16）：未知协议结构化 warn（含平台名与 DB 原始值），
        // 引导用户重新选择平台类型；该平台不参与路由（candidates.rs 排除）。
        tracing::warn!(
            platform = ?row.get::<_, String>(1).ok(),
            raw_platform_type = %platform_type_str,
            "unknown platform_type in DB, parsed as Protocol::Unknown; \
             re-select the platform type in settings (platform excluded from routing)"
        );
    }
    Ok(Platform {
        id: row.get::<_, i64>(0)? as u64,
        name: row.get(1)?,
        // 禁 unwrap：非法/未知 platform_type 会 panic 杀 DB 后台线程（见 Protocol::from_db_str）。
        platform_type,
        base_url: row.get(3)?,
        api_key: crate::crypt::decrypt_col_err(4, &row.get::<_, String>(4)?)?,
        extra: row.get(5)?,
        models: parse_models(&models_str),
        available_models: parse_available_models(&available_str),
        endpoints: parse_endpoints(&endpoints_str),
        enabled: row.get::<_, i64>(9)? == 1,
        created_at: row.get(10)?,
        updated_at: row.get(11)?,
        deleted_at: 0,
        est_balance_remaining: row.get(12)?,
        est_coding_plan: row.get(13)?,
        last_real_query_at: row.get(14)?,
        estimate_count: row.get(15)?,
        show_in_tray: row.get::<_, i64>(16)? == 1,
        tray_display: row.get(17)?,
        sort_order: row.get::<_, i64>(18)?,
        manual_budgets: crate::models::parse_manual_budgets(&row.get::<_, String>(19)?),
        status: crate::models::PlatformStatus::from_db_str(&row.get::<_, String>(20)?),
        auto_disabled_until: row.get::<_, i64>(21)?,
        auto_disable_strikes: row.get::<_, i64>(22)?,
        expires_at: row.get::<_, i64>(23)?,
        balance_level: String::new(),
        coding_window_cost: 0.0,
        last_error: row.get(24)?,
        last_error_at: row.get::<_, i64>(25)?,
        quota_script: row.get(26)?,
        rate_limit: row.get(27)?,
        quota_source: row.get(28)?,
    })
}

/// db-field-encryption 票 01：存量明文 api_key 迁移（init_tables_raw Phase 3 尾调用，每次启动跑）。
/// 幂等：密文前缀行不再命中；单行失败（非法 UTF-8 / 加密失败）warn 后继续，明文行保留下次启动重试。
/// 主密钥不可得 → 整体跳过不报错（读侧明文兼容兜底，key 可得后的下次启动再迁）。
pub fn migrate_platform_api_keys(conn: &rusqlite::Connection) {
    let Ok(key) = crate::crypt::master_key() else {
        tracing::warn!("platform api_key migration skipped: master key unavailable");
        return;
    };
    let ids: Vec<i64> = match conn
        .prepare(&format!(
            "SELECT id FROM platform WHERE api_key != '' AND api_key NOT LIKE '{}%'",
            crate::crypt::ENC_PREFIX
        ))
        .and_then(|mut s| s.query_map([], |r| r.get::<_, i64>(0))?.collect())
    {
        Ok(v) => v,
        Err(e) => {
            tracing::warn!(error = %e, "platform api_key migration: select failed");
            return;
        }
    };
    for id in ids {
        let row: Result<(), String> = (|| {
            let raw: String = conn
                .query_row("SELECT api_key FROM platform WHERE id = ?1", params![id], |r| r.get(0))
                .map_err(|e| e.to_string())?;
            let enc = crate::crypt::encrypt_with(key, &raw)?;
            conn.execute(
                "UPDATE platform SET api_key = ?1 WHERE id = ?2",
                params![enc, id],
            )
            .map_err(|e| e.to_string())?;
            Ok(())
        })();
        if let Err(e) = row {
            tracing::warn!(platform_id = id, error = %e, "api_key migration row failed, plaintext kept for next startup");
        }
    }
}

/// 按 id 批量取未软删平台 → id→Platform 映射（动态 IN 占位）。供去 JOIN 后关联表行
/// 与 platform 内存重组用（get_group_platforms J2 等）。软删平台不返回（等价旧 `p.deleted_at=0`）。
pub fn load_platforms_by_ids(
    conn: &rusqlite::Connection,
    ids: &[i64],
) -> SqlResult<std::collections::HashMap<i64, Platform>> {
    if ids.is_empty() {
        return Ok(std::collections::HashMap::new());
    }
    let placeholders = (1..=ids.len())
        .map(|i| format!("?{i}"))
        .collect::<Vec<_>>()
        .join(",");
    let sql = format!(
        "SELECT {PLATFORM_COLUMNS} FROM platform WHERE id IN ({placeholders}) AND deleted_at = 0"
    );
    let mut stmt = conn.prepare(&sql)?;
    let binds: Vec<&dyn rusqlite::ToSql> = ids.iter().map(|i| i as &dyn rusqlite::ToSql).collect();
    let map = stmt
        .query_map(rusqlite::params_from_iter(binds), |row| {
            Ok((row.get::<_, i64>(0)?, row_to_platform(row)?))
        })?
        .collect::<SqlResult<Vec<_>>>()?
        .into_iter()
        .collect();
    Ok(map)
}

/// platform.name 唯一性（2026-09-28 拍板，platform-name-unique spec）：重名自动加
/// `-{8 位随机}` 后缀（与空名自动生成 `{协议}-{随机8}` 同风格）。**须在 platform 单写
/// 连接槽的闭包内调用**（check + INSERT/UPDATE 同连接原子）。exclude_id 供改名路径排除
/// 自身。只对未删除行（deleted_at=0）查重。
pub fn unique_platform_name(conn: &rusqlite::Connection, name: &str, exclude_id: Option<i64>) -> String {
    let exists = |n: &str| -> bool {
        let q = "SELECT COUNT(*) FROM platform WHERE deleted_at = 0 AND name = ?1";
        let with_excl = match exclude_id {
            Some(eid) => conn
                .prepare(&format!("{q} AND id != ?2"))
                .and_then(|mut s| s.query_row(params![n, eid], |r| r.get::<_, i64>(0)))
                .unwrap_or(0),
            None => conn
                .prepare(q)
                .and_then(|mut s| s.query_row(params![n], |r| r.get::<_, i64>(0)))
                .unwrap_or(0),
        };
        with_excl > 0
    };
    if !exists(name) {
        return name.to_string();
    }
    for _ in 0..8 {
        let cand = format!("{}-{}", name, &uuid::Uuid::new_v4().simple().to_string()[..8]);
        if !exists(&cand) {
            return cand;
        }
    }
    // 8 次随机全撞（概率 ~2^-48 量级）按时间戳兜底，保证绝不返回重名。
    format!("{}-{}", name, now())
}

#[track_caller]
pub fn create_platform(
    db: &Db,
    mut input: CreatePlatform,
) -> impl std::future::Future<Output = Result<Platform, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        crate::models::validate_client_ua_rules(&input.extra)?;
        let crate::models::PlatformTypeIn(platform_type, raw_type) = input.platform_type;
        let ts = now();
        // 粘贴的 key 带首尾空白（如尾部换行）会让 reqwest 报 builder error: failed to parse header value，入口剥净
        input.api_key = input.api_key.trim().to_string();
        // db-field-encryption 票 01：api_key 落库前加密（空串保持空，见 encrypt_field）
        let api_key_db = crate::crypt::encrypt_field(&input.api_key)
            .map_err(|e| format!("create platform: {e}"))?;
        // 插件平台带前缀 code：裸字符串直写（#267 B2），读侧 decode_platform_type / from_db_str
        // 两种形态都认；标准 wire 名照旧落 JSON 串形态。
        let platform_type_str = match &raw_type {
            Some(code) => code.clone(),
            None => serde_json::to_string(&platform_type).unwrap(),
        };
        // If name is empty, auto-generate: {platform_type}-{random8}
        if input.name.trim().is_empty() {
            let proto_label = format!("{:?}", platform_type).to_lowercase();
            let rand_suffix = &uuid::Uuid::new_v4().simple().to_string()[..8];
            input.name = format!("{}-{}", proto_label, rand_suffix);
        }
        let models = input.models.unwrap_or_default();
        let models_str = serialize_models(&models);
        let available_models = input.available_models.unwrap_or_default();
        let available_str = serialize_available_models(&available_models);
        crate::model_entry::ensure_presets_cache(db).await?;
        // 厂商直连平台端点锁死：忽略传入，强制内置 preset 端点（Protocol::endpoints_locked）
        let endpoints = if platform_type.endpoints_locked() {
            crate::registry::default_endpoints(&platform_type.wire_str())
        } else {
            input.endpoints.unwrap_or_default()
        };
        let endpoints_str = serialize_endpoints(&endpoints);
        let manual_budgets = input.manual_budgets.unwrap_or_default();
        let manual_budgets_str = crate::models::serialize_manual_budgets(&manual_budgets);
        let expires_at = input.expires_at.unwrap_or(0).max(0);
        // quota 脚本物化（quota-scripts spec T4）：创建即物化选中（或首条）变体 / 自定义脚本，
        // 零配置开箱即用；无脚本协议 → 空串。仅用户操作路径（create/update）物化，远程同步不动。
        // quota_source 默认按协议能力（票 01）：显式传入优先；缺省时协议带内置变体或
        // 用户写了自定义脚本 → auto（保持开箱即查），否则 manual（票 01 新建默认）。
        let quota_source = match input.quota_source.as_deref().map(normalize_quota_source) {
            Some(s) => s,
            None => {
                let has_variants = crate::registry::resolve_quota_script(
                    &platform_type.wire_str(),
                    &input.extra,
                    "",
                )
                .is_some();
                if has_variants { "auto".into() } else { "manual".into() }
            }
        };
        // 互斥（票 01）：manual 清脚本侧，auto 清预算侧。单点强制，覆盖所有客户端路径。
        let (extra, manual_budgets) = if quota_source == "manual" {
            (strip_quota_script_extra_keys(&input.extra), manual_budgets)
        } else {
            (input.extra.clone(), Vec::new())
        };
        let quota_script = if quota_source == "manual" {
            String::new()
        } else {
            crate::registry::materialize_quota_script(
                &platform_type.wire_str(),
                &extra,
                "",
                true,
            )
        };

        let (id, final_name) = db

        .call_platform_traced(None, __db_caller, {
            let name = input.name.clone();
            let base_url = input.base_url.clone();
            let api_key = api_key_db.clone();
            let extra = input.extra.clone();
            let quota_script_db = quota_script.clone();
            let quota_source_db = quota_source.clone();
            move |conn| {
                // name 唯一性：重名自动加随机后缀（同闭包内 check+INSERT 原子）
                let name = unique_platform_name(conn, &name, None);
                conn.execute(
                    "INSERT INTO platform (name, platform_type, base_url, api_key, extra, models, available_models, endpoints, enabled, created_at, updated_at, manual_budgets, expires_at, quota_script, quota_source) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12, ?13, ?14, ?15)",
                    params![name, platform_type_str, base_url, api_key, extra, models_str, available_str, endpoints_str, true as i64, ts, ts, manual_budgets_str, expires_at, quota_script_db, quota_source_db],
                )?;
                Ok((conn.last_insert_rowid() as u64, name))
            }
        })
        .await
        .map_err(|e| format!("create platform: {e}"))?;
        // 新平台暂不属任何组，理论上不影响现有 GroupDetail；失效仅为防御性一致（成本极低）。
        db.invalidate_group_details_cache();

        Ok(Platform {
            id,
            name: final_name,
            platform_type,
            base_url: input.base_url,
            api_key: input.api_key,
            // manual 时已剥脚本侧键的 extra（与库内一致），勿回填 input.extra 原文。
            extra,
            models,
            available_models,
            endpoints,
            enabled: true,
            created_at: ts,
            updated_at: ts,
            deleted_at: 0,
            est_balance_remaining: 0.0,
            est_coding_plan: String::new(),
            rate_limit: String::new(),
            last_real_query_at: 0,
            estimate_count: 0,
            show_in_tray: false,
            tray_display: "balance".to_string(),
            sort_order: 0,
            manual_budgets,
            status: crate::models::PlatformStatus::Enabled,
            auto_disabled_until: 0,
            auto_disable_strikes: 0,
            expires_at,
            balance_level: String::new(),
        coding_window_cost: 0.0,
            last_error: String::new(),
            last_error_at: 0,
            quota_script,
            quota_source,
        })
    }
}

#[track_caller]
pub fn list_platforms(
    db: &Db,
) -> impl std::future::Future<Output = Result<Vec<Platform>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db
        .call_read_platform_traced(None, __db_caller, |conn| {
            let sql = format!("SELECT {PLATFORM_COLUMNS} FROM platform WHERE deleted_at = 0 ORDER BY sort_order, created_at");
            let mut stmt = conn.prepare(&sql)?;
            let rows = stmt.query_map([], row_to_platform)?;
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

/// 未软删透传平台的 `extra` 原文（ADR 0009：其中认证头配置兼作入站密钥通道）。
/// 直通通道每请求查询 → Db 级缓存（票 01 性能优化）：命中零 SQL，返回 Arc 共享零拷贝；
/// 失效挂 invalidate_group_details_cache（platform 增删改 + update_extra_key 全覆盖，宁全勿漏）。
#[track_caller]
pub fn list_passthrough_extras(
    db: &Db,
) -> impl std::future::Future<Output = Result<std::sync::Arc<Vec<String>>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        if let Ok(g) = db.1.passthrough_extras.read()
            && let Some(hit) = g.as_ref()
        {
            return Ok(hit.clone());
        }
        let rows: Vec<String> = db.call_read_platform_traced(None, __db_caller, |conn| {
            // 列存两种形态：JSON 串 `"passthrough"`（正常写入）与裸名（见 Protocol::from_db_str）
            let mut stmt = conn.prepare(
                "SELECT extra FROM platform WHERE deleted_at = 0 \
                 AND platform_type IN ('\"passthrough\"', 'passthrough')",
            )?;
            let rows = stmt.query_map([], |r| r.get::<_, String>(0))?;
            rows.collect::<SqlResult<Vec<_>>>()
        })
        .await
        .map_err(|e| e.to_string())?;
        let arc = std::sync::Arc::new(rows);
        if let Ok(mut g) = db.1.passthrough_extras.write() {
            *g = Some(arc.clone());
        }
        Ok(arc)
    }
}

/// 按 id 批量取未软删平台（跨 crate 公开版，包一层 `load_platforms_by_ids`）。
/// 供 tray_layout 等需按一批 platform_id 渲染的场景消 N+1 单查（IN 批量替代逐 id get_platform）。
#[track_caller]
pub fn get_platforms_by_ids<'a>(
    db: &'a Db,
    ids: &[i64],
) -> impl std::future::Future<Output = Result<std::collections::HashMap<i64, Platform>, String>> + 'a
{
    let __db_caller = std::panic::Location::caller();
    let ids = ids.to_vec();
    async move {
        db.call_read_platform_traced(None, __db_caller, move |conn| {
            load_platforms_by_ids(conn, &ids)
        })
        .await
        .map_err(|e| e.to_string())
    }
}

#[track_caller]
pub fn get_platform(
    db: &Db,
    id: u64,
) -> impl std::future::Future<Output = Result<Option<Platform>, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        db.call_read_platform_traced(None, __db_caller, move |conn| {
            let sql =
                format!("SELECT {PLATFORM_COLUMNS} FROM platform WHERE id = ?1 AND deleted_at = 0");
            let mut stmt = conn.prepare(&sql)?;
            stmt
                .query_row(params![id as i64], row_to_platform)
                .optional()
        })
        .await
        .map_err(|e| e.to_string())
    }
}

#[track_caller]
pub fn update_platform(
    db: &Db,
    mut input: UpdatePlatform,
) -> impl std::future::Future<Output = Result<Platform, String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let existing = get_platform(db, input.id)
            .await?
            .ok_or("platform not found")?;
        if let Some(extra) = &input.extra {
            crate::models::validate_client_ua_rules(extra)?;
        }

        // 同 create：粘贴 key 带首尾空白会在转发时报 builder error，入口剥净
        input.api_key = input.api_key.map(|k| k.trim().to_string());

        // 手动预算：编辑表单只提供配置（kind/unit/amount/window_hours/enabled），
        // consumed/window_start_at 由系统维护——按 id 对齐既有项，保留运行时累计值，
        // 避免每次保存清零已用额度。新增项（id 无匹配）保留传入 consumed（默认 0）。
        let manual_budgets = match input.manual_budgets {
            Some(incoming) => incoming
                .into_iter()
                .map(|mut b| {
                    if let Some(prev) = existing.manual_budgets.iter().find(|p| p.id == b.id) {
                        b.consumed = prev.consumed;
                        b.window_start_at = prev.window_start_at;
                    }
                    b
                })
                .collect(),
            None => existing.manual_budgets.clone(),
        };

        // ── 三态 status 解析（优先级：显式 status > 旧 enabled 兼容入参 > 既有值）──
        // 前端三态切换走 status；旧前端 / 旧调用仍可只传 enabled（true→Enabled, false→Disabled）。
        // 禁止从前端入参置 AutoDisabled（历史值仅来自已删除的 auto_disable 写路径，见 set_legacy_auto_disabled 注释）。
        use crate::models::PlatformStatus;
        let mut new_status = match input.status {
            Some(PlatformStatus::AutoDisabled) => existing.status, // 拒绝外部置自动禁用，保持原状
            Some(s) => s,
            None => match input.enabled {
                Some(true) => PlatformStatus::Enabled,
                Some(false) => PlatformStatus::Disabled,
                None => existing.status,
            },
        };
        let mut auto_disabled_until = existing.auto_disabled_until;
        let mut auto_disable_strikes = existing.auto_disable_strikes;

        // 手动重新启用 auto_disabled / disabled 平台 → 清退避状态
        if new_status == PlatformStatus::Enabled {
            auto_disabled_until = 0;
            auto_disable_strikes = 0;
        }

        // 过期时间：None=不动；Some(0)=清空（永不过期）；Some(t)=设为 t（负值钳 0）。
        // 独立于 status 枚举：用户改值（清空/延后）即恢复路由候选，无需退避试探。
        let expires_at = match input.expires_at {
            Some(v) => v.max(0),
            None => existing.expires_at,
        };

        // ── 改 api_key 自恢复：当前 auto_disabled 且 api_key 变化 → 立即恢复 enabled 清退避 ──
        let new_api_key = input
            .api_key
            .clone()
            .unwrap_or_else(|| existing.api_key.clone());
        if existing.status == PlatformStatus::AutoDisabled
            && new_api_key != existing.api_key
            && new_status == PlatformStatus::AutoDisabled
        {
            new_status = PlatformStatus::Enabled;
            auto_disabled_until = 0;
            auto_disable_strikes = 0;
        }

        let platform_type_changed = input.platform_type.is_some();
        let platform_type = input
            .platform_type
            .unwrap_or(existing.platform_type.clone());
        crate::model_entry::ensure_presets_cache(db).await?;
        // 厂商直连平台端点锁死：忽略传入，强制内置 preset 端点（Protocol::endpoints_locked）
        let endpoints = if platform_type.endpoints_locked() {
            crate::registry::default_endpoints(&platform_type.wire_str())
        } else {
            input.endpoints.unwrap_or(existing.endpoints)
        };

        // quota_source（quota-ia spec 票 01/02）：None=不动（读现值，空串当 auto）；
        // Some=显式切换，与现值不同即触发互斥清对侧（切 manual 清脚本侧，切 auto 清预算侧）。
        let quota_source = match input.quota_source.as_deref().map(normalize_quota_source) {
            Some(s) => s,
            None => normalize_quota_source(&existing.quota_source),
        };
        let source_switched = quota_source != normalize_quota_source(&existing.quota_source);
        let manual_now = is_manual_quota_source(&quota_source);
        let mut manual_budgets = manual_budgets; // 显式 mut：切 auto 时整组清空
        let mut extra = input.extra.unwrap_or_else(|| existing.extra.clone());
        // last_test 只由测试写入；表单带回的 extra 可能缺它或带陈旧副本，保存时以库内值为准。
        if let Some(lt) = serde_json::from_str::<serde_json::Value>(&existing.extra)
            .ok()
            .and_then(|v| v.get("last_test").cloned())
            && let Ok(mut v) = serde_json::from_str::<serde_json::Value>(&extra)
            && let Some(o) = v.as_object_mut()
        {
            o.insert("last_test".into(), lt);
            extra = v.to_string();
        }
        if source_switched && manual_now {
            extra = strip_quota_script_extra_keys(&extra);
        } else if source_switched && !manual_now {
            manual_budgets = Vec::new();
        }

        // quota 脚本再物化：协议变更（旧列是别的协议的脚本）/ 选了变体 / 自定义脚本 → 重写；
        // 其余保留现值（远程同步的 registry 变体更新不自动换已物化脚本，spec 存储决策）。
        // manual 模式下脚本侧整体不生效 → 恒空串（票 01 切换即清空）。
        let quota_script = if manual_now {
            String::new()
        } else {
            crate::registry::materialize_quota_script(
                &platform_type.wire_str(),
                &extra,
                &existing.quota_script,
                platform_type != existing.platform_type,
            )
        };

        let mut updated = Platform {
            quota_script,
            quota_source,
            name: input.name.unwrap_or(existing.name),
            platform_type,
            base_url: input.base_url.unwrap_or(existing.base_url),
            api_key: input.api_key.unwrap_or(existing.api_key),
            extra,
            models: input.models.unwrap_or(existing.models),
            available_models: input.available_models.unwrap_or(existing.available_models),
            endpoints,
            // enabled 列从 status 同步（向后兼容）：仅 Enabled → true
            enabled: new_status == PlatformStatus::Enabled,
            status: new_status,
            auto_disabled_until,
            auto_disable_strikes,
            expires_at,
            manual_budgets,
            updated_at: now(),
            ..existing
        };

        let platform_type_str = platform_type_changed
            .then(|| serde_json::to_string(&updated.platform_type).unwrap());
        let models_str = serialize_models(&updated.models);
        let available_str = serialize_available_models(&updated.available_models);
        let endpoints_str = serialize_endpoints(&updated.endpoints);
        let manual_budgets_str = crate::models::serialize_manual_budgets(&updated.manual_budgets);
        // db-field-encryption 票 01：api_key 落库前加密（updated.api_key 保持明文返回给上层）
        let api_key_db = crate::crypt::encrypt_field(&updated.api_key)
            .map_err(|e| format!("update platform: {e}"))?;
        let final_name = db
        .call_platform_traced(None, __db_caller, {
            let name = updated.name.clone();
            let base_url = updated.base_url.clone();
            let api_key = api_key_db.clone();
            let extra = updated.extra.clone();
            let enabled = updated.enabled as i64;
            let status_str = updated.status.as_db_str().to_string();
            let auto_disabled_until = updated.auto_disabled_until;
            let auto_disable_strikes = updated.auto_disable_strikes;
            let expires_at = updated.expires_at;
            let updated_at = updated.updated_at;
            let quota_script = updated.quota_script.clone();
            let quota_source = updated.quota_source.clone();
            let id = updated.id as i64;
            move |conn| {
                // name 唯一性：改名为已存在名字时自动加随机后缀（排除自身；2026-09-28 拍板）
                let name = unique_platform_name(conn, &name, Some(id));
                conn.execute(
                    "UPDATE platform SET name=?1, platform_type=COALESCE(?2, platform_type), base_url=?3, api_key=?4, extra=?5, models=?6, available_models=?7, endpoints=?8, enabled=?9, updated_at=?10, manual_budgets=?11, status=?12, auto_disabled_until=?13, auto_disable_strikes=?14, expires_at=?15, quota_script=?16, quota_source=?17 WHERE id=?18",
                    params![
                        name,
                        platform_type_str,
                        base_url,
                        api_key,
                        extra,
                        models_str,
                        available_str,
                        endpoints_str,
                        enabled,
                        updated_at,
                        manual_budgets_str,
                        status_str,
                        auto_disabled_until,
                        auto_disable_strikes,
                        expires_at,
                        quota_script.clone(),
                        quota_source,
                        id,
                    ],
                )?;
                Ok(name)
            }
        })
        .await
        .map_err(|e| format!("update platform: {e}"))?;
        // platform 字段内嵌于 GroupDetail.platforms，更新后须失效以免 Groups 页读旧值。
        db.invalidate_group_details_cache();
        updated.name = final_name;

        Ok(updated)
    }
}

/// 上游审核拒绝：自动禁用平台一小时，候选路由到期后再试探。
/// 用户手动禁用不被覆盖；成功探测仍由 `recover_platform_auto_disabled` 恢复。
#[track_caller]
pub fn disable_platform_for_censorship(
    db: &Db,
    id: u64,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        let until = ts + 60 * 60 * 1000;
        db.call_platform_traced(None, __db_caller, move |conn| {
            conn.execute(
                "UPDATE platform SET status='auto_disabled', enabled=0, auto_disabled_until=?1, last_error='HTTP 400 [censorship_blocked]', last_error_at=?2, updated_at=?2 WHERE id=?3 AND status != 'disabled'",
                params![until, ts, id as i64],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| format!("disable platform for censorship: {e}"))?;
        db.invalidate_group_details_cache();
        Ok(())
    }
}

/// 2xx 成功：若平台当前为 auto_disabled（试探成功），恢复 enabled 并清退避状态。
/// 用户手动 disabled / 已 enabled 平台不动。
#[track_caller]
pub fn recover_platform_auto_disabled(
    db: &Db,
    id: u64,
) -> impl std::future::Future<Output = Result<(), String>> + '_ {
    let __db_caller = std::panic::Location::caller();
    async move {
        let ts = now();
        db
        .call_platform_traced(None, __db_caller, move |conn| {
            conn.execute(
                "UPDATE platform SET status='enabled', enabled=1, auto_disable_strikes=0, auto_disabled_until=0, updated_at=?1 WHERE id=?2 AND status='auto_disabled'",
                params![ts, id as i64],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| format!("recover platform auto-disabled: {e}"))?;
        db.invalidate_group_details_cache();
        Ok(())
    }
}

/// 写/清平台最近一次错误信息（卡片展示，非请求记录实时取）。
/// `Some(msg)` → 记 last_error=msg + last_error_at=now；`None` → 清空 ''/0（最近一次成功）。
/// 代理热路径调用，单条 SQL；不失效 group_details 缓存（last_error 不入 GroupDetail）。
/// config-db-split：platform 表落 platform.db，走 platform 写连接（同 `write_conn` idiom，
/// 不经 call_platform_traced 重连重试——热路径性能优先，连接死亡由上层重试兜底）。
pub async fn set_platform_last_error(db: &Db, id: u64, err: Option<String>) -> Result<(), String> {
    db.platform_write_conn()
        .call(move |conn| -> rusqlite::Result<()> {
            match err {
                Some(msg) => conn.execute(
                    "UPDATE platform SET last_error = ?1, last_error_at = ?2 WHERE id = ?3",
                    params![msg, now(), id as i64],
                ),
                None => conn.execute(
                    "UPDATE platform SET last_error = '', last_error_at = 0 WHERE id = ?1 AND last_error != ''",
                    params![id as i64],
                ),
            }?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())
        .map(|_| ())
}

/// 平台余额扣减（estimate 热路径）：est_balance_remaining -= cost + estimate_count+1。
/// est_balance_remaining 内嵌于 GroupDetail.platforms；list_group_details 非代理热路径，失效廉价。
pub async fn apply_balance_delta(db: &Db, platform_id: u64, cost: f64) -> Result<(), String> {
    db.platform_write_conn()
        .call(move |conn| -> rusqlite::Result<()> {
            conn.execute(
                "UPDATE platform SET est_balance_remaining = est_balance_remaining - ?1, estimate_count = estimate_count + 1 WHERE id = ?2",
                params![cost, platform_id as i64],
            )?;
            Ok(())
        })
        .await
        .map_err(|e| e.to_string())?;
    // est_balance_remaining 内嵌于 GroupDetail.platforms；list_group_details 非代理热路径，失效廉价。
    db.invalidate_group_details_cache();
    Ok(())
}
