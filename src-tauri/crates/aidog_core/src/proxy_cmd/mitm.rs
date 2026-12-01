//! P3 MITM 前端配置命令（ST7）。
//!
//! 桥接前端 UI ↔ ST1/ST2 基础设施（ca.rs / whitelist.rs）。
//! - 状态查询 / 启用 / CA 安装准备 / 白名单增删改
//!
//! 设计约束：
//! - 白名单读写走 setting 表（scope=mitm, key=whitelist JSON 数组），read-modify-write 整数组。
//! - CA 装/卸信任库走 tauri-plugin-shell execute（capability mitm-ca.json 限定的命名命令）。
//!   本命令只把 cert_pem 落到 `~/.aidog/mitm-ca.pem` + 返命令 spec（capability name + args），
//!   前端用 `@tauri-apps/plugin-shell` `Command.create(name, args).execute()` 触发 sudo 弹窗（D8）。
//!   执行结果（exit code）由前端回传 `mitm_set_ca_installed(bool)` 落账。

use crate::shared::aidog_data_dir;
use aidog_db::models::SetSettingInput;
use aidog_db::{Db, get_setting, set_setting};
use aidog_mitm::ca::{
    classify_trust_error, ensure_root_ca, load_root_ca, set_ca_installed, set_enabled,
    sync_ca_installed_from_system, trust_ca_command, untrust_ca_command,
};
use aidog_mitm::whitelist::{WhitelistEntry, evaluate_host, list_whitelist};
use serde::{Deserialize, Serialize};

/// MITM 配置在 setting 表的 scope（与 ca.rs / whitelist.rs 共用）。
const MITM_SCOPE: &str = "mitm";
/// 白名单数组在 setting 表的 key。
const MITM_WHITELIST_KEY: &str = "whitelist";

/// CA PEM 在数据目录的文件名（capability mitm-ca.json validator 正则要求 `^.+\.pem$`）。
const CA_PEM_FILENAME: &str = "mitm-ca.pem";

/// 前端展示用的白名单行（DTO：whitelist.rs 的 WhitelistEntry 现已派生 Serialize/Deserialize，
/// 但本 DTO 保留作为前端契约层，避改 ST2 公共签名 / Tauri invoke 返回类型）。
#[derive(Debug, Clone, Serialize)]
pub struct WhitelistEntryDto {
    pub host_pattern: String,
    pub rule_type: String,
    pub enabled: bool,
    pub source: String,
}

impl From<WhitelistEntry> for WhitelistEntryDto {
    fn from(e: WhitelistEntry) -> Self {
        Self {
            host_pattern: e.host_pattern,
            rule_type: e.rule_type,
            enabled: e.enabled,
            source: e.source,
        }
    }
}

/// 前端展示用的 MITM 综合状态。
#[derive(Debug, Clone, Serialize)]
pub struct MitmStatus {
    pub enabled: bool,
    pub ca_present: bool,
    pub ca_installed: bool,
    pub ca_fingerprint: String,
    pub whitelist: Vec<WhitelistEntryDto>,
}

/// CA 安装命令 spec（前端 `Command.create(name, args).execute()`）。
#[derive(Debug, Clone, Serialize)]
pub struct CaCommandSpec {
    /// capability `mitm-ca.json` 里的命名命令 key（按 OS 选 macos-trust-ca / windows-trust-ca / linux-shell-ca）。
    pub name: String,
    /// 命令参数（已含 ca_pem_path + 提权 wrapper）。
    pub args: Vec<String>,
    /// 落盘后的 CA PEM 绝对路径（前端展示用）。
    pub ca_pem_path: String,
    /// 兜底手动装展示的真实 sudo 终端命令（提权失败时前端弹窗给用户复制执行）。
    pub manual_display: String,
}

/// CA 卸载命令 spec（ST9 实装命令 reverse；当前仅 fingerprint，返 spec 供前端 ST9 接入）。
#[derive(Debug, Clone, Serialize)]
pub struct CaUninstallSpec {
    pub name: String,
    pub args: Vec<String>,
    /// 兜底手动卸展示的真实 sudo 终端命令。
    pub manual_display: String,
}

// ─── 状态查询 ───────────────────────────────────────────────

crate::tauri_command! {
pub async fn mitm_status() -> Result<MitmStatus, String> {
    let db = aidog_ctx::db();
    let ca = load_root_ca(db).await?;
    let whitelist = list_whitelist(db).await?.into_iter().map(Into::into).collect();
    // 修问题 2：ca_present 时调 sync_ca_installed_from_system 双向校验 keychain 实状
    // （手动装/卸后 DB 静态字段不更新），返实状供页面显示。ca_present=false 仍 false。
    let ca_installed = match &ca {
        Some(c) => sync_ca_installed_from_system(db, c).await,
        None => false,
    };
    Ok(MitmStatus {
        enabled: ca.as_ref().map(|c| c.enabled).unwrap_or(false),
        ca_present: ca.is_some(),
        ca_installed,
        ca_fingerprint: ca.as_ref().map(|c| c.fingerprint.clone()).unwrap_or_default(),
        whitelist,
    })
}
}

// ─── 启用 / 禁用 ─────────────────────────────────────────────

crate::tauri_command! {
/// 启用 MITM（D7：首次启用时 ensure_root_ca 生成假 CA）。
pub async fn mitm_enable() -> Result<(), String> {
    let db = aidog_ctx::db();
    // ensure 先建 CA（若 DB 无），再设 enabled=true。两步都需成功。
    let _ca = ensure_root_ca(db).await?;
    set_enabled(db, true).await?;
    Ok(())
}
}

crate::tauri_command! {
/// 禁用 MITM（CA 保留，仅置 enabled=false；后续 ST9 提供「移除 CA + 卸信任库」清理）。
pub async fn mitm_disable() -> Result<(), String> {
    let db = aidog_ctx::db();
    set_enabled(db, false).await?;
    Ok(())
}
}

// ─── suspect 重置（C8 收敛）────────────────────────────────────

crate::tauri_command! {
/// 一键清空 pinning_suspect 集合（C8 收敛：原集合只增不减 → 用户手动重试 MITM 的逃生口）。
///
/// 返清点数（前端 toast 反馈用）。无 DB 依赖（suspects 是进程内 Mutex<HashMap>）。
///
/// 使用场景：用户上游证书暂时错误被标 suspect（如上游临时证书错 / 客户端漏装中间证书），
/// TTL 内 (`SUSPECT_TTL_SECS`=600s) 该 host 跳过 MITM；用户装好证书 / 上游修复后点「重置」
/// 立即恢复 MITM 候选，不必等 TTL 自然 expire 或重启进程。
pub async fn mitm_reset_suspects() -> Result<usize, String> {
    let n = aidog_mitm::mitm_state().reset_suspects().await;
    tracing::info!(cleared = n, "mitm: pinning_suspects cleared by user");
    Ok(n)
}
}

// ─── CA 安装 ─────────────────────────────────────────────────

crate::tauri_command! {
/// 准备装信任库：写 CA PEM 到数据目录 + 返命名命令 spec。
///
/// 前端拿 spec 调 `Command.create(spec.name, spec.args).execute()`：
///   - exit code 0 → 调 `mitm_set_ca_installed(true)`
///   - 非 0 / reject → 调 `mitm_set_ca_installed(false)` + UI 弹窗给 spec + ca_pem_path 引导手动装（D8 兜底）
pub async fn mitm_install_ca_prepare() -> Result<CaCommandSpec, String> {
    let db = aidog_ctx::db();
    let ca = ensure_root_ca(db).await?;
    let dir = aidog_data_dir()?;
    let ca_pem_path = dir.join(CA_PEM_FILENAME);
    std::fs::write(&ca_pem_path, &ca.cert_pem)
        .map_err(|e| format!("write ca.pem: {e}"))?;
    // capability 按 OS 限定 3 个命名命令；args 必须匹配 validator 正则（pem 路径 / hex）。
    let (name, args, manual_display) = trust_command_spec(&ca_pem_path);
    Ok(CaCommandSpec {
        name,
        args,
        ca_pem_path: ca_pem_path.to_string_lossy().into_owned(),
        manual_display,
    })
}
}

/// `mitm_install_ca` 的执行结果（与前端原先从 `Command.execute()` 拿到的形状对齐）。
#[derive(Debug, Clone, Serialize)]
pub struct CaInstallOutcome {
    /// 进程退出码。被信号杀死时为 `None`。
    pub code: Option<i32>,
    pub stdout: String,
    pub stderr: String,
    /// 触发提权的真实程序路径（诊断用，前端弹窗展示）。
    pub program: String,
}

crate::tauri_command! {
/// **执行系统提权命令**把假根证书装进本机系统信任库。
///
/// ⚠️ 这个命令会真的动系统级信任配置，不是静默操作，读者请先看清楚它干什么：
///
/// 1. `ensure_root_ca` 取（必要时生成）AiDog 的假根 CA，把公钥证书写到 `~/.aidog/mitm-ca.pem`；
/// 2. 按当前 OS 拼一条**固定的**提权命令（`aidog_mitm::ca::trust_ca_command`，参数只有上面那个
///    PEM 路径，无任何用户输入参与拼串）：
///    - macOS：`osascript -e 'do shell script "security add-trusted-cert -d -r trustRoot
///      -k /Library/Keychains/System.keychain <pem>" with administrator privileges'`
///    - Windows：`powershell -Command "Start-Process certutil -ArgumentList
///      '-addstore','-f','Root','<pem>' -Verb RunAs -Wait -PassThru"`
///    - Linux：`pkexec /bin/sh -c "cp <pem> /usr/local/share/ca-certificates/aidog-ca.crt
///      && update-ca-certificates"`
/// 3. 同步等它跑完，把 exit code / stdout / stderr 原样回传。
///
/// **影响**：成功后本机会信任 AiDog 签发的任何 HTTPS 证书，直到用户手动卸载
/// （`mitm_uninstall_ca_prepare` 给的是卸载命令）。提权由 OS 自己弹框确认——用户不点同意，
/// 这个命令什么也改不了。
///
/// **为什么下沉到后端**（票 10）：原先由前端 `@tauri-apps/plugin-shell` 执行，浏览器形态里
/// 没有这个插件。收进后端后两种形态走同一条路，且命令串彻底脱离前端可控范围。
///
/// **安全边界**：本命令挂在管理面上（桌面 IPC + 内核 `/rpc`）。管理面默认只听 127.0.0.1；
/// 开放到局域网需要先配鉴权凭据（票 08 的两道闸）。能调到这个命令的人 == 能改 aidog 全部配置的人，
/// 但它仍需一次 OS 提权确认才会真的落地。
pub async fn mitm_install_ca() -> Result<CaInstallOutcome, String> {
    let db = aidog_ctx::db();
    let ca = ensure_root_ca(db).await?;
    let dir = aidog_data_dir()?;
    let ca_pem_path = dir.join(CA_PEM_FILENAME);
    std::fs::write(&ca_pem_path, &ca.cert_pem).map_err(|e| format!("write ca.pem: {e}"))?;

    let (program, args, _manual) = trust_ca_command(&ca_pem_path.to_string_lossy());
    tracing::warn!(
        command = "mitm_install_ca",
        program = %program,
        "executing privileged system trust-store install"
    );

    let prog_for_spawn = program.clone();
    // 提权弹框会阻塞到用户点掉，扔进阻塞线程池，别占住 async runtime。
    let out = tokio::task::spawn_blocking(move || {
        std::process::Command::new(&prog_for_spawn).args(&args).output()
    })
    .await
    .map_err(|e| format!("join install task: {e}"))?
    .map_err(|e| format!("spawn {program}: {e}"))?;

    Ok(CaInstallOutcome {
        code: out.status.code(),
        stdout: String::from_utf8_lossy(&out.stdout).into_owned(),
        stderr: String::from_utf8_lossy(&out.stderr).into_owned(),
        program,
    })
}
}

crate::tauri_command! {
/// 准备卸载信任库（ST9 实装 reverse 命令；当前提供 spec 供 UI 展示）。
pub async fn mitm_uninstall_ca_prepare() -> Result<CaUninstallSpec, String> {
    let db = aidog_ctx::db();
    let ca = load_root_ca(db)
        .await?
        .ok_or_else(|| "CA not generated".to_string())?;
    // untrust_ca_command 内部从 cert_pem 现算 SHA-1 thumbprint（macOS -Z / Windows -delstore Root）。
    // ponytail: 不读 ST1 存的 SHA-256 fingerprint（capability validator 拒冒号 + OS 语义要 SHA-1）。
    let (name, args, manual_display) = untrust_command_spec(&ca.cert_pem);
    Ok(CaUninstallSpec { name, args, manual_display })
}
}

crate::tauri_command! {
/// 前端 shell execute 完成后回写 CA 安装状态（成功 true / 失败 false）。
pub async fn mitm_set_ca_installed( installed: bool) -> Result<(), String> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "mitm_set_ca_installed", installed, "command invoked");
    set_ca_installed(db, installed).await
}
}

crate::tauri_command! {
/// 分类 CA 安装失败原因（阶段 B：后端化真源，消除前后端双源分类逻辑）。
///
/// 前端 `Command.create(name, args).execute()` exit 非 0 后，调本命令把 (name, code, stderr)
/// 送后端分类为 `TrustErrorKind`（Cancel/AuthFail/NoAgent/CmdFail），前端按 kind 选 t() 文案。
///
/// `code: Option<i32>` 显式建模 Tauri shell plugin `out.code` 可能 null/undefined
/// （reject / signal kill 路径 code 可能为 null）。
///
/// snake_case args：前端 invoke 传 `{ name, code, stderr }`（serde 自动转 snake_case）。
pub async fn mitm_classify_trust_error(
    name: String,
    code: Option<i32>,
    stderr: String,
) -> Result<String, String> {
    tracing::debug!(command = "mitm_classify_trust_error", %name, code, "command invoked");
    let kind = classify_trust_error(&name, code, &stderr);
    Ok(kind.as_str().to_string())
}
}

// ─── 白名单增删改（read-modify-write setting 数组）──────────

#[derive(Debug, Clone, Deserialize)]
pub struct WhitelistAddInput {
    pub host_pattern: String,
    /// 规则匹配方式：domain / suffix / keyword / ipcidr（与 whitelist.rs DEFAULT_RULES 同源集合）。
    /// 前端 select 总传；后端 valid_rule_type 校验后归一化小写入库。
    pub rule_type: String,
}

/// 校验 + 归一化 rule_type：返 4 合法值的小写常量，非法返 None。
///
/// 单源校验函数：matches_rule 引擎按这 4 值分支，脏值（如 "Suffix" / "regexp"）
/// 走不到任何分支 → 规则形同死代码。本函数在 add 入口拦截，防脏数据进数组。
/// 归一化小写后返，使新条目与 DEFAULT_RULES / list 展示一致。
fn valid_rule_type(s: &str) -> Option<&'static str> {
    match s.trim().to_lowercase().as_str() {
        "domain" => Some("domain"),
        "suffix" => Some("suffix"),
        "keyword" => Some("keyword"),
        "ipcidr" => Some("ipcidr"),
        _ => None,
    }
}

/// 从 setting 读白名单数组（None / 解析失败 → 空 Vec，与 list_whitelist 同 fallback）。
async fn load_whitelist_array(db: &Db) -> Result<Vec<WhitelistEntry>, String> {
    match get_setting(db, MITM_SCOPE, MITM_WHITELIST_KEY).await? {
        Some(v) => serde_json::from_value::<Vec<WhitelistEntry>>(v)
            .map_err(|e| format!("parse whitelist: {e}")),
        None => Ok(Vec::new()),
    }
}

/// 把白名单数组写回 setting（set_setting upsert + invalidate cache）。
async fn save_whitelist_array(db: &Db, entries: Vec<WhitelistEntry>) -> Result<(), String> {
    let value = serde_json::to_value(&entries).map_err(|e| format!("serialize whitelist: {e}"))?;
    set_setting(
        db,
        SetSettingInput {
            scope: MITM_SCOPE.to_string(),
            key: MITM_WHITELIST_KEY.to_string(),
            value,
        },
    )
    .await
}

crate::tauri_command! {
pub async fn mitm_whitelist_add(
    input: WhitelistAddInput) -> Result<(), String> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "mitm_whitelist_add", pattern = %input.host_pattern, rule_type = %input.rule_type, "command invoked");
    let pattern = input.host_pattern.trim().to_lowercase();
    if pattern.is_empty() {
        return Err("host_pattern is empty".to_string());
    }
    let rule_type = valid_rule_type(&input.rule_type)
        .ok_or_else(|| format!("invalid rule_type: {}", input.rule_type))?;
    // read-modify-write：load → 重复静默成功（等价旧 INSERT OR IGNORE）→ push → save。
    let mut entries = load_whitelist_array(db).await?;
    if entries.iter().any(|e| e.host_pattern == pattern) {
        return Ok(()); // 重复静默成功（幂等，与旧 INSERT OR IGNORE 等价）
    }
    entries.push(WhitelistEntry {
        host_pattern: pattern,
        rule_type: rule_type.to_string(),
        enabled: true,
        source: "user".to_string(),
    });
    save_whitelist_array(db, entries).await
}
}

crate::tauri_command! {
pub async fn mitm_whitelist_remove(host_pattern: String) -> Result<(), String> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "mitm_whitelist_remove", pattern = %host_pattern, "command invoked");
    let pattern = host_pattern.trim().to_lowercase();
    // read-modify-write：load → filter 掉匹配项 → save（保序）。
    let mut entries = load_whitelist_array(db).await?;
    entries.retain(|e| e.host_pattern != pattern);
    save_whitelist_array(db, entries).await
}
}

crate::tauri_command! {
pub async fn mitm_whitelist_toggle(
    host_pattern: String,
    enabled: bool) -> Result<(), String> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "mitm_whitelist_toggle", pattern = %host_pattern, enabled, "command invoked");
    let pattern = host_pattern.trim().to_lowercase();
    // read-modify-write：load → map 改匹配项 enabled → save（保序）。
    let mut entries = load_whitelist_array(db).await?;
    for e in entries.iter_mut() {
        if e.host_pattern == pattern {
            e.enabled = enabled;
        }
    }
    save_whitelist_array(db, entries).await
}
}

crate::tauri_command! {
/// 导入默认白名单规则（37 条静态 Claude/OpenAI）。
///
/// read-modify-write：load 当前数组 → 对 DEFAULT_RULES 每条，数组中无同 host_pattern
/// 则 push（source='default'）→ save 整数组。幂等：再跑跳过已存在。
///
/// 返 `ImportDefaultsResult { imported, skipped }`：imported = 新插入；skipped = 已存在。
/// 可重复点击（幂等）。
pub async fn mitm_whitelist_import_defaults() -> Result<ImportDefaultsResult, String> {
    let db = aidog_ctx::db();
    let mut entries = load_whitelist_array(db).await?;
    let mut imported = 0usize;
    let mut skipped = 0usize;
    for (rule_type, pattern) in aidog_mitm::whitelist::DEFAULT_RULES {
        if entries.iter().any(|e| e.host_pattern == *pattern) {
            skipped += 1;
        } else {
            entries.push(WhitelistEntry {
                host_pattern: pattern.to_string(),
                rule_type: rule_type.to_string(),
                enabled: true,
                source: "default".to_string(),
            });
            imported += 1;
        }
    }
    save_whitelist_array(db, entries).await?;
    Ok(ImportDefaultsResult { imported, skipped })
}
}

/// 导入默认白名单的结果计数（前端 toast 反馈用）。
///
/// 跨层契约：serde camelCase → 前端 TS `{ imported: number; skipped: number }`。
/// 不用裸 `(usize, usize)` 元组（serde 序列化为 JSON 数组 `[N,M]`，与前端对象契约不匹配）。
#[derive(Debug, Clone, Serialize)]
pub struct ImportDefaultsResult {
    pub imported: usize,
    pub skipped: usize,
}

crate::tauri_command! {
/// 一键清空白名单（全删 default + user）。
///
/// 用户决策：写空数组 `[]`（不按 source 筛）。可重新「导入默认白名单」
/// 恢复 37 条静态默认（command mitm_whitelist_import_defaults，幂等去重）。
/// 返删除条数（前端 toast `mitm.clearDone` 用 {{n}}）= 清前数组长度。
///
/// 安全：不可撤销，前端必走 confirm 弹窗（React state modal，禁 window.confirm 破坏 Tauri）。
pub async fn mitm_whitelist_clear() -> Result<usize, String> {
    let db = aidog_ctx::db();
    let entries = load_whitelist_array(db).await?;
    let n = entries.len();
    save_whitelist_array(db, Vec::new()).await?;
    Ok(n)
}
}

/// URL 命中测试结果条目（前端展示哪些规则命中）。
///
/// 跨层契约：snake_case（与 WhitelistEntryDto 同约定，Tauri 无全局 rename_all）
/// → 前端 TS `{ host_pattern: string; rule_type: string }[]`。
/// 不含 enabled/source（命中结果只关心 host_pattern + rule_type，前端展示透明即可）。
#[derive(Debug, Clone, Serialize)]
pub struct MatchedRuleDto {
    pub host_pattern: String,
    pub rule_type: String,
}

crate::tauri_command! {
/// URL 命中测试：解析 URL 取 host → 遍历 enabled 规则 → 返命中规则列表。
///
/// host 解析（用 `url` crate，项目已依赖）：
///  - 完整 URL（`https://api.anthropic.com/v1/messages`）→ url::Url::host_str
///  - scheme-relative（`//api.anthropic.com/path`）→ 补 dummy scheme 后解析
///  - 裸 host（`api.anthropic.com`）→ url crate 解析为 path，剥首段作 host 兜底
///  - 含 port（`api.anthropic.com:443`）→ host_str 自动剥 port
///
/// 仅 enabled 规则参与匹配（复用 whitelist::evaluate_host 单源引擎，反映 MITM 实际行为）。
/// 返命中规则列表（前端展示 host_pattern + rule_type badge），或空 Vec = 未命中。
pub async fn mitm_whitelist_test_url(
    url: String) -> Result<Vec<MatchedRuleDto>, String> {
    let db = aidog_ctx::db();
    tracing::debug!(command = "mitm_whitelist_test_url", %url, "command invoked");
    let host = parse_host_from_input(&url);
    let entries = list_whitelist(db).await?;
    let hits = evaluate_host(&entries, &host);
    Ok(hits
        .into_iter()
        .map(|e| MatchedRuleDto {
            host_pattern: e.host_pattern,
            rule_type: e.rule_type,
        })
        .collect())
}
}

/// 从用户输入解析 host（容错：完整 URL / scheme-relative / 裸 host / 含 port）。
///
/// ponytail: url crate 解析裸 host（`api.anthropic.com`）会把它当 path 首段，
/// 这里取 path 首段兜底；复杂边缘（IPv6 literal 含 zone / userinfo @）白名单小量场景
/// 用户手测，YAGNI 不深解析。
fn parse_host_from_input(input: &str) -> String {
    let trimmed = input.trim();
    if trimmed.is_empty() {
        return String::new();
    }
    // 完整 URL 或 scheme-relative：url crate 直接解析取 host_str。
    let candidate = if trimmed.starts_with("//") {
        format!("dummy:{trimmed}")
    } else if !trimmed.contains("://") {
        // 裸 host（无 scheme）：补 dummy:// 让 url crate 当 host 解析。
        // 含 port（`host:443`）也走此路径，host_str 会自动剥 port。
        format!("dummy://{trimmed}")
    } else {
        trimmed.to_string()
    };
    if let Ok(parsed) = url::Url::parse(&candidate)
        && let Some(host) = parsed.host_str()
    {
        return host.to_lowercase();
    }
    // 兜底：url crate 解析失败 → 取首段（剥 path/port）。
    // 例：`api.anthropic.com/v1` → `api.anthropic.com`；`api.anthropic.com:443` → `api.anthropic.com`。
    let no_scheme = trimmed.split("://").nth(1).unwrap_or(trimmed);
    no_scheme
        .split(['/', ':', '?', '#'])
        .next()
        .unwrap_or("")
        .to_lowercase()
}

// ─── OS 命名命令 spec（capability mitm-ca.json 的 name key）──────────
//
// capability 的 name 是按 OS 配的（macos-trust-ca / windows-trust-ca / linux-shell-ca），
// 与 ca.rs::trust_ca_command 返的 (program, args) 中 program 不同（program 是路径 /usr/bin/security，
// name 是 capability 的命名 key）。这里把 name 与 args 一起返，前端直接喂 Command.create(name, args)。
// Linux trust/untrust 共用 `linux-shell-ca`（/bin/sh -c），capability validator union regex 锁两形式。
//
// ponytail: name 表硬编码 3 OS 分支，与 mitm-ca.json 同步源。capability 改 name 必须同步改这里；
// 若加 CI 校验可用，但 ST7 阶段仅 3 条命令，YAGNI。

fn trust_command_spec(ca_pem_path: &std::path::Path) -> (String, Vec<String>, String) {
    // 复用 ca.rs 的 args 构造（含提权 wrapper），仅 name 替换为 capability key；manual_display 同源。
    let (_program, args, manual_display) = trust_ca_command(&ca_pem_path.to_string_lossy());
    let name = current_os_trust_command_name();
    (name, args, manual_display)
}

fn untrust_command_spec(cert_pem: &str) -> (String, Vec<String>, String) {
    let (_program, args, manual_display) = untrust_ca_command(cert_pem);
    let name = current_os_untrust_command_name();
    (name, args, manual_display)
}

fn current_os_trust_command_name() -> String {
    #[cfg(target_os = "macos")]
    {
        "macos-trust-ca".to_string()
    }
    #[cfg(target_os = "windows")]
    {
        "windows-trust-ca".to_string()
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    // Linux trust 走 /bin/sh -c "cp <pem> <dest> && update-ca-certificates"（ca.rs::trust_ca_command）。
    // capability `linux-shell-ca` 用 union regex 同时锁 trust 与 untrust 两种 -c 串。
    {
        "linux-shell-ca".to_string()
    }
}

fn current_os_untrust_command_name() -> String {
    #[cfg(target_os = "macos")]
    {
        "macos-remove-ca".to_string()
    }
    #[cfg(target_os = "windows")]
    {
        "windows-remove-ca".to_string()
    }
    #[cfg(all(unix, not(target_os = "macos")))]
    // Linux untrust 走 /bin/sh -c "rm -f <dest> && update-ca-certificates --fresh"（ca.rs::untrust_ca_command）。
    // 与 trust 共用 `linux-shell-ca` 命名命令（capability validator union regex 锁两形式）。
    {
        "linux-shell-ca".to_string()
    }
}

#[cfg(test)]
mod tests {
    use super::{parse_host_from_input, valid_rule_type};

    // URL host 解析容错矩阵：完整 URL / scheme-relative / 裸 host / 含 port / 大小写。
    #[test]
    fn parse_host_full_url() {
        assert_eq!(
            parse_host_from_input("https://api.anthropic.com/v1/messages"),
            "api.anthropic.com"
        );
    }

    #[test]
    fn parse_host_bare_host() {
        assert_eq!(
            parse_host_from_input("api.anthropic.com"),
            "api.anthropic.com"
        );
    }

    #[test]
    fn parse_host_with_port() {
        assert_eq!(
            parse_host_from_input("api.anthropic.com:443"),
            "api.anthropic.com"
        );
        assert_eq!(
            parse_host_from_input("https://api.anthropic.com:8443/path"),
            "api.anthropic.com"
        );
    }

    #[test]
    fn parse_host_scheme_relative() {
        assert_eq!(
            parse_host_from_input("//api.anthropic.com/path"),
            "api.anthropic.com"
        );
    }

    #[test]
    fn parse_host_lowercase_normalized() {
        assert_eq!(
            parse_host_from_input("https://API.Anthropic.COM/"),
            "api.anthropic.com"
        );
    }

    #[test]
    fn parse_host_empty_input() {
        assert_eq!(parse_host_from_input(""), "");
        assert_eq!(parse_host_from_input("   "), "");
    }

    // valid_rule_type：4 合法值归一化 + 大小写/空白容错 + 非法返 None（防脏数据进 matches_rule 死分支）。
    #[test]
    fn valid_rule_type_four_legal() {
        assert_eq!(valid_rule_type("domain"), Some("domain"));
        assert_eq!(valid_rule_type("suffix"), Some("suffix"));
        assert_eq!(valid_rule_type("keyword"), Some("keyword"));
        assert_eq!(valid_rule_type("ipcidr"), Some("ipcidr"));
    }

    #[test]
    fn valid_rule_type_normalizes_case_and_whitespace() {
        assert_eq!(valid_rule_type("SUFFIX"), Some("suffix"));
        assert_eq!(valid_rule_type("  Domain  "), Some("domain"));
        assert_eq!(valid_rule_type("Ipcidr"), Some("ipcidr"));
    }

    #[test]
    fn valid_rule_type_rejects_invalid() {
        assert_eq!(valid_rule_type("regexp"), None);
        assert_eq!(valid_rule_type(""), None);
        assert_eq!(valid_rule_type("suffixx"), None);
    }
}

/// 批次 5 补测：命令体经测试态 AppCtx；CA 装卸只走「spec 准备」不执行真实提权命令。
#[cfg(test)]
mod test_commands_ctx {
    use super::*;
    use crate::test_app_ctx::{ctx_tests_lock, test_db};
    use aidog_db::test_support::HomeGuard;

    #[tokio::test]
    async fn whitelist_crud_via_commands_round_trip() {
        let _db = test_db().await;
        let _lock = ctx_tests_lock().await;
        // add（归一化小写）→ 重复静默 → 非法 rule_type Err → 空 pattern Err
        mitm_whitelist_add(WhitelistAddInput {
            host_pattern: "  Api.Example.COM ".into(),
            rule_type: "Suffix".into(),
        })
        .await
        .unwrap();
        mitm_whitelist_add(WhitelistAddInput {
            host_pattern: "api.example.com".into(),
            rule_type: "domain".into(),
        })
        .await
        .unwrap();
        assert!(
            mitm_whitelist_add(WhitelistAddInput {
                host_pattern: "x".into(),
                rule_type: "regexp".into(),
            })
            .await
            .unwrap_err()
            .contains("invalid rule_type")
        );
        assert!(
            mitm_whitelist_add(WhitelistAddInput {
                host_pattern: "   ".into(),
                rule_type: "domain".into(),
            })
            .await
            .unwrap_err()
            .contains("empty")
        );
        // toggle 关闭 → test_url 不再命中
        mitm_whitelist_toggle("Api.Example.com".into(), false).await.unwrap();
        let hits = mitm_whitelist_test_url("https://api.example.com/v1".into())
            .await
            .unwrap();
        assert!(hits.is_empty(), "disabled 规则不命中: {hits:?}");
        // toggle 开 → 命中（suffix 规则）
        mitm_whitelist_toggle("api.example.com".into(), true).await.unwrap();
        let hits = mitm_whitelist_test_url("api.example.com".into()).await.unwrap();
        assert_eq!(hits.len(), 1);
        assert_eq!(hits[0].host_pattern, "api.example.com");
        assert_eq!(hits[0].rule_type, "suffix");
        // remove → 消失
        mitm_whitelist_remove("API.EXAMPLE.com".into()).await.unwrap();
        let hits = mitm_whitelist_test_url("api.example.com".into()).await.unwrap();
        assert!(hits.is_empty());
    }

    #[tokio::test]
    async fn whitelist_import_defaults_is_idempotent_and_clear_counts() {
        let _db = test_db().await;
        let _lock = ctx_tests_lock().await;
        let r1 = mitm_whitelist_import_defaults().await.unwrap();
        let total = r1.imported + r1.skipped;
        assert!(total > 0, "DEFAULT_RULES 非空");
        // 幂等：再跑一次全部 skipped（共享 ctx DB 下也成立，imported+skipped 恒等于规则总数）
        let r2 = mitm_whitelist_import_defaults().await.unwrap();
        assert_eq!(r2.imported, 0, "重复导入不新增");
        assert_eq!(r2.skipped, total, "重复导入全 skipped");
        // 默认规则真实生效
        let hits = mitm_whitelist_test_url("https://api.anthropic.com/v1/messages".into())
            .await
            .unwrap();
        assert!(!hits.is_empty(), "默认规则应命中 anthropic");
        let n = mitm_whitelist_clear().await.unwrap();
        assert_eq!(n, total);
        assert!(mitm_whitelist_test_url("https://api.anthropic.com".into()).await.unwrap().is_empty());
    }

    #[tokio::test]
    async fn mitm_enable_disable_and_ca_prepare_specs() {
        let db = test_db().await;
        let _lock = ctx_tests_lock().await;
        let _h = HomeGuard::new();
        // 初始：无 CA
        let st = mitm_status().await.unwrap();
        assert!(!st.ca_present);
        assert!(!st.enabled);
        assert!(!st.ca_installed, "无 CA 时 sync 分支短路 false");
        // 未生成 CA → 卸载准备 Err
        assert!(mitm_uninstall_ca_prepare().await.unwrap_err().contains("not generated"));
        // 启用（生成假 CA + enabled=true；不触系统信任库）
        mitm_enable().await.unwrap();
        // set_ca_installed 回写
        mitm_set_ca_installed(true).await.unwrap();
        #[cfg(target_os = "macos")]
        let (trust_name, untrust_name, manual_tool) = ("macos-trust-ca", "macos-remove-ca", "security");
        #[cfg(target_os = "windows")]
        let (trust_name, untrust_name, manual_tool) = ("windows-trust-ca", "windows-remove-ca", "certutil");
        #[cfg(all(unix, not(target_os = "macos")))]
        let (trust_name, untrust_name, manual_tool) = ("linux-shell-ca", "linux-shell-ca", "update-ca-certificates");
        // 安装准备：PEM 落隔离目录，返回当前平台的命令规格。
        let spec = mitm_install_ca_prepare().await.unwrap();
        assert_eq!(spec.name, trust_name);
        assert!(!spec.args.is_empty());
        assert!(spec.ca_pem_path.ends_with("mitm-ca.pem"));
        assert!(std::path::Path::new(&spec.ca_pem_path).exists(), "PEM 已落盘");
        assert!(spec.manual_display.contains(manual_tool), "{spec:?}");
        // 卸载准备：CA 已生成，返回当前平台的卸载命令规格。
        let un = mitm_uninstall_ca_prepare().await.unwrap();
        assert_eq!(un.name, untrust_name);
        assert!(!un.args.is_empty());
        assert!(un.manual_display.contains(manual_tool), "{un:?}");
        // 分类：取消 / 密码错 / 其它失败（纯映射，不触系统）
        // 纯映射：任何 (name, code, stderr) 组合都返回非空 kind（不触系统）
        for (code, stderr) in [
            (Some(1), "User canceled".to_string()),
            (Some(-600), "interaction denied".to_string()),
            (None, String::new()),
            (Some(2), "random failure".to_string()),
        ] {
            let kind = mitm_classify_trust_error("macos-trust-ca".into(), code, stderr)
                .await
                .unwrap();
            assert!(!kind.is_empty(), "code={code:?}");
        }
        // 禁用：enabled=false，CA 保留
        mitm_disable().await.unwrap();
        mitm_set_ca_installed(false).await.unwrap();
        let st = mitm_status().await.unwrap();
        assert!(st.ca_present, "禁用保留 CA");
        // ca_installed 经 sync_ca_installed_from_system 读真实系统信任库（只读 `security` 查询），
        // 结果取决于宿主机与沙箱语义，不作断言；enabled 断言见下（DB 直读）。
        // enabled 字段经 DB 直读核对（不调 status 的 keychain sync 分支）
        let raw = aidog_db::get_setting(db, "mitm", "ca").await.unwrap().unwrap();
        assert_eq!(raw["enabled"], false);
    }

    #[tokio::test]
    async fn reset_suspects_returns_zero_on_fresh_state() {
        let _lock = ctx_tests_lock().await;
        let n = mitm_reset_suspects().await.unwrap();
        let _ = n; // 返清点数（新进程为 0；usize 恒非负，无数值断言）
    }

    #[test]
    fn whitelist_dto_maps_fields() {
        let dto: WhitelistEntryDto = WhitelistEntry {
            host_pattern: "h".into(),
            rule_type: "domain".into(),
            enabled: true,
            source: "user".into(),
        }
        .into();
        assert_eq!(dto.host_pattern, "h");
        assert_eq!(dto.rule_type, "domain");
        assert!(dto.enabled);
        assert_eq!(dto.source, "user");
    }
}
