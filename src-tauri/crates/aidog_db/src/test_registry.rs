#![cfg(test)]
use super::*;

/// 全部插件包合成的 presets 文档（替代原编译期 `presets()`；编译期清单已空）。
fn presets() -> &'static Value {
    crate::test_support::package_presets()
}

/// 全部包的平台预设 `(code, platform.json 文本)`。
fn pkg_platforms() -> &'static [(&'static str, &'static str)] {
    static V: std::sync::OnceLock<Vec<(&'static str, &'static str)>> = std::sync::OnceLock::new();
    V.get_or_init(|| {
        crate::test_support::package_platform_files()
            .iter()
            .map(|(c, j)| (c.as_str(), j.as_str()))
            .collect()
    })
}

/// 全部包的模型条目 `(code, 文件名, 条目文本)`；文件名 = model_id + `.json`。
fn pkg_models() -> &'static [(&'static str, &'static str, &'static str)] {
    static V: std::sync::OnceLock<Vec<(&'static str, &'static str, &'static str)>> = std::sync::OnceLock::new();
    V.get_or_init(|| {
        crate::test_support::package_model_files()
            .iter()
            .map(|(c, id, j)| (c.as_str(), &*Box::leak(format!("{id}.json").into_boxed_str()), j.as_str()))
            .collect()
    })
}

const LOCALES: [&str; 8] = [
    "en-US", "zh-Hans", "ar-SA", "fr-FR", "de-DE", "ru-RU", "ja-JP", "es-ES",
];

fn protocols() -> &'static Map<String, Value> {
    presets()["protocols"]
        .as_object()
        .expect("protocols object")
}

#[test]
fn index_platform_list_matches_platform_files() {
    let index = parse("index.json", INDEX_JSON);
    let listed: Vec<&str> = index["platforms"]
        .as_array()
        .expect("platforms array")
        .iter()
        .map(|p| p["code"].as_str().expect("code"))
        .collect();
    let mut found: Vec<&str> = PLATFORM_FILES.iter().map(|(c, _)| *c).collect();
    found.sort_unstable();
    assert_eq!(
        listed, found,
        "index.json 平台清单须与 platforms/*/platform.json 一致"
    );
    // 平台数据已全部迁入插件包：编译期 registry 清单必须为空（再有平台落进来即回退了插件化）。
    assert!(
        found.is_empty(),
        "编译期 registry 不应再承载平台，应放进 plugins/<id>/package.json: {found:?}"
    );
    assert!(bundled_index().is_empty());
}

/// index.json 的 `models` 数组是远程同步的逐文件拉取清单：漏一个文件 = 该模型永远同步不下来，
/// 而 bundled 读取层照样有（build.rs 自动发现），线上才暴露。这里锁死两者零差集。
#[test]
fn index_model_list_matches_model_files() {
    let mut on_disk: std::collections::BTreeMap<&str, Vec<&str>> =
        std::collections::BTreeMap::new();
    for (code, file, _) in MODEL_FILES {
        on_disk.entry(code).or_default().push(file);
    }
    for e in bundled_index() {
        let mut listed = e.models.clone();
        listed.sort();
        let mut found = on_disk.remove(e.code.as_str()).unwrap_or_default();
        found.sort_unstable();
        assert_eq!(
            listed, found,
            "{} 的 index.json models 清单与磁盘文件不一致",
            e.code
        );
    }
    assert!(
        on_disk.is_empty(),
        "这些平台目录未登记进 index.json: {:?}",
        on_disk.keys()
    );
}

/// 所有登记平台必带 platform.json；`pricing_only` 只允许纯协议豁免（现应为空）。
/// 编译期 registry 现为空，本断言守住机制（清单一致性由上一条覆盖）。
#[test]
fn every_platform_entry_carries_platform_file() {
    let idx = bundled_index();
    let po = idx
        .iter()
        .filter(|e| e.platform_file.is_none())
        .collect::<Vec<_>>();
    assert!(
        po.is_empty(),
        "非纯协议平台不得豁免 platform.json: {:?}",
        po.iter().map(|e| e.code.clone()).collect::<Vec<_>>()
    );
}

/// DB 同步后的 presets 文档与 bundled 同形状；单份脏 JSON 只丢该协议，不炸整篇。
#[test]
fn presets_doc_skips_unparsable_entry() {
    let doc = presets_doc(
        [("good", r#"{"name":{"en-US":"Good"}}"#), ("bad", "{oops")],
        Value::from(7),
    );
    assert_eq!(doc["version"], Value::Null);
    assert_eq!(doc["last_updated"], 7);
    let p = doc["protocols"].as_object().expect("protocols");
    assert_eq!(p.len(), 1);
    assert_eq!(p["good"]["name"]["en-US"], "Good");
}

#[test]
fn every_protocol_has_full_brand_fields() {
    for (code, entry) in protocols() {
        for field in ["logo_url", "homepage", "color"] {
            assert!(entry[field].is_string(), "{code}.{field} 须为字符串");
        }
        assert!(entry["keywords"].is_array(), "{code}.keywords 须为数组");
        assert!(
            entry["source_urls"]["docs"].is_string(),
            "{code}.source_urls.docs 缺失"
        );
        for l in LOCALES {
            let name = entry["name"][l].as_str().unwrap_or("");
            assert!(!name.trim().is_empty(), "{code}.name.{l} 缺失或空");
        }
        assert!(
            !entry["homepage"].as_str().expect("homepage").is_empty(),
            "{code}.homepage 空"
        );
        assert!(
            !entry["color"].as_str().expect("color").is_empty(),
            "{code}.color 空"
        );
    }
}

#[test]
fn known_simpleicons_slugs_are_valid() {
    // 只校验 registry 中手填过、且 Simple Icons 已收录的 slug；空值仍走 favicon/clearbit/首字母 fallback。
    let allowed = [
        "alibabacloud",
        "anthropic",
        "baidu",
        "bytedance",
        "claude",
        "claudecode",
        "cline",
        "codemirror",
        "deepseek",
        "googlegemini",
        "meta",
        "minimax",
        "mistralai",
        "modelscope",
        "moonshotai",
        "nebula",
        "nvidia",
        "opencode",
        "openrouter",
        "xiaomi",
        "zdotai",
        "zai",
    ];
    let allowed: std::collections::BTreeSet<_> = allowed.into_iter().collect();

    for (code, entry) in protocols() {
        let slug = entry["logo_url"].as_str().expect("logo_url").trim();
        if slug.is_empty() {
            continue;
        }
        assert!(
            allowed.contains(slug),
            "{code}.logo_url `{slug}` 不在已核验 Simple Icons slug 白名单"
        );
    }
}

/// build.rs 生成的模型文件相对路径必须用 `/`（Windows 上 `strip_prefix` 会留 `\`，
/// 与 index.json 清单零差集断言不符，且远程同步会拼出 404 的 URL）。
#[test]
fn model_file_paths_use_forward_slash() {
    for (code, file, _) in MODEL_FILES {
        assert!(!file.contains('\\'), "{code}/{file} 路径分隔符须归一成 /");
    }
}

/// 票 13-C：更新的 DB 行覆盖 bundled 同 code，bundled 里 DB 缺的补齐。
#[test]
fn merge_presets_doc_unions_db_over_bundled() {
    // DB 一行都没有 → 与 bundled 逐字节相同（bundled 取包夹具清单）
    assert_eq!(
        merge_presets_doc_from(pkg_platforms(), [], None)["protocols"],
        presets_doc(pkg_platforms().iter().copied(), Value::Null)["protocols"]
    );
    assert_eq!(merge_presets_doc([], None).to_string(), presets_json());

    let newer = r#"{"last_updated":9999999999,"homepage":"https://from-db"}"#;
    let doc = merge_presets_doc_from(pkg_platforms(), [("anthropic", newer)], Some(9_999_999_999));
    let p = doc["protocols"].as_object().expect("protocols");
    // 覆盖：DB 那条整份替换
    assert_eq!(p["anthropic"]["homepage"], "https://from-db");
    // 补齐：DB 没有的协议照样在
    assert_eq!(p.len(), pkg_platforms().len());
    assert!(p["openai"]["homepage"].is_string());
    assert_eq!(doc["last_updated"], 9_999_999_999i64);
}

/// 同步源（上游仓库）比二进制里的 bundled 旧时，DB 行不得覆盖——否则二进制新增的字段
/// （如 quota_scripts / plan_quotas）被旧行整篇盖掉，界面上表现为该能力凭空消失。
#[test]
fn merge_presets_doc_keeps_newer_bundled_over_stale_db_row() {
    let bundled_stamp = presets()["protocols"]["kimi_coding"]["last_updated"]
        .as_i64()
        .expect("bundled kimi_coding 须带 last_updated");
    let stale = format!(
        r#"{{"last_updated":{},"homepage":"https://stale"}}"#,
        bundled_stamp - 1
    );
    let doc = merge_presets_doc_from(pkg_platforms(), [("kimi_coding", stale.as_str())], Some(bundled_stamp - 1));
    // 旧行被忽略：bundled 的 quota_scripts 仍在，homepage 不是旧行那个
    assert_ne!(doc["protocols"]["kimi_coding"]["homepage"], "https://stale");
    assert!(doc["protocols"]["kimi_coding"]["quota_scripts"].is_array());
    // 文档级 last_updated 取 bundled 与 DB 的较大值
    assert!(doc["last_updated"].as_i64().unwrap() >= bundled_stamp - 1);
    // 无 last_updated 的旧行（戳缺失按 0 处理）同样不覆盖
    let doc2 = merge_presets_doc_from(
        pkg_platforms(),
        [("kimi_coding", r#"{"homepage":"https://nostamp"}"#)],
        Some(1),
    );
    assert_ne!(
        doc2["protocols"]["kimi_coding"]["homepage"],
        "https://nostamp"
    );
}

/// 票 13-D：DB 同步下来的端点覆盖编译期内置那份，`endpoints_locked` 保存不再把
/// 用户端点重置回二进制里的旧 `base_url`。
#[test]
fn endpoints_follow_db_synced_preset() {
    let bundled = endpoints_in(presets(), "anthropic").unwrap_or_default();
    assert!(!bundled.is_empty());
    assert_ne!(bundled[0].base_url, "https://db.example/v1");

    let patched = r#"{"last_updated":9999999999,"endpoints":{"default":[{"protocol":"anthropic","base_url":"https://db.example/v1"}]}}"#;
    let merged = merge_presets_doc_from(pkg_platforms(), [("anthropic", patched)], Some(9_999_999_999));
    let got = endpoints_in(&merged, "anthropic").unwrap_or_default();
    assert_eq!(got.len(), 1);
    assert_eq!(got[0].base_url, "https://db.example/v1");
    // 未被 DB 覆盖的协议照旧走 bundled 端点
    let urls = |d: &Value| {
        endpoints_in(d, "openai")
            .unwrap_or_default()
            .iter()
            .map(|e| e.base_url.clone())
            .collect::<Vec<_>>()
    };
    assert_eq!(urls(&merged), urls(presets()));
}

/// R12：`endpoints_locked()` 协议保存时强制用 preset 端点，读空会清空用户端点。
#[test]
fn default_endpoints_present_for_direct_vendors() {
    // 平台预设来自插件包：装入全量包数据的缓存后再读，等价于内置包启动安装后的运行态。
    let _cache = crate::test_support::all_packages_cache_blocking();
    for code in [
        "anthropic",
        "openai",
        "gemini",
        "deepseek",
        "kimi_coding",
        "minimax_coding",
    ] {
        assert!(
            !default_endpoints(code).is_empty(),
            "{code} 默认端点不可为空"
        );
    }
}

/// glm_coding 是唯一带 peak 与 models.peak 的协议（路由/计费硬依赖）。
/// 它由内置智谱插件提供，不在编译期 registry 里：断言对象是签名包清单。
#[test]
fn glm_coding_keeps_peak_branches() {
    let pkg: Value = serde_json::from_str(crate::test_support::ZHIPU_PACKAGE_JSON).unwrap();
    let glm = pkg["entries"]
        .as_array()
        .unwrap()
        .iter()
        .find(|e| e["code"] == "glm_coding")
        .map(|e| &e["preset"])
        .expect("zhipu 包含 glm_coding");
    assert!(glm["peak"].as_array().is_some_and(|a| !a.is_empty()));
    assert_eq!(
        glm["models"]["peak"]["default"],
        serde_json::json!(["glm-5.3-flash"])
    );
    assert_eq!(glm["is_coding_plan"], true);
    // 编译期 registry 里再无任何 models.peak 分支：该能力只来自插件包。
    assert!(
        crate::registry::presets()["protocols"]
            .as_object()
            .is_none_or(|m| m.values().all(|p| p["models"].get("peak").is_none())),
        "内置 registry 不应再带 models.peak"
    );
}

/// siliconflow 官方 per-model 时段价（registry-计费形状扩展 票 01；一手出处
/// https://siliconflow.cn/pricing 2026-11-07 raw curl）。官方按「模型 × 时段」独立定价：
/// - tencent/Hunyuan-A13B-Instruct：峰（北京 9-18）on 1.0/4.0，off 0.8/3.2 CNY/M → 比值 ×1.25
/// - DeepSeek-V4-Flash（官方展示名；objectName 请求 id 为 `deepseek-ai/DeepSeek-V4-Flash-0731`）：
///   峰（北京 8-24∪0-2）on 3/9/0.3，off 1.5/4.5/0.15 CNY/M → ×2.0
/// - DeepSeek-V4.1-Flash：同窗口 on 2/8/0.04，off 1/4/0.02 CNY/M → ×2.0
///   条目价落官方 off-peak 价（deepseek 平台先例），峰价 = 条目价 × 窗口倍率（比值恰为
///   1.25 / 2.0，无需 per-model price.peak 绝对价）。条目单价 = 官方 CNY/M × 1e-6 原币落库
///   （票 04 起 CNY 条目一律存原币；运行时 ÷CNY_PER_USD(6.6675) 换算 USD 计费）。
#[test]
fn siliconflow_per_model_peak_pricing() {
    let sf = &protocols()["siliconflow"];
    let windows = sf["peak"].as_array().expect("siliconflow peak 窗口数组");
    assert_eq!(
        windows.len(),
        2,
        "官方时段价只有 hunyuan 与 deepseek-flash 两组；增删窗口先核官方定价页"
    );
    let (hy, ds) = (&windows[0], &windows[1]);
    assert_eq!(
        hy["start_hour"],
        serde_json::json!(9),
        "hunyuan 高峰起点：北京 9 点"
    );
    assert_eq!(
        hy["end_hour"],
        serde_json::json!(18),
        "hunyuan 高峰终点：北京 18 点"
    );
    assert_eq!(hy["multiplier"], serde_json::json!(1.25));
    assert_eq!(hy["timezone"], serde_json::json!("Asia/Shanghai"));
    assert_eq!(
        hy["models"],
        serde_json::json!(["tencent/Hunyuan-A13B-Instruct"])
    );
    assert_eq!(
        ds["start_hour"],
        serde_json::json!(8),
        "deepseek flash 高峰起点（跨天窗 8→2）"
    );
    assert_eq!(
        ds["end_hour"],
        serde_json::json!(2),
        "deepseek flash 跨天终点：覆盖 8-24∪0-2"
    );
    assert_eq!(ds["multiplier"], serde_json::json!(2.0));
    assert_eq!(ds["timezone"], serde_json::json!("Asia/Shanghai"));
    assert_eq!(
        ds["models"],
        serde_json::json!([
            "deepseek-ai/DeepSeek-V4-Flash-0731",
            "deepseek-ai/DeepSeek-V4.1-Flash"
        ])
    );
    // 条目价 = 官方 off-peak 价（CNY/M × 1e-6 原币 CNY/token，票 04）
    let price_of = |rel: &str| {
        let (_, _, json) = pkg_models()
            .iter()
            .find(|(c, f, _)| *c == "siliconflow" && *f == rel)
            .unwrap_or_else(|| panic!("siliconflow 缺模型条目 {rel}"));
        serde_json::from_str::<Value>(json).expect("model json")["price"].clone()
    };
    let approx = |a: f64, b: f64| (a - b).abs() <= b * 1e-9;
    let p = price_of("deepseek-ai/DeepSeek-V4-Flash-0731.json");
    assert!(
        approx(p["input"].as_f64().unwrap(), 1.5e-6),
        "v4-0731 input"
    );
    assert!(
        approx(p["output"].as_f64().unwrap(), 4.5e-6),
        "v4-0731 output"
    );
    assert!(
        approx(p["cache_read"].as_f64().unwrap(), 0.15e-6),
        "v4-0731 cache_read"
    );
    let p = price_of("deepseek-ai/DeepSeek-V4.1-Flash.json");
    assert!(
        approx(p["input"].as_f64().unwrap(), 1.0e-6),
        "v4.1-flash input"
    );
    assert!(
        approx(p["output"].as_f64().unwrap(), 4.0e-6),
        "v4.1-flash output"
    );
    assert!(
        approx(p["cache_read"].as_f64().unwrap(), 0.02e-6),
        "v4.1-flash cache_read"
    );
    // hunyuan 条目维持官方 off 价（0.8 / 3.2 CNY/M），无 cache_read（官方无缓存计价行）
    let p = price_of("tencent/Hunyuan-A13B-Instruct.json");
    assert!(approx(p["input"].as_f64().unwrap(), 0.8e-6));
    assert!(approx(p["output"].as_f64().unwrap(), 3.2e-6));
    assert_eq!(
        p["cache_read"],
        serde_json::json!(0),
        "hunyuan 官方无缓存计价行 = 0，禁缺键回落兜底单价"
    );
}

/// devin 官方双档价（促销档 → list 档）：docs.devin.ai/desktop/models 页内嵌
/// modelCostData（TEAMS_TIER_DEVIN_ENTERPRISE 档，2026-11-07 raw curl 一手）。
/// SWE-2 三档推理变体（medium/high/max）token 单价相同，现促销价至 2026-12-31（Pacific），
/// 2027-01-01 08:00 UTC 起 list 价 —— time_tiers 表达后半段；swe-check 官方全 0 价
/// （Quick Review 免费）→ `free: true` 显式免费（全 0 未标 free 会回落兜底单价）。
#[test]
fn devin_swe2_promo_list_tiers() {
    let approx = |a: f64, b: f64| (a - b).abs() <= b * 1e-9;
    let price_of = |rel: &str| {
        let (_, _, json) = pkg_models()
            .iter()
            .find(|(c, f, _)| *c == "devin" && *f == rel)
            .unwrap_or_else(|| panic!("devin 缺模型条目 {rel}"));
        serde_json::from_str::<Value>(json).expect("model json")["price"].clone()
    };
    for uid in ["swe-2-medium.json", "swe-2-high.json", "swe-2-max.json"] {
        let p = price_of(uid);
        assert!(
            approx(p["input"].as_f64().unwrap(), 0.5e-6),
            "{uid} 促销 input 0.50 $/M"
        );
        assert!(
            approx(p["output"].as_f64().unwrap(), 2.5e-6),
            "{uid} 促销 output 2.50 $/M"
        );
        assert!(
            approx(p["cache_read"].as_f64().unwrap(), 0.05e-6),
            "{uid} 促销 cache_read 0.05 $/M"
        );
        let tiers = p["time_tiers"]
            .as_array()
            .expect("time_tiers 数组（促销→list 双档）");
        assert_eq!(tiers.len(), 1, "{uid} 只有一档 list 价，增删先核官方定价页");
        let t = &tiers[0];
        assert_eq!(
            t["start_at"],
            serde_json::json!(1798790400),
            "{uid} list 起点 2027-01-01 08:00 UTC（促销至 2026-12-31 Pacific）"
        );
        assert!(
            approx(t["input"].as_f64().unwrap(), 3.0e-6),
            "{uid} list input 3.00 $/M"
        );
        assert!(
            approx(t["output"].as_f64().unwrap(), 15.0e-6),
            "{uid} list output 15.00 $/M"
        );
        assert!(
            approx(t["cache_read"].as_f64().unwrap(), 0.3e-6),
            "{uid} list cache_read 0.30 $/M"
        );
    }
    let p = price_of("swe-check.json");
    assert_eq!(
        p["free"],
        serde_json::json!(true),
        "swe-check 全 0 价须显式 free，否则回落兜底单价"
    );
    assert_eq!(p["input"], serde_json::json!(0.0));
    assert_eq!(p["output"], serde_json::json!(0.0));
}

/// 票 registry-计费形状扩展 05：devin 官方 uid 无 devin- 前缀（modelCostData model_uid
/// 字面，docs.devin.ai/desktop/models 2026-11-07 raw curl 一手），三个旧条目按官方
/// uid 改名 + display_name 对齐 + 补 cache_read 0.2 $/M；五条旧会话条目
/// （devin-fast/fusion/lite/normal/ultra）官方价表已无 → 删除。
#[test]
fn devin_uid_rename_and_legacy_cleanup() {
    let approx = |a: f64, b: f64| (a - b).abs() <= b * 1e-9;
    let devin_files: Vec<(&str, &str)> = pkg_models()
        .iter()
        .filter(|(c, _, _)| *c == "devin")
        .map(|(_, f, j)| (*f, *j))
        .collect();
    let entry_of = |rel: &str| {
        let json = devin_files
            .iter()
            .find(|(f, _)| *f == rel)
            .unwrap_or_else(|| panic!("devin 缺模型条目 {rel}"))
            .1;
        serde_json::from_str::<Value>(json).expect("model json")
    };
    // 旧会话条目已删（官方 modelCostData 无此 uid）
    for legacy in [
        "devin-fast.json",
        "devin-fusion.json",
        "devin-lite.json",
        "devin-normal.json",
        "devin-ultra.json",
    ] {
        assert!(
            !devin_files.iter().any(|(f, _)| *f == legacy),
            "官方价表已无 {legacy}，须删除"
        );
    }
    // 改名后无 devin- 前缀条目残留
    for (_, json) in &devin_files {
        let e = serde_json::from_str::<Value>(json).expect("model json");
        let id = e["model_id"].as_str().expect("model_id");
        assert!(
            !id.starts_with("devin-"),
            "官方 uid 无 devin- 前缀，残留 {id}"
        );
    }
    // 三条改名条目：uid / display_name / 价（含 cache_read 0.2 $/M）对齐官方
    let official: [(&str, &str, &str); 3] = [
        ("swe-1-6.json", "swe-1-6", "SWE-1.6"),
        ("swe-1-7.json", "swe-1-7", "SWE-1.7 Max"),
        ("swe-1-7-medium.json", "swe-1-7-medium", "SWE-1.7 Medium"),
    ];
    for (rel, uid, label) in official {
        let e = entry_of(rel);
        assert_eq!(e["model_id"], serde_json::json!(uid), "{rel} uid");
        assert_eq!(
            e["canonical_model"],
            serde_json::json!(uid),
            "{rel} canonical"
        );
        assert_eq!(
            e["display_name"],
            serde_json::json!(label),
            "{rel} 官方现名"
        );
        let p = &e["price"];
        assert!(
            approx(p["input"].as_f64().unwrap(), 0.5e-6),
            "{rel} input 0.50 $/M"
        );
        assert!(
            approx(p["output"].as_f64().unwrap(), 2.5e-6),
            "{rel} output 2.50 $/M"
        );
        assert!(
            approx(p["cache_read"].as_f64().unwrap(), 0.2e-6),
            "{rel} cache_read 0.20 $/M"
        );
    }
}

/// 票 registry-计费形状扩展 03：meta sam-3.1 官方按图计费（$2.50 / 1,000 images = 0.0025 $/图），
/// `unit:"image"` + `unit_price` 表达（先例 muse-image-1.0）。
/// 一手出处 https://dev.meta.ai/docs/pricing-rate-limits #sam-pricing（2026-11-07 raw curl）。
#[test]
fn meta_sam31_per_image_pricing() {
    let (_, _, json) = pkg_models()
        .iter()
        .find(|(c, f, _)| *c == "meta" && *f == "sam-3.1.json")
        .unwrap_or_else(|| panic!("meta 缺模型条目 sam-3.1.json"));
    let entry = serde_json::from_str::<Value>(json).expect("model json");
    assert_eq!(entry["official"], serde_json::json!(true), "官方价一手来源");
    assert_eq!(
        entry["model_id"],
        serde_json::json!("sam-3.1"),
        "请求名 = 官方 models 页 <code> 字面"
    );
    let p = &entry["price"];
    assert_eq!(
        p["unit"],
        serde_json::json!("image"),
        "SAM 3.1 官方按图计费，非 token"
    );
    assert_eq!(
        p["unit_price"],
        serde_json::json!(0.0025),
        "$2.50 / 1,000 images"
    );
    assert_eq!(p["currency"], serde_json::json!("USD"));
}

/// 没有任何 official 条目、且不能靠「整个平台零 official」规则放行的 `model_id`，
/// 逐条核过来源后在此登记豁免：
/// - `deepseek-v3.2-think`：只上架 qianfan（百度转售），deepseek 官方平台无同名条目
///   （官方侧是 `deepseek-v3.2` / `deepseek-v3.2-exp`）。
/// - `grok-4-1-fast-non-reasoning` / `grok-4-fast-reasoning`：只上架 pipellm（转售），
///   xai 官方平台无同名条目。
/// - `hy4-preview`：只上架 opencode（转售），registry 无腾讯混元官方平台。
/// - `qwen3-coder-plus-2025-07-22`：bailian / bailian_en 上有条目但标 `official: false`，
///   同族的 `qwen3-coder-plus` 与 `-2025-09-23` 均为 true。是历史快照下架还是漏标未定，
///   阿里云文档抓取被挡（`webgrab https://help.aliyun.com/zh/model-studio/models` 空返回），
///   按「推测值禁写入」不改数据，先豁免。
const NO_OFFICIAL_CHANNEL: &[&str] = &[
    // openrouter 官方渠道 2026-09-24 已下架，仅剩中转镜像在售
    "anthropic/claude-opus-4",
    "kwaipilot/kat-coder-pro-v2",
    "gemini-3-pro-preview", // Google 官方 2026-03-09 下架，仅剩 pipellm 镜像
    "gemini-robotics-er-1.5-preview",
    "gemini-embedding-2-preview",
    "deepseek-v3.2-think",
    "grok-4-1-fast-non-reasoning",
    "grok-4-fast-reasoning",
    "hy4-preview",
    "qwen3-coder-plus-2025-07-22",
    // gpt-image-2-t：openai 官方平台 2026-09-25 核实（platform.openai.com/docs/models
    // 与 /docs/pricing 全文 0 命中）确实无此模型，仅 crazyrouter 等中转在售——豁免保留。
    // 其余 4 条（gpt-6-luna / gpt-6-sol / gpt-image-2.5-flare / gpt-image-2.5-sunburst）
    // 已由 openai 官方平台 2026-09-25 补 official 条目（官方一手价）后移除。
    "gpt-image-2-t",
    // New Novita-only reseller entries with no official platform in registry.
    "deepseek/deepseek-v4.1-flash-p",
    "deepseek/deepseek-v4.1-flash",
    "qwen/qwen3-embedding-0.6b",
    "qwen/qwen3-embedding-8b",
    "inclusionai/ling-3.0-flash-vl",
    "inclusionai/ling-3.0-flash-sante",
    "baai/bge-m3",
    // 以下 1 条：nvidia 2026-09-24 对齐轮新增。build.nvidia.com 在售
    // （https://build.nvidia.com/deepseek-ai/deepseek-v4.1-flash），DeepSeek 官方渠道由
    // openrouter/shengsuanyun 的 `deepseek/deepseek-v4.1-flash` 条目承载（official:true，
    // id 前缀不同故此处按字符串匹配不到），nvidia NIM 条目本身 official:false。
    "deepseek-ai/deepseek-v4.1-flash",
    // registry-数据补齐轮 2026-11-09。anthropic 官方渠道由 anthropic 平台的
    // claude-sonnet-4-5 / claude-sonnet-4-6 条目承载（official:true），中转路由 id
    // 前缀形态 `anthropic/claude-sonnet-4` 字符串匹配不到，anthropic 条目本身
    // official:false。（先例：deepseek-ai/deepseek-v4.1-flash）
    "anthropic/claude-sonnet-4",
    // 2026-10-29 审计轮新增。mistral 官方目录在售
    // （https://docs.mistral.ai/models/deepseek-v4-1-flash-1017/），DeepSeek 官方渠道由
    // deepseek 平台的 `deepseek-flash` 条目承载（official:true，mistral 路由 id 前缀
    // 不同故字符串匹配不到），mistral 条目本身 official:false。
    "deepseek-v4-1-flash-1017",
    // 同轮新增：mistral 在售的 Z.ai GLM 5.3 Flash，官方渠道由 glm/glm_en 平台的
    // `glm-5.3-flash` 条目承载（official:true，mistral 路由 id 前缀不同），mistral 条目
    // 本身 official:false。（https://docs.mistral.ai/models/zai-glm-5-3-flash/）
    "zai-glm-5-3-flash",
    // registry-数据补齐轮 2026-11-09 新增（以下 11 条同一模式：官方渠道由官方平台的
    // official:true 条目承载，中转/聚合平台的路由 id 前缀形态字符串匹配不到，
    // 中转条目本身 official:false。先例：deepseek-ai/deepseek-v4.1-flash）：
    "deepseek/deepseek-r1",                   // deepseek 平台 deepseek-r1 承载
    "deepseek/deepseek-r1-distill-llama-70b", // deepseek 平台同名条目承载
    "minimax/minimax-m2",                     // minimax/minimax_en 平台 MiniMax-M2 承载
    "minimax/minimax-m2.1",                   // minimax/minimax_en 平台 MiniMax-M2.1 承载
    "qwen/qwen3-30b-a3b-thinking-2507",       // bailian 同名条目承载
    "qwen/qwen3-8b",                          // bailian 同名条目承载
    "qwen/qwen3-coder-plus",                  // bailian 同名条目承载
    "qwen/qwen3-max",                         // bailian 同名条目承载
    "qwen/qwen3-next-80b-a3b-thinking",       // bailian 同名条目承载
    "qwen/qwen3.6-max-preview",               // bailian / bailian_en 同名条目承载
    "deepseek-ai/DeepSeek-V4-Flash",          // deepseek 平台 deepseek-v4-flash 承载
    // opencode zen 自营 free 档模型，opencode 平台即唯一在售渠道（官方），条目
    // official:false 属漏标或有意（free 非正式），未定——按「推测值禁写入」不改
    // 数据，先豁免。（先例：qwen3-coder-plus-2025-07-22）
    "crouton-alpha-free",

    // 默认配置-数据审计轮 2026-11-14 新增（以下 6 条同一模式：官方渠道条目随官方
    // 下架/退役已删，聚合/中转平台仍在售，条目 official:false，official 平台集合
    // 已无该 model_id 的承载条目）：
    "baidu/ernie-4.5-turbo-128k", // qianfan 官方已下架，therouter/compshare 仍售
    "ernie-4.5-turbo-20260402", // qianfan 官方已下架，qianfan_coding 仍售
    "glm-4-7-251222", // byteplus 官方标 Retired 已删，doubao/litellm 仍售
    "kwaipilot/kat-coder-air-v2.5", // therouter 页标 Deprecated 已删，atlascloud 仍售
    "kwaipilot/kat-coder-pro-v2.5", // 同上
    "nex-agi/nex-n2-pro", // therouter 页标 Deprecated 已删，novita 仍售
    "deepseek-v3", // 追证轮 2026-11-14：qianfan 官方列表已无此条目已删，aihubmix 仍售（official:false）

    // gemini Vertex 收尾轮 2026-11-14 新增（以下 15 条同一模式：Vertex 侧条目随
    // Anthropic 退役 / Vertex 官方停用 / 现行文档缺席已删，聚合/中转平台仍在售，
    // official:false，官方渠道条目已删故字符串匹配不到）：
    "claude-3-5-haiku", // litellm 仍售
    "claude-3-5-haiku@20241022", // 同上
    "claude-3-5-sonnet", // 同上
    "claude-3-5-sonnet@20240620", // 同上
    "claude-3-haiku", // litellm / aihubmix 仍售
    "claude-3-haiku@20240307", // 同上
    "claude-3-opus", // litellm 仍售
    "claude-3-opus@20240229", // aihubmix 仍售
    "claude-3-sonnet", // litellm 仍售
    "claude-3-sonnet@20240229", // 同上
    "codestral@2405", // litellm 仍售，Vertex 现行 Mistral 页无此别名
    "codestral@latest", // 同上
    "mistral-large@latest", // 同上
    "mistral-nemo@2407", // 同上
    "mistral-nemo@latest", // 同上

    // 基线红收口轮 2026-11-25 新增（canonical_model 聚合键口径，见测试函数注释）。
    // 用户表单拍板：聚合键匹配 + 白名单按登记表现状录入，官方站逐条复核开遗留票。
    // 以下 46 条 = 当日登记表全量违例扫描（.tmp/baseline-official-gate/violations-canonical.tsv），
    // 聚合键（canonical_model 缺省回落 model_id）在 registry 内挑不出任何 official 条目，
    // 但挂在至少一个有官方条目的平台上。分组注释按上架平台归类：
    // opencode / opencode_zen free 自营档：
    "MiniMax-M3.1", // opencode
    "beam-free", // litellm/opencode/opencode_zen
    "codestral-embed", // opencode_zen
    "deepseek-v4.1-flash-free", // opencode_zen
    "flint-40b-free", // opencode_zen
    "gpt-6-luna-decision", // opencode_zen
    "hy4-flash-free", // opencode/opencode_zen
    "iceman-contributor-free", // opencode
    "iceman-free", // opencode_zen
    "jev-1.13-free", // opencode_zen
    "mimo-v2.6-flash-free", // opencode_zen
    "seaglass-alpha-free", // opencode_zen 暂未披露模型提供方
    "tidepool-alpha-free", // opencode_zen
    // pipellm 视频/图像生成档（官方渠道条目未登记）：
    "image-background-remover",
    "kling-o1-text-to-video",
    "seedance-2.0", // litellm/pipellm
    "sora2-image-to-video",
    "sora2-text-to-video",
    "sora2pro-image-to-video",
    "sora2pro-text-to-video",
    "veo3.1-fast-image-to-video",
    "veo3.1-fast-text-to-video",
    "veo3.1-image-to-video",
    "veo3.1-text-to-video",
    // embed / rerank 专精模型（官方平台未登记该变体）：
    "cohere-embed-v5-fast", // opencode_zen
    "cohere-embed-v5-pro", // opencode_zen
    "embed-v4.0", // litellm/pipellm
    "mistral-embed", // litellm/opencode_zen
    "rerank-v4.0-fast", // litellm/pipellm
    "rerank-v4.0-pro", // litellm/pipellm
    "voyage-4", // litellm/opencode_zen
    "voyage-code-4", // litellm/opencode_zen
    // 官方下架 / 别名 / 前缀路由（模式同前例）：
    "claude-opus-4", // openrouter 官方已下架，litellm/therouter 仍售
    "claude-sonnet-4", // 同上
    "ernie-4.5-turbo-128k", // compshare/therouter 前缀形态
    "GLM-5.2-Fast", // qianfan（canonical 归一批量修后聚合键字面，条目场景不变）
    "jev-1.13.0", // litellm/pipellm
    "minimax-m1", // shengsuanyun
    "mistral-large-4", // commandcode/litellm/opencode_zen/therouter
    "o1", // aihubmix/litellm/therouter
    "nemotron-3.5-super-vl-free",
    "kling-2.6pro-text-to-video",
    "kling-2.6pro-image-to-video",
    "kat-coder-air-v2.5",
    "deepseek-v4-1-flash-economy",
    // xai / bailian* 移出编译期 registry（插件包 plugins/xai、plugins/aliyun，不内置）后：以下 11 条的官方渠道
    // 条目只在这两个插件包里（official:true），bundled 内剩下聚合/中转平台的 official:false 条目。
    "DeepSeek-V3.1",
    "grok-imagine-image-2.0",
    "qwen-mt-flash",
    "qwen3-coder-plus",
    "qwen3-max-preview",
    "qwen3-vl-235b-a22b-thinking",
    "qwen3-vl-flash",
    "qwen3.6-max-preview",
    "qwen3.7-max-2026-05-20",
    "qwen3.7-max-2026-06-08",
    "qwen3.7-plus-2026-05-26",
];

/// 每个 `model_id` 至少有一个 `official` 平台条目（模型维度列表默认展示官方条目，
/// 一个都没有 → 该模型在 UI 里挑不出默认平台）。旧断言经 `registry::model_entry`
/// 归并视图间接验证，该视图随票 T6 删除，这里直接数原始文件。
///
/// 两类例外：① 整个平台一条 official 都没有 = 中转/聚合站（aihubmix、各 coding
/// 套餐协议等），只在这类平台上架的 `model_id` 挑不出官方平台是数据事实不是缺口；
/// ② `NO_OFFICIAL_CHANNEL` 里逐条核过的散例。
#[test]
fn every_model_has_an_official_platform() {
    let mut seen = std::collections::HashSet::new();
    // 聚合键 = canonical_model（登记表声明的跨平台聚合键，缺省回落 model_id）：
    // 中转平台的条目 model_id 带平台前缀（如 therouter 的 "anthropic/claude-haiku-5-5"），
    // 官方条目用无前缀 id，按 model_id 精确匹配会漏配官方条目（2026-11-25 实锤，
    // 拍板走聚合键口径 + 白名单，用户表单确认）。
    let aggregate_key = |e: &serde_json::Map<String, Value>| -> String {
        e["canonical_model"]
            .as_str()
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| e["model_id"].as_str().expect("model_id"))
            .to_string()
    };
    let mut official: std::collections::BTreeMap<String, Vec<&str>> = Default::default();
    let mut hosted_on: std::collections::BTreeMap<String, Vec<&str>> = Default::default();
    let mut official_platforms = std::collections::HashSet::new();
    for (code, _file, json) in pkg_models() {
        let e = parse(code, json);
        let id = e["model_id"].as_str().expect("model_id");
        assert!(
            seen.insert(format!("{code}/{id}")),
            "{code} 内 model_id `{id}` 重复"
        );
        assert!(e["capabilities"].is_array(), "{code}/{id} 缺 capabilities");
        let key = aggregate_key(&e);
        hosted_on.entry(key.clone()).or_default().push(code);
        let slot = official.entry(key).or_default();
        if e["official"] == Value::Bool(true) {
            slot.push(code);
            official_platforms.insert(*code);
        }
    }
    // 收集全量违例再一次性 panic（逐条 panic 每修一个才暴露下一个）。
    let mut violations = Vec::new();
    for (id, codes) in &official {
        if !codes.is_empty() || NO_OFFICIAL_CHANNEL.contains(&id.as_str()) {
            continue;
        }
        let hosts = &hosted_on[id];
        if hosts.iter().any(|c| official_platforms.contains(c)) {
            violations.push(format!("{id} 无 official 条目，上架平台 {hosts:?} 中有官方渠道"));
        }
    }
    assert!(violations.is_empty(), "{} 条违例:\n{}", violations.len(), violations.join("\n"));
}

/// T2 加载测试：bundled 全部 platform.json 的 `quota_scripts` 可解析（当前 0 条，
/// 空集须过；T3 起逐族写入后本测试自动兜住可解析性与基本不变量）。
#[test]
fn bundled_quota_scripts_parse() {
    for (code, json) in pkg_platforms() {
        for v in parse_quota_scripts(json).unwrap_or_default() {
            assert!(!v.id.is_empty(), "{code} quota_scripts 有空 id");
            assert!(!v.script.trim().is_empty(), "{code}/{} script 为空", v.id);
        }
    }
}

/// T2：quota_scripts 解析（字段正确性 + requires/returns 缺省补全 + 脏输入返空）。
#[test]
fn quota_scripts_parse_fields_and_defaults() {
    let locale = serde_json::json!({
        "en-US": "Official", "zh-Hans": "官方", "ar-SA": "رسمي", "fr-FR": "Officiel",
        "de-DE": "Offiziell", "ru-RU": "Официальный", "ja-JP": "公式", "es-ES": "Oficial",
    });
    let doc = serde_json::json!({
        "last_updated": 1,
        "quota_scripts": [
            { "id": "official", "name": locale, "script": "return { success: true }" },
            { "id": "fork", "name": locale,
              "requires": [{ "key": "balance_base_url", "label": locale }],
              "returns": { "balance": true, "mcp": true, "tiers": ["five_hour", "mcp_monthly"] },
              "script": "return 1" },
        ],
    })
    .to_string();
    let vs = parse_quota_scripts(&doc).unwrap_or_default();
    assert_eq!(vs.len(), 2);
    // requires / returns 缺省补全
    assert!(vs[0].requires.is_empty());
    assert_eq!(vs[0].returns, QuotaScriptReturns::default());
    assert_eq!(vs[0].script, "return { success: true }");
    // 声明字段逐项
    assert_eq!(vs[1].name["zh-Hans"], "官方");
    assert_eq!(vs[1].requires[0].key, "balance_base_url");
    assert_eq!(vs[1].requires[0].label["en-US"], "Official");
    assert!(vs[1].returns.balance && vs[1].returns.mcp && !vs[1].returns.coding_plan);
    assert_eq!(vs[1].returns.tiers, ["five_hour", "mcp_monthly"]);
    // 无字段 → Absent；坏 JSON / 错类型 → Corrupt（脏行不炸调用方，票 14 可区分）
    assert_eq!(
        parse_quota_scripts(r#"{"last_updated":1}"#),
        RegistryLookup::Absent
    );
    assert!(matches!(
        parse_quota_scripts("{oops"),
        RegistryLookup::Corrupt(_)
    ));
    assert!(matches!(
        parse_quota_scripts(r#"{"quota_scripts":"oops"}"#),
        RegistryLookup::Corrupt(_)
    ));
}

/// T4：`quota_scripts_in`（presets 文档形状）+ 变体选中 / 脚本解析回落链。
#[test]
fn quota_scripts_in_and_selection() {
    // bundled 文档：kimi 有脚本、kimi_en 无
    assert!(
        !quota_scripts_in(presets(), "kimi")
            .unwrap_or_default()
            .is_empty()
    );
    assert_eq!(
        quota_scripts_in(presets(), "kimi_en"),
        RegistryLookup::Absent
    );
    assert_eq!(
        quota_scripts_in(presets(), "nonexistent"),
        RegistryLookup::Absent
    );

    // 选中：id 命中 / 缺省首条 / id 失效回落首条
    let vs = quota_scripts_in(presets(), "kimi").unwrap_or_default();
    assert_eq!(
        select_quota_variant(&vs, Some("default")).unwrap().id,
        "default"
    );
    assert_eq!(select_quota_variant(&vs, None).unwrap().id, "default");
    assert_eq!(
        select_quota_variant(&vs, Some("renamed-by-remote"))
            .unwrap()
            .id,
        "default"
    );
    assert!(select_quota_variant(&[], None).is_none());
}

/// review-fix：base_url 启发式分派数据驱动（platform.json 顶层 `quota_url_match`）。
/// 锁 bundled 文档的关键词 → 协议映射（同族共享关键词取文档序首个 = base 变体）。
#[test]
fn quota_code_for_base_url_matches_bundled_keywords() {
    let _cache = crate::test_support::all_packages_cache_blocking();
    assert_eq!(
        quota_code_for_base_url("https://api.kimi.com/coding/v1").as_deref(),
        Some("kimi")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.minimaxi.com/v1").as_deref(),
        Some("minimax")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.minimax.io/v1").as_deref(),
        Some("minimax_en")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.deepseek.com").as_deref(),
        Some("deepseek")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.stepfun.com/v1").as_deref(),
        Some("stepfun")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.stepfun.ai/v1").as_deref(),
        Some("stepfun_en")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.siliconflow.cn/v1").as_deref(),
        Some("siliconflow")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.siliconflow.com/v1").as_deref(),
        Some("siliconflow_en")
    );
    assert_eq!(
        quota_code_for_base_url("https://openrouter.ai/api/v1").as_deref(),
        Some("openrouter")
    );
    assert_eq!(
        quota_code_for_base_url("https://api.novita.ai/v1").as_deref(),
        Some("novita")
    );
    // 无命中 / newapi（自部署中转，无专属域名关键词）→ None
    assert_eq!(
        quota_code_for_base_url("https://unknown.example.com/v1"),
        None
    );
    assert_eq!(
        quota_code_for_base_url("https://my-newapi.example.com/v1"),
        None
    );
}

#[test]
fn resolve_quota_script_fallback_chain() {
    let _cache = crate::test_support::all_packages_cache_blocking();
    let first = quota_scripts_in(presets(), "deepseek").unwrap_or_default()[0]
        .script
        .clone();
    // ① 物化列非空 → 直接用之（不被 extra 覆盖）
    assert_eq!(
        resolve_quota_script("deepseek", r#"{"quota_script_id":"x"}"#, "MATERIALIZED"),
        Some("MATERIALIZED".into())
    );
    // ② 无物化列：extra.quota_custom_script 优先于变体
    assert_eq!(
        resolve_quota_script("deepseek", r#"{"quota_custom_script":"return 1"}"#, ""),
        Some("return 1".into())
    );
    // ③ id 命中 / 缺省 / 失效 → 首条变体正文
    assert_eq!(
        resolve_quota_script("deepseek", r#"{"quota_script_id":"default"}"#, ""),
        Some(first.clone())
    );
    assert_eq!(
        resolve_quota_script("deepseek", "{}", ""),
        Some(first.clone())
    );
    assert_eq!(
        resolve_quota_script("deepseek", r#"{"quota_script_id":"gone"}"#, ""),
        Some(first)
    );
    // 无脚本协议 → None（调用方维持 Unsupported err）
    assert_eq!(resolve_quota_script("kimi_en", "{}", ""), None);
    // extra 非 JSON → 不炸，走首条
    assert!(resolve_quota_script("deepseek", "oops", "").is_some());
}

#[test]
fn materialize_quota_script_rules() {
    let _cache = crate::test_support::all_packages_cache_blocking();
    let first = quota_scripts_in(presets(), "kimi").unwrap_or_default()[0]
        .script
        .clone();
    // 全新（列空）→ 首条变体；无脚本协议 → 空串
    assert_eq!(materialize_quota_script("kimi", "{}", "", true), first);
    assert_eq!(materialize_quota_script("kimi_en", "{}", "", true), "");
    // 自定义脚本优先（即使 id 也在）
    assert_eq!(
        materialize_quota_script(
            "kimi",
            r#"{"quota_script_id":"default","quota_custom_script":"return 9"}"#,
            "OLD",
            false
        ),
        "return 9"
    );
    // id 有值 → 重写为选中变体（远程更新待拉入）
    assert_eq!(
        materialize_quota_script("kimi", r#"{"quota_script_id":"default"}"#, "OLD", false),
        first
    );
    // id 失效 → 回落首条重写
    assert_eq!(
        materialize_quota_script("kimi", r#"{"quota_script_id":"gone"}"#, "OLD", false),
        first
    );
    // 无 id + 列已有值 + 协议未变 → 保留（已物化脚本不随远程同步自动换）
    assert_eq!(materialize_quota_script("kimi", "{}", "OLD", false), "OLD");
    // 协议变更（旧列是别的协议的脚本）→ 重物化
    assert_eq!(
        materialize_quota_script("kimi", "{}", "OLD-OTHER-PROTO", true),
        first
    );
    // 协议变更为无脚本协议 → 清列
    assert_eq!(materialize_quota_script("openai", "{}", "OLD", true), "");
}

/// 🔴 新平台守门（2026-10-02 补，commandcode 漏枚举复盘）：registry 每个平台 code 必须能被
/// `Protocol` 枚举 serde 解析。漏加变体 → `Protocol::from_db_str` 解析为 `Protocol::Unknown`
/// （票 06，2026-10-16 起取代旧「静默回落 Anthropic」）：UI 平台类型名错、平台类型派生全错、
/// 该平台被路由排除，而 check-registry / cargo build 全绿发现不了。
/// 修法：`models/protocol.rs` 加 `#[serde(rename = "<code>")]` 变体，
/// 并在 `src/services/api/types/manual.ts` Protocol 联合类型加同名字面量（双写逐字一致）。
/// 2026-10-02 已补齐存量缺口（litellm / meta / mistral / xai 升正式平台时漏加枚举）。
#[test]
fn every_registry_platform_code_parses_as_protocol() {
    use crate::models::Protocol;
    for code in protocols().keys() {
        assert!(
            serde_json::from_str::<Protocol>(&format!("\"{code}\"")).is_ok(),
            "registry 平台 {code} 不在 Protocol 枚举：补 models/protocol.rs 变体 + manual.ts 字面量"
        );
    }
}

/// 平台 code（含 newapi 等别名）→ 默认端点 client_type。别名不走协议级
/// `derive_client_type`（一律落 "default" 不模拟），quota 出站默认 UA 与拉模型列表
/// 用平台级派生（2026-10-07 cometapi quota 出站无 UA 实锤）。
#[test]
fn derive_client_type_for_platform_resolves_alias_via_registry_endpoints() {
    let _cache = crate::test_support::all_packages_cache_blocking();
    // 别名平台 → registry 默认端点的 client_type（endpoints_in 缺省已按协议补派生）
    assert_eq!(
        derive_client_type_for_platform(PlatformCode("newapi")),
        "codex_tui"
    );
    // kimi_coding registry 第一条端点是 openai 协议 → codex_tui
    assert_eq!(
        derive_client_type_for_platform(PlatformCode("kimi_coding")),
        "codex_tui"
    );
    // 纯 wire 协议名直接派生（registry 有条目，同样命中端点派生）
    assert_eq!(
        derive_client_type_for_platform(PlatformCode("anthropic")),
        "claude_code"
    );
    // registry 无该平台条目 → 回落协议级派生，未知 → "default"
    assert_eq!(
        derive_client_type_for_platform(PlatformCode("no-such-platform")),
        "default"
    );
}

/// 类型混用防（票 07）：喂错命名空间必须在编译期断掉，不再可能静默落 default。
/// `WireProtocolName` 字段私有 + 仅 crate 内可见——外部 crate 无法从任何字符串
/// （含平台别名）构造它，cometapi 型误用（别名喂 wire 协议入口）根本无法写出。
/// 下面两行取消注释即编译错（类型不匹配）：
/// ```text
/// let _ = derive_client_type(PlatformCode("newapi"));
/// let _ = derive_client_type_for_platform(WireProtocolName("newapi"));
/// ```
/// crate 内部的全部构造点：`endpoints_in`（registry JSON 端点 protocol 字段，信任
/// 边界）、`derive_client_type_for_platform` 的回落桥（显式注释标注）、本模块测试。
#[test]
fn derive_client_type_newtypes_reject_cross_namespace_at_compile_time() {
    // 裸 &str 直喂两个入口：编译错，须显式声明命名空间（PlatformCode / WireProtocolName）。
    // 运行期等价断言：别名仍不可经协议级入口拿非 default 形态。
    assert_eq!(derive_client_type(WireProtocolName("newapi")), "default");
    assert_eq!(
        derive_client_type(WireProtocolName("anthropic")),
        "claude_code"
    );
    assert_eq!(
        derive_client_type(WireProtocolName("openai_responses")),
        "codex_tui"
    );
}

// ── 票 14：registry 读边界 ─────────────────────────────────────────

/// 本 crate 测试二进制内操作 merged 缓存的测试共用一把锁：测试互相之间不踩
/// （外部 invalidate 只会清缓存，由各测试的重试 / 重装逻辑消化）。
/// tokio Mutex：异步测试持锁跨 await 不触发 clippy await_holding_lock。
use crate::test_support::PRESET_CACHE_LOCK as CACHE_TEST_LOCK;

/// 票 14 ①：解析失败不再静默混同「没配置」——坏配置走 `Corrupt`（结构化 error 已在
/// 读取点记协议 code + 原始错误），没配置是 `Absent`，正常路径 `Found` 值不变。
#[test]
fn endpoints_in_distinguishes_absent_from_corrupt() {
    // 没配置：协议不在文档 / 协议在但无 endpoints
    assert!(matches!(
        endpoints_in(presets(), "no-such-proto"),
        RegistryLookup::Absent
    ));
    let bare = serde_json::json!({"protocols": {"ghost": {"name": {"en-US": "Ghost"}}}});
    assert!(matches!(
        endpoints_in(&bare, "ghost"),
        RegistryLookup::Absent
    ));

    // 配置坏了（测试内临时构造，不碰真数据）：endpoints.default 存在但形状错
    let broken =
        serde_json::json!({"protocols": {"ghost": {"endpoints": {"default": "not-an-array"}}}});
    assert!(matches!(
        endpoints_in(&broken, "ghost"),
        RegistryLookup::Corrupt(_)
    ));
    // 逐条形状错（缺 base_url）同样 Corrupt，不落 Absent
    let broken_item = serde_json::json!({"protocols": {"ghost": {"endpoints": {"default": [{"protocol": "anthropic"}]}}}});
    assert!(matches!(
        endpoints_in(&broken_item, "ghost"),
        RegistryLookup::Corrupt(_)
    ));

    // 正常路径：Found 且值与旧行为逐值一致（bundled anthropic 端点非空）
    match endpoints_in(presets(), "anthropic") {
        RegistryLookup::Found(v) => assert!(!v.is_empty()),
        other => panic!("bundled anthropic 应为 Found，实际 {other:?}"),
    }
}

/// 票 14②：merged 缓存作废原语——作废后读取回落编译期内置那份（与 presets_json
/// 逐字节一致），不再吃旧值。
#[test]
fn preset_cache_invalidate_falls_back_to_bundled() {
    let _guard = CACHE_TEST_LOCK.blocking_lock();
    invalidate_presets_cache();
    assert!(cached_presets().is_none());
    assert_eq!(effective_presets().to_string(), presets_json());
}

/// 票 14②：远程同步的 upsert 作废缓存、refresh 装回——upsert 后缓存必须为空
/// （热路径不吃旧值），refresh 后生效文档可见新值（bundled 无 alpha，看到新值
/// 只能来自本次同步装回，排除巧合）。
#[tokio::test]
async fn preset_cache_upsert_invalidates_and_refresh_reloads() {
    use crate::models::PlatformPreset;
    use crate::refresh_presets_cache;
    use crate::test_support::test_db;
    use crate::upsert_platform_presets;

    let _guard = CACHE_TEST_LOCK.lock().await;
    let db = test_db().await;
    let row = |homepage: &str| {
        vec![PlatformPreset {
            code: "alpha".into(),
            preset_data: format!(r#"{{"last_updated":9999999999,"homepage":"{homepage}"}}"#),
            updated_at: 0,
        }]
    };

    upsert_platform_presets(&db, row("https://v1.example"))
        .await
        .unwrap();
    refresh_presets_cache(&db).await.unwrap();
    assert_eq!(
        effective_presets()["protocols"]["alpha"]["homepage"],
        "https://v1.example"
    );

    // 第二轮改值：upsert 后缓存作废（失效正确性），refresh 装回新值
    upsert_platform_presets(&db, row("https://v2.example"))
        .await
        .unwrap();
    assert!(cached_presets().is_none(), "upsert 后 merged 缓存必须作废");
    // 并发的外部 invalidate 只会清缓存回落 bundled（无 alpha）；轮询重装直到新值可见。
    let deadline = std::time::Instant::now() + std::time::Duration::from_secs(10);
    loop {
        refresh_presets_cache(&db).await.unwrap();
        if effective_presets()["protocols"]["alpha"]["homepage"] == "https://v2.example" {
            break;
        }
        assert!(
            std::time::Instant::now() < deadline,
            "refresh 后生效文档未更新到 v2"
        );
    }
    invalidate_presets_cache();
}

/// 票 14③：merged 缓存并发读安全——多读者与写者（store / invalidate 交替）并发下
/// 无死锁（timeout 内完成）、无撕裂（每份读到的是完整 JSON 文档：protocols 非空、
/// last_updated 是数字）。
#[tokio::test(flavor = "multi_thread")]
async fn presets_cache_concurrent_reads_are_consistent() {
    let _guard = CACHE_TEST_LOCK.lock().await;
    // docA/docB 只改 last_updated，protocols 与 bundled 全同：并发期间其他测试
    // 读 effective_presets 的 bundled 依赖不受影响。
    let variant = |tag: i64| {
        let mut doc = presets().clone();
        doc["last_updated"] = Value::from(1_000_000_000 + tag);
        doc
    };
    let doc_a = Arc::new(variant(1));
    let doc_b = Arc::new(variant(2));
    store_presets_cache(presets().clone());

    let read_batches = 500u32;
    let mut readers = Vec::new();
    for _ in 0..4 {
        readers.push(tokio::task::spawn_blocking(move || {
            for _ in 0..read_batches {
                let doc = effective_presets();
                let p = doc["protocols"]
                    .as_object()
                    .expect("完整文档：protocols 对象");
                assert!(!p.is_empty(), "撕裂读：protocols 为空");
                assert!(
                    doc["last_updated"].as_i64().is_some(),
                    "撕裂读：last_updated 非数字"
                );
            }
        }));
    }
    let writer = tokio::spawn(async move {
        for i in 0..200 {
            if i % 3 == 2 {
                invalidate_presets_cache();
            } else if i % 2 == 0 {
                store_presets_cache(doc_a.as_ref().clone());
            } else {
                store_presets_cache(doc_b.as_ref().clone());
            }
            tokio::task::yield_now().await;
        }
    });

    // 死锁检测：整体必须在 timeout 内收敛（RwLock 读写互等会在这里挂死）
    let converge = async {
        for r in readers {
            r.await.unwrap();
        }
        writer.await.unwrap();
    };
    tokio::time::timeout(std::time::Duration::from_secs(30), converge)
        .await
        .expect("并发读写 merged 缓存在 30s 内未收敛：疑似死锁");

    invalidate_presets_cache();
}

/// glm 四个内置限频策略可解析，V0~V3 官方并发数落在模型级；glm_en 是骨架；
/// glm_coding / glm_coding_en 在 default 骨架后追加智谱用户权益 V0~V3（并发落在规则级）；
/// 四个 GLM 平台都带 1302/1305 码义（来自内置智谱包，不在编译期 registry）。
#[test]
fn glm_rate_limit_policies_parse() {
    // glm* 由内置智谱包提供：把包内预设合并成 presets 文档后用纯函数 `_in` 解析，不碰全局缓存。
    let zhipu = crate::test_support::zhipu_presets_doc();
    let policies = |code: &str| rate_limit_policies_in(&zhipu, code).unwrap_or_default();
    let error_codes = |code: &str| rate_limit_error_codes_in(&zhipu, code).unwrap_or_default();
    let glm = policies("glm");
    let ids: Vec<&str> = glm.iter().map(|p| p.id.as_str()).collect();
    assert_eq!(ids, ["v0", "v1", "v2", "v3"]);
    assert!(
        glm.iter()
            .all(|p| p.source_url.starts_with("https://") && p.caps == RateLimitCaps::default())
    );
    let plus: Vec<_> = glm
        .iter()
        .map(|p| {
            p.rules
                .iter()
                .find(|r| r.models.iter().any(|m| m == "glm-4-plus"))
                .and_then(|r| r.caps.concurrency)
        })
        .collect();
    assert_eq!(plus, [Some(50), Some(100), Some(300), Some(500)]);

    let en = policies("glm_en");
    assert_eq!(en.len(), 1);
    assert!(en[0].rules.is_empty() && en[0].caps == RateLimitCaps::default());
    for code in ["glm_coding", "glm_coding_en"] {
        let ps = policies(code);
        let ids: Vec<&str> = ps.iter().map(|p| p.id.as_str()).collect();
        assert_eq!(ids, ["default", "v0", "v1", "v2", "v3"], "{code}");
        assert!(
            ps[0].rules.is_empty() && ps[0].caps == RateLimitCaps::default(),
            "{code}"
        );
        assert!(
            ps[1..]
                .iter()
                .all(|p| !p.rules.is_empty() && p.caps == RateLimitCaps::default()),
            "{code}"
        );
    }
    for code in ["glm", "glm_en", "glm_coding", "glm_coding_en"] {
        let codes = error_codes(code);
        assert_eq!(
            codes.get("1302").map(String::as_str),
            Some("rate_limit"),
            "{code}"
        );
        assert_eq!(
            codes.get("1305").map(String::as_str),
            Some("overloaded"),
            "{code}"
        );
    }
}

/// 其余带限频字段的平台（registry-数据补齐轮落库）全部可解析。
#[test]
fn rate_limit_fields_parse_for_all_registry_platforms() {
    for (code, doc) in protocols() {
        // 对 bundled presets() 断言而非 effective_presets()：后者走 OnceLock 缓存，
        // 并行的缓存测试会临时装回只含测试平台的 DB 文档（CACHE_TEST_LOCK 不覆盖本测试）。
        if doc.get("rate_limit_policies").is_some() {
            match rate_limit_policies_in(presets(), code) {
                RegistryLookup::Found(ps) => {
                    assert!(!ps.is_empty(), "{code} 解析为空");
                    // 规则至少一个条件（与 check-registry lint 同判据，收集式一次报全）
                    let bad: Vec<String> = ps
                        .iter()
                        .flat_map(|p| p.rules.iter().enumerate().map(move |(i, r)| (p, i, r)))
                        .filter(|(_, _, r)| {
                            r.models.is_empty()
                                && r.start_hour.is_none()
                                && r.end_hour.is_none()
                                && r.days_of_week.is_none()
                        })
                        .map(|(p, i, _)| format!("{}.rules[{i}]", p.id))
                        .collect();
                    assert!(bad.is_empty(), "{code} 规则无条件: {bad:?}");
                }
                other => panic!("{code} 带 rate_limit_policies 但解析失败：{other:?}"),
            }
        }
        if doc.get("rate_limit_error_codes").is_some() {
            match rate_limit_error_codes_in(presets(), code) {
                RegistryLookup::Found(cs) => assert!(!cs.is_empty(), "{code} 解析为空"),
                other => panic!("{code} 带 rate_limit_error_codes 但解析失败：{other:?}"),
            }
        }
    }
}

/// CNY 条目原币落库一致性（registry-计费形状扩展 票 04，2026-11-07）。
/// 条目单价 = 官方 CNY 价 × 1e-6（原币直落，不做汇率预换算）；运行时
/// `resolve_price_from` 对 `currency:"CNY"` 条目 ÷`CNY_PER_USD`（6.6675，ECB）换算 USD。
/// 历史 bug（f406da854 前数据惯例）：条目按官方 ÷7.2 落库 + 运行时再 ÷6.6675 →
/// 双重换算，计费系统性低 7.2 倍；票 04 已全量 rescale ×7.2 回原币。
/// 抽样条目锚定官方 CNY/M（取证出处见票 04 ## Answer）：
/// - compshare glm-4.6：¥2 / ¥8 / ¥0.4（bigmodel 官方表；glm 平台同名条目互证）
/// - minimax MiniMax-M2：¥2.1 / ¥8.4 / ¥0.21 / ¥2.625（tokenrhythm.studio/models 2026-11-07 raw curl 同族官方原价互证）
/// - siliconflow Pro/deepseek-ai/DeepSeek-V3.2：¥4 / ¥6 / ¥0.4（siliconflow.cn/pricing 2026-11-07，票 01 同源）
/// - bailian qwen3-vl-8b-thinking：¥0.8424 / ¥9.828（条目两值均 3 位小数 ÷7.2 精确整除；
///   bailian 定价页 JS 壳无一手表，锚条目自身家族换算惯例——570/688 精确 ÷7.2 集成员）
/// - kimi_coding kimi-for-coding：订阅占位价 1e-8（ddc136bbe），×7.2 后仍 ≈0
#[test]
fn cny_entries_store_native_cny_and_resolve_to_usd() {
    use crate::{CNY_PER_USD, price_resolve::resolve_price_from};
    let price_of = |code: &str, file: &str| -> Value {
        let (_, _, json) = pkg_models()
            .iter()
            .find(|(c, f, _)| *c == code && *f == file)
            .unwrap_or_else(|| panic!("{code} 缺模型条目 {file}"));
        serde_json::from_str::<Value>(json).expect("model json")["price"].clone()
    };
    let resolve = |p: &Value| {
        let pd = serde_json::json!({ "price": p });
        resolve_price_from(Some(&pd), false, 3.0, 3.0, 0, 0).price
    };
    let approx = |a: f64, b: f64, what: &str| {
        assert!(
            (a - b).abs() <= 1e-11,
            "{what}: got {a}, want {b} (=官方 CNY ÷ {CNY_PER_USD})"
        );
    };

    let r = resolve(&price_of("compshare", "zai-org/glm-4.6.json"));
    approx(
        r.input_cost_per_token,
        2.0e-6 / CNY_PER_USD,
        "compshare glm-4.6 input",
    );
    approx(
        r.output_cost_per_token,
        8.0e-6 / CNY_PER_USD,
        "compshare glm-4.6 output",
    );
    approx(
        r.cache_read_input_token_cost,
        0.4e-6 / CNY_PER_USD,
        "compshare glm-4.6 cache_read",
    );

    let r = resolve(&price_of("minimax", "MiniMax-M2.json"));
    approx(
        r.input_cost_per_token,
        2.1e-6 / CNY_PER_USD,
        "minimax M2 input",
    );
    approx(
        r.output_cost_per_token,
        8.4e-6 / CNY_PER_USD,
        "minimax M2 output",
    );
    approx(
        r.cache_read_input_token_cost,
        0.21e-6 / CNY_PER_USD,
        "minimax M2 cache_read",
    );
    approx(
        r.cache_write_input_token_cost,
        2.625e-6 / CNY_PER_USD,
        "minimax M2 cache_write",
    );

    let r = resolve(&price_of(
        "siliconflow",
        "Pro/deepseek-ai/DeepSeek-V3.2.json",
    ));
    approx(
        r.input_cost_per_token,
        4.0e-6 / CNY_PER_USD,
        "sf V3.2 input",
    );
    approx(
        r.output_cost_per_token,
        6.0e-6 / CNY_PER_USD,
        "sf V3.2 output",
    );
    approx(
        r.cache_read_input_token_cost,
        0.4e-6 / CNY_PER_USD,
        "sf V3.2 cache_read",
    );

    let r = resolve(&price_of("kimi_coding", "kimi-for-coding.json"));
    approx(
        r.input_cost_per_token,
        7.2e-8 / CNY_PER_USD,
        "kimi_coding 占位 input",
    );
    approx(
        r.output_cost_per_token,
        7.2e-8 / CNY_PER_USD,
        "kimi_coding 占位 output",
    );
}

/// DeepSeek 搜索单价对齐官网（https://api-docs.deepseek.com/guides/search：Search $0.75 / 千次成功请求）。
#[test]
fn deepseek_search_price_is_official_usd() {
    let s = &protocols()["deepseek"]["tools_pricing"]["search"];
    assert_eq!(s["per_1000"].as_f64(), Some(0.75), "s={s}");
    assert_eq!(s["currency"], "USD", "s={s}");
}

#[test]
fn holiday_calendar_fixture_lists_loads_inherits_and_classifies_dates() {
    const FIXTURE: &[(&str, &str)] = &[
        (
            "AA",
            r#"{"code":"AA","name":{"en-US":"A"},"years":{"2026":{"holidays":["2026-01-01"],"workdays":["2026-01-03"]}}}"#,
        ),
        (
            "AA-BB",
            r#"{"code":"AA-BB","name":{"en-US":"A region"},"extends":"AA","years":{"2026":{"holidays":["2026-12-25"],"workdays":[]}}}"#,
        ),
    ];

    let list = holiday_calendar_list_from(FIXTURE);
    assert_eq!(list.len(), 2);
    assert_eq!(list[1].name["en-US"], "A region");
    let summary = serde_json::to_value(&list[1]).unwrap();
    assert_eq!(summary["name"]["en-US"], "A region");
    assert!(summary.get("names").is_none());

    let merged = holiday_calendar_get_from("AA-BB", FIXTURE).unwrap();
    let dates = &merged.years["2026"];
    assert_eq!(dates.holidays, ["2026-01-01", "2026-12-25"]);
    assert_eq!(dates.workdays, ["2026-01-03"]);
    assert_eq!(holiday_calendar_is_workday_from("AA-BB", "2026-01-03", FIXTURE), Some(true));
    assert_eq!(holiday_calendar_is_workday_from("AA-BB", "2026-01-01", FIXTURE), Some(false));
    assert_eq!(holiday_calendar_is_workday_from("AA-BB", "2026-01-05", FIXTURE), None);
    assert!(holiday_calendar_get_from("NOT-A-CALENDAR", FIXTURE).is_none());
}

#[test]
fn holiday_calendar_list_does_not_parse_year_data() {
    let calendars = holiday_calendar_list_from(&[(
        "AA",
        r#"{"code":"AA","name":{"en-US":"A"},"years":["date payload is deferred"]}"#,
    )]);
    assert_eq!(calendars.len(), 1);
    assert_eq!(calendars[0].name["en-US"], "A");
}

#[test]
fn bundled_holiday_calendars_parse_and_merge_real_region_dates() {
    let calendars = holiday_calendar_list();
    assert_eq!(calendars.len(), HOLIDAY_CALENDAR_FILES.len());

    for summary in calendars {
        let calendar = holiday_calendar_get(&summary.code)
            .unwrap_or_else(|| panic!("bundled calendar {} failed to parse", summary.code));
        assert_eq!(calendar.code, summary.code);
        assert!(calendar.years.contains_key("2026"), "{} lacks 2026", summary.code);
    }

    let england = holiday_calendar_get("GB-ENG").expect("bundled GB-ENG calendar");
    assert!(
        england.years["2026"].holidays.contains(&"2026-01-01".to_owned()),
        "GB-ENG must include inherited GB holidays"
    );
    assert!(
        england.years["2026"].holidays.contains(&"2026-04-06".to_owned()),
        "GB-ENG must include region holidays"
    );
}

/// issue 76 审查跟进护栏：官方 messages.md 的 `model` 参数「本接口当前支持 `kimi-k3.1-pro`、
/// `kimi-k3.1-pro-highspeed` 和 `kimi-k3`」（enum 同）——Anthropic Messages 端点只服务 K3 系列。
/// kimi / kimi_en 的 K2 系列条目（kimi-k2.6 / kimi-k2.7-code / kimi-k2.7-code-highspeed）
/// `supported_protocols` 修正为 `["openai"]`。注意：本条护栏是**数据/门禁层记录**，
/// 不是路由保证——当前端点选择只按入站协议匹配（`forward.rs::select_endpoint_for_protocol`），
/// 不读 per-model `supported_protocols`，运行时暂无强制；路由层缺口由跟进 issue 跟踪。
/// https://platform.kimi.com/docs/api/messages.md
#[test]
fn kimi_k2_models_exclude_anthropic_protocol() {
    for &(code, file, json) in pkg_models().iter() {
        if !matches!(code, "kimi" | "kimi_en") {
            continue;
        }
        let v = serde_json::from_str::<Value>(json).expect("model json");
        if !v["model_id"]
            .as_str()
            .unwrap_or_default()
            .starts_with("kimi-k2")
        {
            continue;
        }
        let protos = v["supported_protocols"].as_array().expect("supported_protocols");
        assert!(
            !protos.iter().any(|p| p.as_str() == Some("anthropic")),
            "{code}/{file} 的 supported_protocols 含 anthropic：K2 系列不在官方 Messages 端点 model enum 内，anthropic 协议请求会打到上游模型不存在"
        );
    }
}

/// 由包夹具数据构建 supported 索引（与 `refresh_presets_cache` 同一纯函数）。
fn pkg_supported_map() -> std::collections::HashMap<(String, String), std::sync::Arc<[crate::Protocol]>> {
    crate::model_entry::build_supported_map(
        crate::test_support::package_model_files()
            .iter()
            .map(|(c, _, raw)| (c.as_str(), raw.as_str())),
        presets(),
    )
}

/// supported_protocols 索引：包实数据命中 / 缺条目 None（4dbbc7c4 路由过滤的数据面）。
#[test]
fn model_supported_protocols_looks_up_package_entries() {
    let map = pkg_supported_map();
    let get = |c: &str, m: &str| map.get(&(c.to_string(), m.to_string())).cloned();
    let sup = get("commandcode", "deepseek/deepseek-v4-flash").expect("commandcode deepseek 条目应存在");
    assert!(sup.contains(&crate::Protocol::OpenAI));
    assert!(sup.contains(&crate::Protocol::OpenAIResponses));
    assert!(!sup.contains(&crate::Protocol::Anthropic));

    let claude = get("commandcode", "claude-sonnet-5-5").expect("commandcode claude 条目应存在");
    assert!(claude.contains(&crate::Protocol::Anthropic));

    // 缺条目（用户自建平台名 / 未登记模型）→ None，路由层按不约束处理
    assert!(get("my-own-platform", "some-model").is_none());
    assert!(get("commandcode", "not-a-real-model").is_none());
}

/// 推断回填判定（issue 185 设计口径）：条目 `supported_protocols` 恰等于该平台
/// `endpoints.default` 协议并集 = registry 缺省回填的推断值、非第一方数据 → 返回 None
/// （路由层不约束，宁可不过滤不可误排除）；不等（显式第一方数据）→ Some。
#[test]
fn model_supported_protocols_returns_none_for_inferred_values() {
    let map = pkg_supported_map();
    let get = |c: &str, m: &str| map.get(&(c.to_string(), m.to_string())).cloned();
    // kimi-k3 实数据 ['anthropic','openai'] 恰等于 kimi 端点并集（anthropic+openai）→ 推断，None
    assert!(
        get("kimi", "kimi-k3").is_none(),
        "恰等于端点并集的条目值属推断回填，不得当第一方约束数据"
    );

    // kimi-k2.6 实数据 ['openai'] ≠ kimi 并集 → 显式第一方数据，Some 且不含 anthropic
    let k2 = get("kimi", "kimi-k2.6").expect("显式条目（值 ≠ 端点并集）应返回 Some");
    assert!(k2.contains(&crate::Protocol::OpenAI));
    assert!(!k2.contains(&crate::Protocol::Anthropic));
}

/// 运行期索引由 `refresh_presets_cache` 从 DB 镜像行重建：未装载 → None，装载后命中，
/// 卸载（行删除）后再刷新又回到 None。
#[tokio::test]
async fn model_supported_protocols_runtime_index_follows_db_rows() {
    let _cache = crate::test_support::PRESET_CACHE_LOCK.lock().await;
    let (db, _dir) = crate::test_support::three_file_db().await;
    let doc = crate::test_support::package_manifest("moonshot");
    let kimi = doc["entries"].as_array().unwrap().iter().find(|e| e["code"] == "kimi").unwrap();
    crate::upsert_platform_presets(
        &db,
        vec![crate::models::PlatformPreset {
            code: "kimi".into(),
            preset_data: kimi["preset"].to_string(),
            updated_at: 0,
        }],
    )
    .await
    .unwrap();
    let models: Vec<_> = kimi["models"]
        .as_array()
        .unwrap()
        .iter()
        .filter_map(|m| crate::model_entry::model_entry_from_json("kimi", &m.to_string()))
        .collect();
    assert!(!models.is_empty());
    crate::upsert_model_entries(&db, models).await.unwrap();
    crate::refresh_presets_cache(&db).await.unwrap();
    let k2 = crate::model_supported_protocols("kimi", "kimi-k2.6").expect("DB 行装载后命中");
    assert!(k2.contains(&crate::Protocol::OpenAI) && !k2.contains(&crate::Protocol::Anthropic));
    assert!(crate::model_supported_protocols("kimi", "kimi-k3").is_none(), "推断回填不收录");

    crate::delete_mirror_rows_by_source(&db, "bundled").await.unwrap();
    crate::refresh_presets_cache(&db).await.unwrap();
    assert!(crate::model_supported_protocols("kimi", "kimi-k2.6").is_none());
    crate::registry::invalidate_presets_cache();
}

/// #259 审查修复：sideload（插件包）行无条件胜过 bundled——不比 last_updated。
/// 场景：官方包覆盖内置 code 后，未来某次发版 bump 了该 code 的 bundled 戳（大于
/// 安装时刻），doc 合并若仍比戳会把 effective doc 静默回退 bundled（DB 行完好但
/// 不可见）。sideload 行的所有权在插件包，bundled 戳再新也不得夺回。
#[test]
fn merge_presets_doc_sideload_row_beats_newer_bundled() {
    let bundled_stamp = presets()["protocols"]["kimi_coding"]["last_updated"]
        .as_i64()
        .expect("bundled kimi_coding 须带 last_updated");
    // sideload 行带「旧」戳（安装时刻 < 发版后的 bundled 戳）
    let sideload = format!(
        r#"{{"last_updated":{},"homepage":"https://sideload-wins"}}"#,
        bundled_stamp - 1000
    );
    let doc = merge_presets_doc_with_sideload_from(
        pkg_platforms(),
        [("kimi_coding", sideload.as_str())],
        Some(bundled_stamp - 1000),
        &["kimi_coding"],
        &[],
    );
    assert_eq!(
        doc["protocols"]["kimi_coding"]["homepage"],
        "https://sideload-wins",
        "sideload 行必须无条件胜出，bundled 戳更新也不得回退"
    );
    // 非 sideload 行照旧比戳（旧行不覆盖）
    let stale = format!(
        r#"{{"last_updated":{},"homepage":"https://stale"}}"#,
        bundled_stamp - 1
    );
    let doc2 = merge_presets_doc_with_sideload_from(pkg_platforms(), [("kimi_coding", stale.as_str())], Some(bundled_stamp - 1), &[], &[]);
    assert_ne!(doc2["protocols"]["kimi_coding"]["homepage"], "https://stale");
}

/// #363：hidden code（停用包平台）DB 行与 bundled 补齐双双剔除；
/// 非 hidden 的普通内置平台与 sideload 行为不变。
#[test]
fn merge_presets_doc_hidden_code_drops_bundled_fill() {
    let stale = r#"{"last_updated":1}"#;
    let doc = merge_presets_doc_with_sideload_from(
        pkg_platforms(),
        [("kimi_coding", stale)],
        Some(1),
        &["kimi_coding"],
        &["kimi"],
    );
    let protocols = doc["protocols"].as_object().expect("protocols");
    assert!(!protocols.contains_key("kimi"), "停用包平台不得经 bundled 补回");
    assert!(
        protocols.contains_key("kimi_coding"),
        "未停用的 sideload 行照常胜出"
    );
    assert!(
        protocols.contains_key("anthropic"),
        "普通内置平台不受 hidden 影响"
    );
}

// ═══ 合并自 aidog_db/src/test_custom_slots.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_custom_slots {
use crate::test_support::*;
use crate::*;

fn with_extra(name: &str, extra: &str) -> CreatePlatform {
    let mut p = sample_platform(name);
    p.extra = extra.to_string();
    p
}

/// 三文件库：计数只数 extra.custom_slots 含该键的平台；清理只删该键、保留其它键，写后重开读回无孤儿。
#[tokio::test]
async fn custom_slot_usage_and_purge_across_reopen() {
    let (db, dir) = three_file_db().await;
    let a = create_platform(&db, with_extra("a", r#"{"custom_slots":{"fast":["m1"],"bg":["m2"]},"breaker":{"open_secs":30}}"#)).await.unwrap();
    let b = create_platform(&db, with_extra("b", r#"{"custom_slots":{"bg":["x"]}}"#)).await.unwrap();
    let c = create_platform(&db, with_extra("c", "")).await.unwrap();
    assert_eq!(count_custom_slot_usage(&db, "fast").await.unwrap(), 1);
    assert_eq!(count_custom_slot_usage(&db, "bg").await.unwrap(), 2);
    assert_eq!(purge_custom_slot(&db, "fast").await.unwrap(), 1);
    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(()))).await.unwrap();
    assert_eq!(count_custom_slot_usage(&db, "fast").await.unwrap(), 0);
    let got = get_platform(&db, a.id).await.unwrap().unwrap();
    let v: serde_json::Value = serde_json::from_str(&got.extra).unwrap();
    assert!(v["custom_slots"].get("fast").is_none());
    assert_eq!(v["custom_slots"]["bg"], serde_json::json!(["m2"]));
    assert_eq!(v["breaker"]["open_secs"], 30);
    let gb = get_platform(&db, b.id).await.unwrap().unwrap();
    assert_eq!(gb.extra, r#"{"custom_slots":{"bg":["x"]}}"#);
    assert_eq!(get_platform(&db, c.id).await.unwrap().unwrap().extra, "");
}
}

// ═══ 合并自 aidog_db/src/test_startup_once.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_startup_once {
//! 启动慢根因回归：proxy_log 的一次性回填 / ANALYZE 不得每次启动重跑（大库上全表重写 + 全表扫描）。
use crate::test_support::*;

async fn reinit(db: &crate::Db) {
    crate::schema::init_tables_raw(db, std::sync::Arc::new(|_c, _m| Ok(())))
        .await
        .unwrap();
}

#[tokio::test]
async fn done_backfill_runs_once_not_every_startup() {
    let (db, _dir) = three_file_db().await;
    db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
        c.execute(
            "INSERT INTO proxy_log (id, platform_id, group_key, model, source_protocol, \
             status_code, est_cost, blocked_by, blocked_reason, created_at, deleted_at, done) \
             VALUES ('r', 1, '', 'm', 'anthropic', 200, 0, '', '', 1, 0, 0)",
            [],
        )?;
        Ok(())
    })
    .await
    .unwrap();
    reinit(&db).await; // = 重启
    let done: i64 = db
        .call_read_proxy_log_traced(None, std::panic::Location::caller(), |c| {
            c.query_row("SELECT done FROM proxy_log WHERE id = 'r'", [], |r| r.get(0))
        })
        .await
        .unwrap();
    assert_eq!(done, 0, "一次性回填第二次启动不应再改写存量行");
}
}

// ═══ 合并自 aidog_db/src/test_trace.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_trace {
use crate::*;

/// fmt_caller 取路径末段 + 行号，紧凑显示。
#[test]
fn fmt_caller_uses_basename_and_line() {
    let loc = std::panic::Location::caller(); // 本测试函数所在位置
    let out = fmt_caller(loc);
    // 形如 "<basename>.rs:<line>"：仅文件名末段（无路径分隔符）+ 冒号 + 数字行号。
    assert!(
        !out.contains('/') && !out.contains('\\'),
        "应只含文件名末段, got {out}"
    );
    assert!(out.contains(".rs:"), "got {out}");
    assert!(
        out.rsplit(':').next().unwrap().parse::<u32>().is_ok(),
        "got {out}"
    );
}

/// 空上下文（无 call_traced 设置）→ profile 回调取值应回退为 "-"。
#[test]
fn empty_ctx_renders_dash() {
    CURRENT_DB_CTX.with(|c| *c.borrow_mut() = DbCallCtx::default());
    let (req, caller) = CURRENT_DB_CTX.with(|c| {
        let c = c.borrow();
        (
            c.req.clone().unwrap_or_else(|| "-".to_string()),
            c.caller.map(fmt_caller).unwrap_or_else(|| "-".to_string()),
        )
    });
    assert_eq!(req, "-");
    assert_eq!(caller, "-");
}
}

// ═══ 合并自 aidog_db/src/test_connect_log_purge.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_connect_log_purge {
//! 代理日志-MITM隧道 票 01：一次性迁移删 proxy_log 中非 AI 隧道行
//! （source_protocol='http-connect' AND platform_id=0）；AI 隧道行与普通请求行不动。
use crate::test_support::*;

#[tokio::test]
async fn migration_purges_only_non_ai_connect_rows() {
    let (db, _dir) = three_file_db().await;
    db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
        c.execute(
            "INSERT INTO proxy_log (id, platform_id, group_key, model, source_protocol, \
             status_code, est_cost, blocked_by, blocked_reason, created_at, deleted_at) VALUES \
             ('non_ai', 0, '', '', 'http-connect', 200, 0, '', 'mitm_opaque', 1, 0), \
             ('ai', 7, '', '', 'http-connect', 200, 0, '', 'mitm_opaque', 1, 0), \
             ('chat', 0, '', 'm', 'anthropic', 200, 0, '', '', 1, 0)",
            [],
        )?;
        Ok(())
    })
    .await
    .unwrap();
    // 迁移是一次性的（migration_done 标记）；清标记模拟尚未迁移的旧库
    db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
        c.execute("DELETE FROM migration_done WHERE id = '20261109-01-purge'", [])
    })
    .await
    .unwrap();
    // 重跑 init（= 重启）触发 log.db 迁移，再读回
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(())))
        .await
        .unwrap();
    let ids: Vec<String> = db
        .call_read_proxy_log_traced(None, std::panic::Location::caller(), |c| {
            let mut s = c.prepare("SELECT id FROM proxy_log ORDER BY id")?;
            s.query_map([], |r| r.get(0))?.collect::<Result<Vec<_>, _>>()
        })
        .await
        .unwrap();
    assert_eq!(ids, vec!["ai".to_string(), "chat".to_string()]);
}
}

// ═══ 合并自 aidog_db/src/test_health_state.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_health_state {
use crate::health_state::*;
use crate::test_support::*;

// ── R4（routing-health-optim）：platform_health_state 持久化往返 ──

#[tokio::test]
async fn health_state_upsert_load_roundtrip() {
    let db = test_db().await;
    let row = PlatformHealthStateRow {
        platform_id: 42,
        breaker_state: "open".to_string(),
        breaker_until_ms: 1_800_000,
        quota_cooldown_until_ms: 1_700_000,
        quota_verdict_until_ms: 1_600_000,
        auth_cooldown_until_ms: 0,
        balance_cooldown_until_ms: 1_650_000,
        last_connect_fail_ms: 1_000_000,
        updated_at: 900_000,
        breaker_fails: 0,
        breaker_last_fail_ms: 0,
    };
    upsert_platform_health_state(&db, row.clone())
        .await
        .unwrap();
    // 二次 upsert（清除语义：整行覆盖）
    let cleared = PlatformHealthStateRow {
        platform_id: 42,
        breaker_state: "closed".to_string(),
        ..Default::default()
    };
    upsert_platform_health_state(&db, cleared).await.unwrap();
    let rows = load_platform_health_states(&db).await.unwrap();
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].platform_id, 42);
    assert_eq!(rows[0].breaker_state, "closed");
    assert_eq!(rows[0].breaker_until_ms, 0);
}

#[tokio::test]
async fn health_state_verdict_column_roundtrip() {
    let (db, _dir) = three_file_db().await;
    let row = PlatformHealthStateRow {
        platform_id: 7,
        quota_cooldown_until_ms: 1_700_000,
        quota_verdict_until_ms: 1_600_000,
        ..Default::default()
    };
    upsert_platform_health_state(&db, row.clone())
        .await
        .unwrap();
    let rows = load_platform_health_states(&db).await.unwrap();
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].quota_cooldown_until_ms, 1_700_000);
    assert_eq!(
        rows[0].quota_verdict_until_ms, 1_600_000,
        "判定列须独立落库"
    );
}

#[tokio::test]
async fn health_state_load_empty_table() {
    let db = test_db().await;
    assert!(load_platform_health_states(&db).await.unwrap().is_empty());
}
}

// ═══ 合并自 aidog_db/src/test_api_call_log.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_api_call_log {
use crate::test_support::*;
use crate::*;
use rusqlite::params;

/// 三文件库：写后重开 DB 读回；字段正确、success 派生、倒序。
#[tokio::test]
async fn api_call_log_roundtrip_across_reopen() {
    let (db, dir) = three_file_db().await;
    insert_api_call_log(&db, "platform_list", 200, 12, "curl/8", API_CALL_SOURCE_THIRD_PARTY).await.unwrap();
    insert_api_call_log(&db, "platform_delete", 403, 3, "", API_CALL_SOURCE_SETTINGS_TEST).await.unwrap();
    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(()))).await.unwrap();
    let rows = list_api_call_logs(&db, 10).await.unwrap();
    assert_eq!(rows.len(), 2);
    assert_eq!(rows[0].command, "platform_delete");
    assert!(!rows[0].success);
    assert_eq!(rows[0].status_code, 403);
    assert_eq!(rows[0].source, "settings_test");
    assert_eq!(rows[1].command, "platform_list");
    assert!(rows[1].success);
    assert_eq!(rows[1].duration_ms, 12);
    assert_eq!(rows[1].user_agent, "curl/8");
    assert_eq!(rows[1].source, "third_party");
}

/// 迁移幂等：同一 log.db 重复跑 early migration 不报错、不丢行。
#[tokio::test]
async fn api_call_log_migration_idempotent() {
    let (db, _dir) = three_file_db().await;
    insert_api_call_log(&db, "x", 200, 1, "", API_CALL_SOURCE_THIRD_PARTY).await.unwrap();
    for _ in 0..2 {
        db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
            crate::schema_early::run_migrations_proxy_log_early(c)?;
            Ok(())
        })
        .await
        .unwrap();
    }
    assert_eq!(list_api_call_logs(&db, 10).await.unwrap().len(), 1);
}

/// 超过 7 天的行被清理，7 天内的保留。
#[tokio::test]
async fn api_call_log_cleanup_drops_rows_older_than_retention() {
    let (db, _dir) = three_file_db().await;
    insert_api_call_log(&db, "fresh", 200, 1, "", API_CALL_SOURCE_THIRD_PARTY).await.unwrap();
    let old = now() - 8 * 86_400_000;
    let edge = now() - 6 * 86_400_000;
    db.call_proxy_log_traced(None, std::panic::Location::caller(), move |c| {
        for (cmd, ts) in [("old", old), ("edge", edge)] {
            c.execute(
                "INSERT INTO api_call_log (created_at, command) VALUES (?1, ?2)",
                params![ts, cmd],
            )?;
        }
        Ok(())
    })
    .await
    .unwrap();
    cleanup_api_call_logs(&db, API_CALL_LOG_RETENTION_DAYS).await.unwrap();
    let mut names: Vec<_> = list_api_call_logs(&db, 10).await.unwrap().into_iter().map(|r| r.command).collect();
    names.sort();
    assert_eq!(names, ["edge", "fresh"]);
}
}

// ═══ 合并自 aidog_db/src/test_session_name.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_session_name {
//! session_name_cache：三文件库（主库路由）写后重开读回 + 30 天清理。
use crate::session_name::*;
use crate::test_support::*;
use crate::{Db, now};
use rusqlite::params;

async fn set_updated_at(db: &Db, client: &'static str, sid: &'static str, secs: i64) {
    db.call_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "UPDATE session_name_cache SET updated_at = ?3 WHERE client = ?1 AND session_id = ?2",
            params![client, sid, secs],
        )?;
        Ok(())
    })
    .await
    .unwrap();
}

#[tokio::test]
async fn put_then_reopen_reads_back_and_upserts() {
    let (db, dir) = three_file_db().await;
    assert_eq!(get_session_name_cache(&db, "claude_code", "s1").await.unwrap(), None);
    put_session_name_cache(&db, "claude_code", "s1", r#"{"name":"a"}"#).await.unwrap();
    put_session_name_cache(&db, "claude_code", "s1", r#"{"name":"b"}"#).await.unwrap();
    put_session_name_cache(&db, "codex", "s1", r#"{"name":"c"}"#).await.unwrap();
    drop(db);

    // 重开同一组文件：数据真落盘；主键含 client，同 session_id 不串。
    let db2 = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    assert_eq!(
        get_session_name_cache(&db2, "claude_code", "s1").await.unwrap().as_deref(),
        Some(r#"{"name":"b"}"#)
    );
    assert_eq!(
        get_session_name_cache(&db2, "codex", "s1").await.unwrap().as_deref(),
        Some(r#"{"name":"c"}"#)
    );
}

#[tokio::test]
async fn cleanup_drops_rows_older_than_30_days() {
    let (db, dir) = three_file_db().await;
    put_session_name_cache(&db, "claude_code", "old", "{}").await.unwrap();
    put_session_name_cache(&db, "claude_code", "fresh", "{}").await.unwrap();
    let day = 24 * 3600;
    set_updated_at(&db, "claude_code", "old", now() / 1000 - 31 * day).await;
    set_updated_at(&db, "claude_code", "fresh", now() / 1000 - 29 * day).await;

    cleanup_session_name_cache(&db).await.unwrap();
    drop(db);

    let db2 = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    assert_eq!(get_session_name_cache(&db2, "claude_code", "old").await.unwrap(), None);
    assert!(get_session_name_cache(&db2, "claude_code", "fresh").await.unwrap().is_some());
}

#[tokio::test]
async fn startup_init_purges_stale_rows() {
    let (db, _dir) = three_file_db().await;
    put_session_name_cache(&db, "codex", "old", "{}").await.unwrap();
    set_updated_at(&db, "codex", "old", now() / 1000 - 40 * 24 * 3600).await;
    // 再跑一遍 init（= 下次启动）：迁移幂等且顺带清过期行。
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(())))
        .await
        .unwrap();
    assert_eq!(get_session_name_cache(&db, "codex", "old").await.unwrap(), None);
}
}

// ═══ 合并自 aidog_db/src/test_session_key.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_session_key {
//! 票 08 会话归组：proxy_log.session_key 列迁移（migration 20261107-01）+ 写读回。
//! three_file_db：proxy_log 走 log.db 独立文件路径，错路由当场 `no such table`
//! （db-pool-routing.md：内存库三 handle 同连接，路由错误测不出）。


use crate::test_support::three_file_db;

#[tokio::test]
async fn session_key_column_exists_after_migration() {
    let (db, _dir) = three_file_db().await;
    db.call_read_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        let has = conn
            .prepare("PRAGMA table_info(proxy_log)")?
            .query_map([], |r| r.get::<_, String>(1))?
            .filter_map(Result::ok)
            .any(|c| c == "session_key");
        assert!(has, "proxy_log 缺 session_key 列（migration 20261107-01 未生效）");
        Ok(())
    })
    .await
    .expect("pragma proxy_log");
}

#[tokio::test]
async fn session_key_write_read_back() {
    let (db, _dir) = three_file_db().await;
    let id = "sk_roundtrip_0001".to_string();
    db.call_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        conn.execute(
            "INSERT INTO proxy_log (id, group_key, session_key, created_at, status_code, done) \
             VALUES (?1, 'gk_test', '3f2b8c9e-1111-2222-3333-444455556666', 1000, 200, 1)",
            rusqlite::params![id],
        )?;
        Ok(())
    })
    .await
    .expect("insert with session_key");
    db.call_read_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        let got: String = conn.query_row(
            "SELECT session_key FROM proxy_log WHERE id = 'sk_roundtrip_0001'",
            [],
            |r| r.get(0),
        )?;
        assert_eq!(got, "3f2b8c9e-1111-2222-3333-444455556666");
        Ok(())
    })
    .await
    .expect("read back session_key");
}

#[tokio::test]
async fn session_key_defaults_empty_for_existing_rows() {
    let (db, _dir) = three_file_db().await;
    let id = "sk_default_0001".to_string();
    db.call_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        // 不带 session_key 的插入（模拟旧写入方 / 存量行）→ DEFAULT ''
        conn.execute(
            "INSERT INTO proxy_log (id, group_key, created_at) VALUES (?1, 'gk_test', 1000)",
            rusqlite::params![id],
        )?;
        Ok(())
    })
    .await
    .expect("insert without session_key");
    db.call_read_proxy_log_traced(None, std::panic::Location::caller(), move |conn| {
        let got: String = conn.query_row(
            "SELECT session_key FROM proxy_log WHERE id = 'sk_default_0001'",
            [],
            |r| r.get(0),
        )?;
        assert_eq!(got, "", "存量行 DEFAULT '' = 未归组（spec D4a）");
        Ok(())
    })
    .await
    .expect("read default session_key");
}
}

// ═══ 合并自 aidog_db/src/test_group_max_attempts.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_group_max_attempts {
//! 请求尝试-逐次重算 票 01：最大尝试次数 1–10 校验 + migration 20261110-12（全部分组置 10，一次性）。
use crate::test_support::*;
use crate::*;

async fn set_raw(db: &Db, name: &str, n: i64) {
    let name = name.to_string();
    db.call_platform_traced(None, std::panic::Location::caller(), move |c| {
        c.execute("UPDATE \"group\" SET max_retries = ?1 WHERE name = ?2", rusqlite::params![n, name])?;
        Ok(())
    })
    .await
    .unwrap();
}

async fn run(db: &Db, reset: bool) -> u64 {
    db.call_platform_traced(None, std::panic::Location::caller(), move |c| {
        if reset {
            c.execute("DELETE FROM migration_done", [])?;
        }
        Ok(crate::schema_late::reset_group_max_attempts(c))
    })
    .await
    .unwrap()
}

async fn max_of(db: &Db, name: &str) -> u32 {
    let name = name.to_string();
    db.call_read_platform_traced(None, std::panic::Location::caller(), move |c| {
        c.query_row("SELECT max_retries FROM \"group\" WHERE name = ?1", [name], |r| r.get::<_, u32>(0))
    })
    .await
    .unwrap()
}

#[tokio::test]
async fn create_and_update_reject_out_of_range() {
    let db = test_db().await;
    for bad in [0u32, 11, 100] {
        let mut input = sample_group(&format!("bad{bad}"), vec![]);
        input.max_retries = bad;
        assert!(create_group(&db, input).await.is_err(), "create {bad}");
    }
    for ok in [1u32, 10] {
        let mut input = sample_group(&format!("ok{ok}"), vec![]);
        input.max_retries = ok;
        assert_eq!(create_group(&db, input).await.unwrap().max_retries, ok);
    }
    let g = create_group(&db, sample_group("upd", vec![])).await.unwrap();
    for bad in [0u32, 11] {
        let r = update_group(&db, UpdateGroup {
            id: g.id, name: None, routing_mode: None, request_timeout_secs: 0, connect_timeout_secs: 0,
            source_protocol: None, max_retries: Some(bad), model_mappings: vec![], is_default: None,
        })
        .await;
        assert!(r.is_err(), "update {bad}");
    }
    assert_eq!(get_group(&db, g.id).await.unwrap().unwrap().max_retries, 10, "校验失败不落库");
}

#[tokio::test]
async fn migration_sets_all_groups_to_10_and_is_one_shot() {
    let (db, dir) = three_file_db().await;
    for n in ["a", "b", "c"] {
        create_group(&db, sample_group(n, vec![])).await.unwrap();
    }
    for (n, v) in [("a", 2i64), ("b", 5), ("c", 0)] {
        set_raw(&db, n, v).await;
    }
    assert_eq!(run(&db, true).await, 3);

    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    for n in ["a", "b", "c"] {
        assert_eq!(max_of(&db, n).await, 10, "{n}");
    }

    // 一次性：用户之后改成 3，二次运行 / 重启都不得再覆盖
    set_raw(&db, "a", 3).await;
    assert_eq!(run(&db, false).await, 0);
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(()))).await.unwrap();
    assert_eq!(max_of(&db, "a").await, 3);
}
}

// ═══ 合并自 aidog_db/src/test_time_rule_slot_switch_migration.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_time_rule_slot_switch_migration {
//! 时段档-模型配置对齐 票 03：migration 20261110-13（已有时段档补本档内置槽开关，取平台级开关，排除自定义槽名）。
use crate::test_support::*;
use serde_json::{Value, json};

async fn insert_raw(db: &crate::Db, id: i64, extra: &str) {
    let extra = extra.to_string();
    db.call_platform_traced(None, std::panic::Location::caller(), move |c| {
        c.execute(
            "INSERT INTO platform (id, name, models, extra) VALUES (?1, ?2, '{}', ?3)",
            rusqlite::params![id, format!("p{id}"), extra],
        )?;
        Ok(())
    })
    .await
    .unwrap();
}

async fn read_extra(db: &crate::Db, id: i64) -> Value {
    db.call_read_platform_traced(None, std::panic::Location::caller(), move |c| {
        let e: String = c.query_row("SELECT extra FROM platform WHERE id = ?1", [id], |r| r.get(0))?;
        Ok(serde_json::from_str(&e).unwrap_or(Value::Null))
    })
    .await
    .unwrap()
}

async fn run(db: &crate::Db) -> u64 {
    db.call_platform_traced(None, std::panic::Location::caller(), move |c| {
        Ok(crate::schema_late::backfill_time_rule_slot_switches(c))
    })
    .await
    .unwrap()
}

async fn reopen(db: crate::Db, dir: &tempfile::TempDir) -> crate::Db {
    drop(db);
    crate::Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap()
}

const RULE: &str = r#"{"windows":[],"models":{"default":["n"]}}"#;

/// 缺开关集合的档写入平台级内置槽开关（含旧键，排除自定义槽名）；已有集合（含空数组）不覆盖。
#[tokio::test]
async fn migration_20261110_13_fills_builtin_switches_only() {
    let (db, dir) = three_file_db().await;
    insert_raw(
        &db,
        1,
        &format!(
            r#"{{"disabled_slots":["opus","fast","embedding"],"soft_disabled_slots":["gpt","opus"],
              "time_windows":[{RULE},{{"windows":[],"models":{{}},"disabled_slots":[]}},{{"windows":[],"models":{{}},"disabled_slots":["haiku"]}}]}}"#
        ),
    )
    .await;
    // 平台级无开关：档写入空集合（表示「有集合」）
    insert_raw(&db, 2, &format!(r#"{{"time_windows":[{RULE}]}}"#)).await;
    // 无时段档：不动
    insert_raw(&db, 3, r#"{"disabled_slots":["opus"]}"#).await;

    assert_eq!(run(&db).await, 2, "平台 1、2 被改");

    let db = reopen(db, &dir).await;
    let e1 = read_extra(&db, 1).await;
    assert_eq!(e1["time_windows"][0]["disabled_slots"], json!(["opus", "embedding", "gpt"]), "排除自定义槽 fast");
    assert_eq!(e1["time_windows"][1]["disabled_slots"], json!([]), "已有空集合不覆盖");
    assert_eq!(e1["time_windows"][2]["disabled_slots"], json!(["haiku"]), "已有集合不覆盖");
    assert_eq!(e1["disabled_slots"], json!(["opus", "fast", "embedding"]), "平台级开关原样");
    assert_eq!(read_extra(&db, 2).await["time_windows"][0]["disabled_slots"], json!([]));
    assert_eq!(read_extra(&db, 3).await, json!({"disabled_slots":["opus"]}));
}

/// 幂等：二次运行零变化，档内结果不变。
#[tokio::test]
async fn migration_20261110_13_is_idempotent() {
    let (db, _dir) = three_file_db().await;
    insert_raw(&db, 1, &format!(r#"{{"disabled_slots":["opus"],"time_windows":[{RULE}]}}"#)).await;
    assert_eq!(run(&db).await, 1);
    let first = read_extra(&db, 1).await;
    assert_eq!(run(&db).await, 0, "二次运行无变化");
    assert_eq!(read_extra(&db, 1).await, first);
}

#[tokio::test]
async fn migration_20261110_13_skips_broken_json() {
    let (db, _dir) = three_file_db().await;
    insert_raw(&db, 1, "{broken").await;
    insert_raw(&db, 2, &format!(r#"{{"disabled_slots":["gpt"],"time_windows":[{RULE}]}}"#)).await;
    assert_eq!(run(&db).await, 1, "损坏行跳过，不中断其余行");
    assert_eq!(read_extra(&db, 2).await["time_windows"][0]["disabled_slots"], json!(["gpt"]));
}
}

// ═══ 合并自 aidog_db/src/test_tool_log.rs（原 super = crate） ═══
#[cfg(test)]
mod merged_from_tool_log {
use crate::test_support::*;
use crate::*;
use crate::models::{ToolLog, ToolLogFilter, ToolLogStats};
use rusqlite::params;

fn row(tool: &str, trigger: &str, group: &str, query: &str) -> ToolLog {
    ToolLog {
        tool: tool.into(),
        trigger: trigger.into(),
        group_name: group.into(),
        platform: "glm".into(),
        query: query.into(),
        result_count: 3,
        engines: r#"[{"engine":"bing","count":3,"latency_ms":12,"error":null}]"#.into(),
        duration_ms: 40,
        success: true,
        error: String::new(),
        result: "R".into(),
        ..Default::default()
    }
}

/// 三文件库：写后重开读回；列表不带 result、详情带；按 tool/trigger/group 筛选；倒序分页。
#[tokio::test]
async fn tool_log_roundtrip_filter_and_detail_across_reopen() {
    let (db, dir) = three_file_db().await;
    let a = insert_tool_log(&db, &row("web_search", "gateway", "g1", "rust")).await.unwrap();
    insert_tool_log(&db, &row("web_fetch", "mcp", "g2", "http://x")).await.unwrap();
    let mut failed = row("web_search", "mcp", "g1", "boom");
    failed.success = false;
    failed.error = "all engines failed".into();
    insert_tool_log(&db, &failed).await.unwrap();
    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    crate::schema::init_tables_raw(&db, std::sync::Arc::new(|_c, _m| Ok(()))).await.unwrap();

    let all = list_tool_logs(&db, &ToolLogFilter::default(), 10, 0).await.unwrap();
    assert_eq!(all.total, 3);
    assert_eq!(all.rows[0].query, "boom", "倒序：最新在前");
    assert!(!all.rows[0].success);
    assert_eq!(all.rows[0].error, "all engines failed");
    assert!(all.rows.iter().all(|r| r.result.is_empty()), "列表不带 result");

    let f = ToolLogFilter { tool: Some("web_search".into()), ..Default::default() };
    assert_eq!(list_tool_logs(&db, &f, 10, 0).await.unwrap().total, 2);
    let f = ToolLogFilter { trigger: Some("gateway".into()), ..Default::default() };
    let g = list_tool_logs(&db, &f, 10, 0).await.unwrap();
    assert_eq!((g.total, g.rows.len(), g.rows[0].id), (1, 1, a));
    let f = ToolLogFilter { group_name: Some("g2".into()), ..Default::default() };
    assert_eq!(list_tool_logs(&db, &f, 10, 0).await.unwrap().rows[0].tool, "web_fetch");
    let page2 = list_tool_logs(&db, &ToolLogFilter::default(), 2, 2).await.unwrap();
    assert_eq!((page2.total, page2.rows.len()), (3, 1));

    let d = get_tool_log(&db, a).await.unwrap().expect("detail");
    assert_eq!(d.result, "R");
    assert_eq!(d.platform, "glm");
    assert!(d.engines.contains("bing"));
    assert!(d.created_at > 0);
    assert!(get_tool_log(&db, 9999).await.unwrap().is_none());
}

/// 迁移幂等：重复跑 log.db early migration 不报错、不丢行。
#[tokio::test]
async fn tool_log_migration_idempotent() {
    let (db, _dir) = three_file_db().await;
    insert_tool_log(&db, &row("web_search", "mcp", "g", "q")).await.unwrap();
    for _ in 0..2 {
        db.call_proxy_log_traced(None, std::panic::Location::caller(), |c| {
            crate::schema_early::run_migrations_proxy_log_early(c)?;
            Ok(())
        })
        .await
        .unwrap();
    }
    assert_eq!(list_tool_logs(&db, &ToolLogFilter::default(), 10, 0).await.unwrap().total, 1);
}

/// 清理：超过 days 的删，days==0 不清。
#[tokio::test]
async fn tool_log_cleanup_respects_days_and_zero() {
    let (db, _dir) = three_file_db().await;
    insert_tool_log(&db, &row("web_search", "mcp", "g", "fresh")).await.unwrap();
    let old = now() - 40 * 86_400_000;
    db.call_proxy_log_traced(None, std::panic::Location::caller(), move |c| {
        c.execute("INSERT INTO tool_log (created_at, tool, query) VALUES (?1,'web_search','old')", params![old])?;
        Ok(())
    })
    .await
    .unwrap();
    cleanup_tool_logs(&db, 0).await.unwrap();
    assert_eq!(list_tool_logs(&db, &ToolLogFilter::default(), 10, 0).await.unwrap().total, 2, "0=永久保留");
    cleanup_tool_logs(&db, 30).await.unwrap();
    let rows = list_tool_logs(&db, &ToolLogFilter::default(), 10, 0).await.unwrap().rows;
    assert_eq!(rows.len(), 1);
    assert_eq!(rows[0].query, "fresh");
}

/// 时间窗 / success 筛选 + 统计：写后重开读回。
#[tokio::test]
async fn tool_log_time_success_filter_and_stats_across_reopen() {
    let (db, dir) = three_file_db().await;
    let day = 86_400_000i64;
    let today = 10 * day;
    for (at, tool, ok) in [
        (today + 10, "web_search", 1),
        (today + 20, "web_search", 0),
        (today + 30, "web_fetch", 0),
        (today - day, "web_search", 1),
        (today - 2 * day, "web_search", 0),
    ] {
        db.call_proxy_log_traced(None, std::panic::Location::caller(), move |c| {
            c.execute(
                "INSERT INTO tool_log (created_at, tool, success, query) VALUES (?1,?2,?3,'q')",
                params![at, tool, ok],
            )?;
            Ok(())
        })
        .await
        .unwrap();
    }
    drop(db);
    let db = Db::new(dir.path().join("aidog.db").to_str().unwrap()).await.unwrap();
    let f = |ts: Option<i64>, te: Option<i64>, ok: Option<bool>| ToolLogFilter {
        time_start: ts,
        time_end: te,
        success: ok,
        ..Default::default()
    };
    let n = |f: ToolLogFilter| {
        let db = &db;
        async move { list_tool_logs(db, &f, 50, 0).await.unwrap().total }
    };
    assert_eq!(n(f(Some(today), None, None)).await, 3);
    assert_eq!(n(f(Some(today), Some(today + 20), None)).await, 2);
    assert_eq!(n(f(None, None, Some(false))).await, 3);
    assert_eq!(n(f(Some(today), None, Some(true))).await, 1);

    let s = tool_log_stats(&db, &ToolLogFilter::default(), today).await.unwrap();
    assert_eq!(s, ToolLogStats { today_calls: 3, today_failed: 2, total: 5 });
    let only_search = ToolLogFilter { tool: Some("web_search".into()), ..Default::default() };
    let s = tool_log_stats(&db, &only_search, today).await.unwrap();
    assert_eq!(s, ToolLogStats { today_calls: 2, today_failed: 1, total: 4 });
}
}
