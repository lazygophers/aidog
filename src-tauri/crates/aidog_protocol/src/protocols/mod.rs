//! 协议实现模块（issue 261 自 aidog_adapter 迁入）。
//!
//! 各模块的 to_*（归一 → 出站）与 from_*（客户端 → 归一，#262 复用）双向映射
//! 随实现文件整体迁入；mock 平台协议留宿主（模型测试 / 假上游专用）。

pub mod anthropic;
pub mod gemini;
pub mod openai;
pub mod openai_completions;
pub mod openai_responses;

pub use anthropic::strip_unsigned_thinking_blocks;
