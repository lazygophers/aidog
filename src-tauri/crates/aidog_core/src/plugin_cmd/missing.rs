//! 缺插件清单：用户已有平台所用的 code 中，没有对应已安装插件的那些，以及应装的包 id。
//!
//! 平台预设已不随程序编译（内置包启动时验签安装，其余包走插件市场）。老用户升级后不主动
//! 安装插件，由本清单驱动提醒界面。code → 包 id 映射取自编译进程序的官方市场清单
//! `plugins/index.json` 的 `codes` 字段，不在代码里写平台名。

use std::collections::HashSet;

use serde::Serialize;
use ts_rs::TS;

/// 编进程序的官方市场清单（与线上同一份文件）。
const OFFICIAL_INDEX: &str = include_str!("../../../../../plugins/index.json");

/// 一个缺插件的平台 code 与应安装的包 id。
#[derive(Debug, Clone, PartialEq, Eq, Serialize, TS)]
#[ts(export, export_to = "../../../../src/services/api/types/generated/")]
pub struct MissingPluginPlatform {
    pub code: String,
    pub package_id: String,
}

/// 清单文本 → `(包 id, 该包声明的平台 code)` 列表；解析失败返回空（清单坏了不让命令报错）。
pub(super) fn parse_code_map(index_json: &str) -> Vec<(String, Vec<String>)> {
    let Ok(serde_json::Value::Array(items)) = serde_json::from_str::<serde_json::Value>(index_json) else {
        return Vec::new();
    };
    items
        .iter()
        .filter_map(|item| {
            let id = item.get("id")?.as_str()?.to_string();
            let codes = item
                .get("codes")?
                .as_array()?
                .iter()
                .filter_map(|c| c.as_str().map(str::to_owned))
                .collect();
            Some((id, codes))
        })
        .collect()
}

/// 纯函数核心：在用 code 中，未被已安装插件占有、且清单里有对应包的，按 code 升序返回。
/// 清单里没有的 code（自建 / mock / 未知协议）不属于任何官方包，不提醒。
pub(super) fn missing_in(
    in_use: &HashSet<String>,
    installed_codes: &HashSet<String>,
    catalog: &[(String, Vec<String>)],
) -> Vec<MissingPluginPlatform> {
    let mut out: Vec<MissingPluginPlatform> = in_use
        .iter()
        .filter(|code| !installed_codes.contains(*code))
        .filter_map(|code| {
            catalog
                .iter()
                .find(|(_, codes)| codes.contains(code))
                .map(|(id, _)| MissingPluginPlatform { code: code.clone(), package_id: id.clone() })
        })
        .collect();
    out.sort_by(|a, b| a.code.cmp(&b.code));
    out
}

pub(super) async fn missing_plugin_platforms(db: &aidog_db::Db) -> Result<Vec<MissingPluginPlatform>, String> {
    let in_use = aidog_db::platform_codes_in_use(db).await?;
    let installed: HashSet<String> = aidog_db::list_plugin_entries(db)
        .await?
        .into_iter()
        .filter(|e| e.kind == "platform" && !e.code.is_empty())
        .map(|e| e.code)
        .collect();
    Ok(missing_in(&in_use, &installed, &parse_code_map(OFFICIAL_INDEX)))
}
