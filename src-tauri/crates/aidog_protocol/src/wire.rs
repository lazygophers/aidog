//! 轻量 wire 协议标识：SDK 对 wire 协议的唯一表示。
//!
//! 词表与宿主 `aidog_db::models::Protocol::wire_str`（serde rename 值）一致；
//! SDK 不依赖 aidog_db，任何 wire 名字符串都合法。转换器按已知 wire 名分派行为，
//! 未知名一律落 OpenAI 族兜底分支（与原 `Protocol` 匹配的 `_` 分支逐字节同行为）。

use std::borrow::Cow;
use std::fmt;

/// wire 协议标识（wire 名字符串的强类型包装）。
#[derive(Debug, Clone, PartialEq, Eq, Hash)]
pub struct WireProtocol(Cow<'static, str>);

impl WireProtocol {
    pub const ANTHROPIC: WireProtocol = WireProtocol(Cow::Borrowed("anthropic"));
    pub const OPENAI: WireProtocol = WireProtocol(Cow::Borrowed("openai"));
    pub const OPENAI_RESPONSES: WireProtocol = WireProtocol(Cow::Borrowed("openai_responses"));
    pub const OPENAI_COMPLETIONS: WireProtocol = WireProtocol(Cow::Borrowed("openai_completions"));
    pub const GEMINI: WireProtocol = WireProtocol(Cow::Borrowed("gemini"));

    /// 从 wire 名构造；宿主侧转换层用 `Protocol::wire_str()` 的产出喂入。
    /// 词表外名字同样合法（保留原样，行为落 OpenAI 族兜底）。
    pub fn from_wire_str(s: &str) -> Self {
        WireProtocol(Cow::Owned(s.trim().to_string()))
    }

    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl fmt::Display for WireProtocol {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(&self.0)
    }
}

impl From<&'static str> for WireProtocol {
    fn from(s: &'static str) -> Self {
        WireProtocol(Cow::Borrowed(s))
    }
}
