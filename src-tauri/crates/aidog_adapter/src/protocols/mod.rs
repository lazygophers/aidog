//! 协议转换器模块（issue 261：实现迁入 `aidog_protocol` SDK，此处为路径兼容再导出）。
//!
//! `aidog_adapter::protocols::<模块>::<项>` 路径保持不变（aidog_core 与既有调用方零改动）；
//! SDK 侧路径 `aidog_protocol::protocols::*` 为实现真值源。mock 平台协议留宿主
//! （模型测试 / 代理假上游专用，见 `mock/`）。

pub mod anthropic {
    pub use aidog_protocol::protocols::anthropic::*;
}
pub mod gemini {
    pub use aidog_protocol::protocols::gemini::*;
}
pub mod openai {
    pub use aidog_protocol::protocols::openai::*;
}
pub mod openai_completions {
    pub use aidog_protocol::protocols::openai_completions::*;
}
pub mod openai_responses {
    pub use aidog_protocol::protocols::openai_responses::*;
}

pub mod mock;

pub use aidog_protocol::protocols::strip_unsigned_thinking_blocks;
