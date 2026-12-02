//! aidog_protocol：标准协议工具 SDK（issue 261）。
//!
//! 纯 Rust 函数库，覆盖标准协议的归一 → 出站方向：请求构造
//! ([`converter::convert_request`])、响应与流式帧解析 ([`converter::convert_response`]
//! / [`converter::parse_sse`])、错误体分类 ([`error::classify_upstream_error`])、
//! 非流式 usage 抽取 ([`usage::extract_usage`])。
//!
//! 依赖隔离：不依赖 aidog_db / aidog_adapter / reqwest / tokio，可编译 wasm32；
//! wire 协议以 [`wire::WireProtocol`]（wire 名字符串）标识，词表与宿主
//! `aidog_db::models::Protocol::wire_str` 一致，宿主侧双向转换层（`Protocol` ↔
//! `WireProtocol`）放宿主 crate。客户端 → 归一方向（入站请求解析）属 issue #262。
//!
//! 客户端 SSE 渲染（`converter::to_client_sse` 等）与协议实现模块（`protocols::*`
//! 的 to_* / from_* 双向映射）随实现文件整体迁入：均为纯 serde/serde_json 代码，
//! wasm 安全，#262 的入站解析将直接复用这里的 `from_*`。

pub mod converter;
pub mod error;
pub mod protocols;
pub mod reasoning_tags;
pub mod thinking;
pub mod types;
pub mod usage;
pub mod wire;

pub use error::{classify_upstream_error, is_censorship_blocked, UpstreamErrorClass};
pub use usage::extract_usage;
pub use wire::WireProtocol;
