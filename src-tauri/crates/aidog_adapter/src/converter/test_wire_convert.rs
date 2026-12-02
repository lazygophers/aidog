//! 宿主转换层测试（issue 261）：`Protocol` ↔ SDK `WireProtocol` 双向转换，
//! 含词表外值行为断言。全部本地构造，无真实外呼。

use aidog_db::models::Protocol;
use aidog_protocol::WireProtocol;

use super::{protocol_from_wire, to_wire};

#[test]
fn wire_roundtrip_for_wire_and_platform_variants() {
    // wire 协议（endpoint 可用）与平台变体都要能双向走（wire_str 同源，词表不漂移）
    let cases = [
        Protocol::Anthropic,
        Protocol::OpenAI,
        Protocol::OpenAIResponses,
        Protocol::OpenAICompletions,
        Protocol::Gemini,
        Protocol::TypeSafe,
        Protocol::GlmCoding,
        Protocol::KimiCoding,
        Protocol::Devin,
        Protocol::Unknown,
    ];
    for p in cases {
        let w = to_wire(&p);
        assert_eq!(protocol_from_wire(&w), p, "roundtrip failed for {w}");
    }
}

#[test]
fn to_wire_uses_serde_rename_vocabulary() {
    assert_eq!(to_wire(&Protocol::Anthropic).as_str(), "anthropic");
    assert_eq!(to_wire(&Protocol::OpenAIResponses).as_str(), "openai_responses");
    assert_eq!(to_wire(&Protocol::GlmCoding).as_str(), "glm_coding");
}

#[test]
fn out_of_vocabulary_wire_name_maps_to_unknown() {
    // 词表外 wire 名：SDK 侧合法保留（OpenAI 族兜底），宿主侧映射 Protocol::Unknown
    let w = WireProtocol::from_wire_str("no_such_wire_protocol");
    assert_eq!(protocol_from_wire(&w), Protocol::Unknown);
}

#[test]
fn sdk_wire_name_without_host_enum_variant() {
    // SDK 任意 wire 名都能被宿主层消化（Unknown 回落），不 panic
    let w = WireProtocol::from_wire_str("  future_wire  ");
    assert_eq!(w.as_str(), "future_wire");
    assert_eq!(protocol_from_wire(&w), Protocol::Unknown);
}
