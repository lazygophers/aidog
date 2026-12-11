//! proxy_log 大字段原文压缩（票 01 原文压缩落库）：写入侧对目录 `large` 列做
//! 「字节长度 ≥ 阈值则 zstd level 3 压缩」，读取侧检测 zstd magic 解压。
//!
//! 压缩值以 BLOB 绑定入库（列 affinity TEXT 不转换 BLOB）；存量行与低于阈值的值
//! 仍是 TEXT。读取侧只对 Blob 值解压——TEXT 必为原文（zstd magic `28 B5 2F FD`
//! 含孤立续字节，不是合法 UTF-8，任何 Text 值都不可能以它开头），存量兼容零迁移。
//!
//! strip / retention 清空 / 首写掩码 / 队列携带都操作内存中的原文或 SQL 列名，
//! 不经过本模块，语义不变。

use std::sync::LazyLock;

use rusqlite::types::{ToSql, ToSqlOutput, Value, ValueRef};

/// 原文字节长度达到该阈值才压缩（小于阈值压缩开销大于收益）。
pub const LARGE_COMPRESS_THRESHOLD: usize = 4096;

/// zstd 压缩等级。level 1 优先降低写入侧的压缩开销：A/B 实测 level 3 时编码开销
/// 超过省下的加密写页开销（CPU/请求 +9.4%），level 1 翻正（−13.7%）且压缩比仍 3.3×。
const ZSTD_LEVEL: i32 = 1;

const ZSTD_MAGIC: [u8; 4] = [0x28, 0xB5, 0x2F, 0xFD];

/// 解压防护上限：原文列历史最大约百 KiB 级，256 MiB 足够容纳且拦截损坏库里的炸弹。
/// `Take` 套在 Decoder 输出上，限的是解压后字节数（限输入拦不住压缩炸弹）。
const DECOMPRESS_LIMIT: u64 = 256 * 1024 * 1024;

static LARGE_COL_NAMES: LazyLock<std::collections::HashSet<&'static str>> = LazyLock::new(|| {
    crate::proxy_log_catalog::PROXY_LOG_CATALOG
        .iter()
        .filter_map(|c| c.large.map(|_| c.name))
        .collect()
});

/// SQL 绑定值：原文（Text）或 zstd 压缩字节（Blob）。
pub enum LargeBind<'a> {
    Plain(&'a str),
    Zstd(std::borrow::Cow<'a, [u8]>),
}

impl ToSql for LargeBind<'_> {
    fn to_sql(&self) -> rusqlite::Result<ToSqlOutput<'_>> {
        match self {
            Self::Plain(s) => s.to_sql(),
            Self::Zstd(b) => b.to_sql(),
        }
    }
}

/// 写入侧单点：目录 `large` 列且原文 ≥ [`LARGE_COMPRESS_THRESHOLD`] 且压缩确有缩小
/// 时返回 Zstd，否则原样 Plain。调用点覆盖全部 proxy_log 写入路径。
pub fn compress_bind<'a>(col: &str, v: &'a str) -> LargeBind<'a> {
    if v.len() >= LARGE_COMPRESS_THRESHOLD
        && (v.len() as u64) <= DECOMPRESS_LIMIT
        && LARGE_COL_NAMES.contains(col)
        && let Ok(c) = zstd::encode_all(v.as_bytes(), ZSTD_LEVEL)
        && c.len() < v.len()
    {
        return LargeBind::Zstd(std::borrow::Cow::Owned(c));
    }
    LargeBind::Plain(v)
}

/// 读取侧：Blob 值以 zstd magic 开头即解压为 UTF-8 原文；其余（含损坏字节）返回 None
/// 由调用方报错。Text / Null 永不进入本函数（调用方按 ValueRef 分流）。
pub fn decompress_blob(b: &[u8]) -> Option<String> {
    decode_bounded(b, DECOMPRESS_LIMIT)
}

fn decode_bounded(b: &[u8], limit: u64) -> Option<String> {
    use std::io::Read;
    if !b.starts_with(&ZSTD_MAGIC) {
        return None;
    }
    let mut out = Vec::new();
    let mut decoder = zstd::stream::Decoder::new(b).ok()?;
    decoder.window_log_max(28).ok()?;
    // 多读一个字节以区分刚好达到上限与超限，拒绝返回被截断的原文。
    let len = decoder.take(limit + 1).read_to_end(&mut out).ok()?;
    if len as u64 > limit {
        return None;
    }
    String::from_utf8(out).ok()
}

/// 读取 `large` 列：Text 原样、Null 空串、Blob 解压；解压失败按列类型错误上抛。
pub fn read_large_col(row: &rusqlite::Row, idx: usize) -> rusqlite::Result<String> {
    match row.get_ref(idx)? {
        ValueRef::Text(t) => Ok(String::from_utf8_lossy(t).into_owned()),
        ValueRef::Blob(b) => decompress_blob(b).ok_or_else(|| {
            rusqlite::Error::InvalidColumnType(
                idx,
                String::new(),
                Value::Blob(b.to_vec()).data_type(),
            )
        }),
        ValueRef::Null => Ok(String::new()),
        _ => Err(rusqlite::Error::InvalidColumnType(
            idx,
            String::new(),
            Value::Integer(0).data_type(),
        )),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn long_json() -> String {
        let entry = r#"{"type":"text","text":"这是一段重复的日志原文内容，用于压测试。"}"#;
        entry.repeat(300)
    }

    #[test]
    fn large_value_compresses_and_round_trips() {
        let v = long_json();
        assert!(v.len() >= LARGE_COMPRESS_THRESHOLD);
        let bind = compress_bind("request_body", &v);
        let LargeBind::Zstd(b) = &bind else {
            panic!("超阈值原文应压缩");
        };
        assert!(b.len() < v.len() / 3, "JSON 原文压缩比应优于 3×，实际 {} -> {}", v.len(), b.len());
        assert_eq!(decompress_blob(b).unwrap(), v);
    }

    #[test]
    fn small_value_stays_plain() {
        let v = "{\"q\":\"hi\"}";
        assert!(matches!(compress_bind("request_body", v), LargeBind::Plain(_)));
        assert!(matches!(compress_bind("request_body", &long_json()[..100]), LargeBind::Plain(_)));
    }

    #[test]
    fn non_large_col_never_compresses() {
        // field_trace 归上游 raw 但非 large 列：不压缩。
        assert!(matches!(compress_bind("field_trace", &long_json()), LargeBind::Plain(_)));
        assert!(matches!(compress_bind("model", &long_json()), LargeBind::Plain(_)));
    }

    #[test]
    fn high_entropy_value_shrinks_or_falls_back_plain() {
        // 高熵伪随机 hex：压缩后仍可能略缩小；断言「要么 Plain、要么 Zstd 严格小于原文」。
        let hex = b"0123456789abcdef";
        let mut x: u64 = 0x9E37_79B9_7F4A_7C15;
        let v: String = (0..8192)
            .map(|_| {
                x = x.wrapping_mul(6364136223846793005).wrapping_add(1442695040888963407);
                hex[((x >> 60) & 15) as usize] as char
            })
            .collect();
        assert!(v.len() >= LARGE_COMPRESS_THRESHOLD);
        match compress_bind("response_body", &v) {
            LargeBind::Plain(_) => {}
            LargeBind::Zstd(b) => assert!(b.len() < v.len()),
        }
    }

    #[test]
    fn text_body_starting_with_magic_chars_never_mistreated() {
        // zstd magic 字节 28 B5 2F FD 不是合法 UTF-8，Text 值不可能以它开头；
        // 以「形似」字符 (µ/ý 开头的原文走 Text 路径原样返回，不解压。
        let v = format!("(µ/ý{}", long_json());
        assert!(v.len() >= LARGE_COMPRESS_THRESHOLD);
        let LargeBind::Zstd(b) = compress_bind("request_body", &v) else {
            panic!("超阈值仍应压缩");
        };
        assert_eq!(decompress_blob(&b).unwrap(), v);
        assert_eq!(decompress_blob(b"not zstd at all"), None);
    }

    #[test]
    fn rejects_truncated_frames_and_output_over_limit() {
        let long = "a".repeat(LARGE_COMPRESS_THRESHOLD);
        let LargeBind::Zstd(b) = compress_bind("request_body", &long) else {
            panic!("应压缩");
        };
        let len = long.len() as u64;
        assert_eq!(decode_bounded(&b, len - 1), None);
        assert_eq!(decode_bounded(&b, len).as_deref(), Some(long.as_str()));
        assert_eq!(decompress_blob(&b[..b.len() / 2]), None);
    }

    #[test]
    fn hardcoded_write_names_match_catalog() {
        // proxy_log.rs 写入侧按名调 compress_bind 的 8 个列名必须与目录 large 列一致，
        // 目录改名时此处红，防止硬编码名静默漂移。
        let catalog_large: Vec<&str> = crate::proxy_log_catalog::PROXY_LOG_CATALOG
            .iter()
            .filter_map(|c| c.large.map(|_| c.name))
            .collect();
        let hardcoded = [
            "request_headers",
            "request_body",
            "upstream_request_headers",
            "upstream_request_body",
            "response_body",
            "upstream_response_headers",
            "user_response_headers",
            "user_response_body",
        ];
        let mut a = catalog_large.clone();
        a.sort();
        let mut b = hardcoded.to_vec();
        b.sort();
        assert_eq!(a, b, "写入侧硬编码列名与目录 large 列不一致");
    }
}
