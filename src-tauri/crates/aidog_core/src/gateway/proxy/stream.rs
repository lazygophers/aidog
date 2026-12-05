use super::*;

/// 聚合 SSE body 的上限（字节）。OOM 止血：512MB → 16MB（N 并发 × 上限 = 物理内存预算）。
/// 超限截断 + 标记，禁 panic / OOM。完整上游响应正文落库不依赖此上限（DB schema 列仍在）。
/// 同时也是 push 点（累积期）的上界：`StreamAggregator::push_upstream`/`push_client` 一旦累计
/// 达此值即停止继续 push（O(1) 原子计数器判断，禁每 chunk 全量扫 vec —— 红线 1），
/// 使流式累积期本身有界，而非仅在 flush 时事后截断。
const STREAM_BODY_MAX_BYTES: usize = 16 * 1024 * 1024;

/// SSE 单行重组缓冲 / UTF-8 字节重组 pending 的上界（字节）。**唯一真值源** —— 独立 task
/// `sse-chunk-line-reassembly` 的内容侧行重组缓冲引用此口径，禁另立一份常量。
/// 正常 SSE `data:` 行远小于此值（几十字节到几 KB）；remainder 持续无换行增长到 1MB 视为
/// 异常/恶意上游（永不发完整行），行为：**丢弃整段 remainder**（不截断保留半截，半截 JSON
/// 也解析不出 usage，保留无意义）并 warn，下条数据从空 buf 重新开始拼接——仅影响 usage 提取，
/// 不影响 relay 给客户端的原始字节。
const SSE_LINE_BUF_MAX_BYTES: usize = 1024 * 1024;

/// 非流式响应 body 落库上限（对齐 STREAM_BODY_MAX_BYTES）。仅落库 String 经此截断 + 标记；
/// 转发客户端的原文不受影响（与流式「转发全量、聚合上限」语义对称）。
pub(crate) const NONSTREAM_BODY_MAX_BYTES: usize = 16 * 1024 * 1024;

/// 非流式 body cap：超 NONSTREAM_BODY_MAX_BYTES 截断并追加 truncation 标记（同 join_stream_body idiom）。
/// ponytail: 与 join_stream_body 同 ceiling 16MB，落库侧用，转发原文照旧全量。
pub(crate) fn cap_nonstream_body(bytes: &[u8]) -> String {
    if bytes.len() > NONSTREAM_BODY_MAX_BYTES {
        let mut s = String::from_utf8_lossy(&bytes[..NONSTREAM_BODY_MAX_BYTES]).into_owned();
        s.push_str("\n[truncated: non-stream body exceeded size limit]");
        s
    } else {
        String::from_utf8_lossy(bytes).into_owned()
    }
}

/// 把聚合的 SSE chunk（Vec<Bytes>）拼接为字符串，超上限则截断并加标记。
/// 旁路累积零阻塞转发，此处一次性拼接（仅 flush 时调用，非 chunk 热路径）。
/// ponytail: 不预分配大 Vec —— 截断分支按需 grow（避免每次 flush 预占 16MB），非截断分支
/// total 已是实际字节和（≤16MB）可用 with_capacity。
fn join_stream_body(chunks: &[Bytes]) -> String {
    let total: usize = chunks.iter().map(|c| c.len()).sum();
    if total > STREAM_BODY_MAX_BYTES {
        let mut buf: Vec<u8> = Vec::new();
        for c in chunks {
            if buf.len() >= STREAM_BODY_MAX_BYTES {
                break;
            }
            let remaining = STREAM_BODY_MAX_BYTES - buf.len();
            let take = remaining.min(c.len());
            buf.extend_from_slice(&c[..take]);
        }
        let mut s = String::from_utf8_lossy(&buf).into_owned();
        s.push_str("\n[truncated: stream body exceeded size limit]");
        s
    } else {
        let mut buf: Vec<u8> = Vec::with_capacity(total);
        for c in chunks {
            buf.extend_from_slice(c);
        }
        String::from_utf8_lossy(&buf).into_owned()
    }
}

/// 跨网络 chunk 的 UTF-8 字节重组器：网络 chunk 边界可能切断一个多字节字符，逐 chunk 独立
/// `from_utf8_lossy` 会把被切断的半个字符替换为 U+FFFD（finish.rs:279 历史缺陷，红线 2）。
/// 本重组器把上一 chunk 末尾不完整的字节序列留到下一次 `feed` 再拼接解码一次，
/// 只影响 finish 路径的解析/累积文本，不碰 passthrough 分支原样 relay 的 chunk 字节。
/// 真正非法字节（并非跨边界切断，而是本身损坏）仍走 lossy 兜底——损坏不升级为断流（不用 `from_utf8` 报错式）。
pub(crate) struct Utf8ChunkReassembler {
    pending: Vec<u8>,
}

impl Utf8ChunkReassembler {
    pub(crate) fn new() -> Self {
        Self {
            pending: Vec::new(),
        }
    }

    /// 喂入一个网络 chunk，返回本次可解码出的文本（已按需拼接上次残留字节）。
    pub(crate) fn feed(&mut self, chunk: &[u8]) -> String {
        // 无残留字节的常态路径：直接借 chunk 尝试整体解码，避免每 chunk 都拷贝一次
        // （转发热路径最小 diff，符合 memory `high-freq-path-min-diff`）。
        if self.pending.is_empty() {
            match std::str::from_utf8(chunk) {
                Ok(s) => return s.to_string(),
                Err(e) if e.error_len().is_none() => {
                    // 尾部是不完整多字节序列（被 chunk 边界切断）：留到下次 feed 拼接。
                    let valid_up_to = e.valid_up_to();
                    self.pending.extend_from_slice(&chunk[valid_up_to..]);
                    return String::from_utf8_lossy(&chunk[..valid_up_to]).into_owned();
                }
                Err(_) => return String::from_utf8_lossy(chunk).into_owned(),
            }
        }

        self.pending.extend_from_slice(chunk);
        // 防御性上界（同 SSE_LINE_BUF_MAX_BYTES 口径）：正常增量 pending 至多 3 字节（一个被
        // 切断的多字节字符尾部，UTF-8 规范上限）；此分支理论不可达，仅防未来重构回归或恶意
        // 上游异常输入导致 pending 无界增长——命中即当作损坏数据 lossy 兜底并清空，不再等待。
        if self.pending.len() > SSE_LINE_BUF_MAX_BYTES {
            let out = String::from_utf8_lossy(&self.pending).into_owned();
            self.pending.clear();
            return out;
        }
        match std::str::from_utf8(&self.pending) {
            Ok(s) => {
                let out = s.to_string();
                self.pending.clear();
                out
            }
            Err(e) if e.error_len().is_none() => {
                let valid_up_to = e.valid_up_to();
                let out = String::from_utf8_lossy(&self.pending[..valid_up_to]).into_owned();
                self.pending.drain(..valid_up_to);
                out
            }
            Err(_) => {
                // 非跨边界的真正非法字节：lossy 兜底，不阻断转发。
                let out = String::from_utf8_lossy(&self.pending).into_owned();
                self.pending.clear();
                out
            }
        }
    }
}

/// A complete SSE event. Termination markers remain ordinary data for the host to handle.
#[allow(dead_code)]
#[derive(Debug, PartialEq, Eq)]
pub(crate) struct SseEvent {
    pub(crate) event: Option<String>,
    pub(crate) data: String,
}

/// Incremental byte-level framing for plugin events. EOF discards an incomplete event.
#[allow(dead_code)]
#[derive(Default)]
pub(crate) struct SseEventFramer {
    frame: Vec<u8>,
    line_start: usize,
    after_cr: bool,
    failed: bool,
    plugin_sent_stop: bool,
    plugin_done: bool,
}

impl SseEventFramer {
    /// Delivers complete events synchronously; an oversized frame permanently fails the framer.
    pub(crate) fn feed(
        &mut self,
        chunk: &[u8],
        mut emit: impl FnMut(SseEvent),
    ) -> Result<(), &'static str> {
        if self.failed {
            return Err("SSE event exceeds size limit");
        }
        for &byte in chunk {
            if self.after_cr {
                self.after_cr = false;
                if byte == b'\n' {
                    continue;
                }
            }
            if byte == b'\r' || byte == b'\n' {
                self.after_cr = byte == b'\r';
                if self.line_start == self.frame.len() {
                    self.dispatch(&mut emit);
                    self.frame.clear();
                    self.line_start = 0;
                    continue;
                }
            }
            if self.frame.len() == SSE_LINE_BUF_MAX_BYTES {
                self.frame.clear();
                self.failed = true;
                return Err("SSE event exceeds size limit");
            }
            self.frame.push(if byte == b'\r' { b'\n' } else { byte });
            if byte == b'\r' || byte == b'\n' {
                self.line_start = self.frame.len();
            }
        }
        Ok(())
    }

    /// Pass complete event/data pairs to parse_sse; its result is an array of ChatStreamEvent values.
    pub(crate) fn convert_plugin_events(
        &mut self,
        chunk: &[u8],
        mut parse: impl FnMut(&serde_json::Value) -> Result<serde_json::Value, String>,
    ) -> Result<Vec<adapter::ChatStreamEvent>, String> {
        use adapter::ChatStreamEvent;
        if self.plugin_done {
            // Stop / [DONE] 已发布：继续喂 framer 以检出残帧（has_incomplete_frame 供
            // 终态 502 判定），事件与解析结果全部丢弃（Stop 之后的输出不可达）。
            let _ = self.feed(chunk, |_| {});
            return Ok(Vec::new());
        }
        let mut events = Vec::new();
        let mut error = None;
        let mut sent_stop = self.plugin_sent_stop;
        let mut done = false;
        self.feed(chunk, |frame| {
            if done || error.is_some() {
                return;
            }
            if frame.data.trim() == "[DONE]" {
                if !sent_stop {
                    events.push(ChatStreamEvent::Stop { finish_reason: None });
                    sent_stop = true;
                }
                done = true;
                return;
            }
            let input = serde_json::json!({"event": frame.event, "data": frame.data});
            let parsed = parse(&input).and_then(|value| {
                serde_json::from_value::<Vec<ChatStreamEvent>>(value).map_err(|error| error.to_string())
            });
            match parsed {
                Ok(parsed) => {
                    for event in parsed {
                        if matches!(event, ChatStreamEvent::Stop { .. }) {
                            if sent_stop {
                                continue;
                            }
                            sent_stop = true;
                        }
                        events.push(event);
                    }
                }
                Err(err) => error = Some(err),
            }
        }).map_err(str::to_owned)?;
        self.plugin_sent_stop = sent_stop;
        self.plugin_done = done;
        match error {
            Some(err) => Err(err),
            None => Ok(events),
        }
    }

    pub(crate) fn has_incomplete_frame(&self) -> bool {
        // 残帧判定与 plugin_done 无关：Stop 发布后上游断在半帧同样算截断。
        !self.frame.is_empty()
    }

    fn dispatch(&self, emit: &mut impl FnMut(SseEvent)) {
        let text = String::from_utf8_lossy(&self.frame);
        let mut event = None;
        let mut data = String::new();
        let mut has_data = false;
        for line in text.lines() {
            let (field, value) = line.split_once(':').unwrap_or((line, ""));
            let value = value.strip_prefix(' ').unwrap_or(value);
            match field {
                "event" => event = Some(value.to_owned()),
                "data" => {
                    if has_data {
                        data.push('\n');
                    }
                    data.push_str(value);
                    has_data = true;
                }
                _ => {}
            }
        }
        if has_data {
            emit(SseEvent { event, data });
        }
    }
}

/// 内容路径的跨 chunk SSE 行重组器（task `sse-chunk-line-reassembly`）。`parse_upstream_sse`
/// 按 `data:` 分帧、对单个 chunk 无状态：一条 SSE 行若被网络 chunk 边界切成两半，前半无结束
/// 换行、后半无 `data:` 前缀，两边都不构成合法帧，**整行被双双静默丢弃**——同一循环里
/// `StreamAggregator::feed_sse_usage` 的 `sse_line_buf` 早已用「尾行缓冲」修过这个问题（见其
/// 文档注释），本结构把同一 idiom 接给内容路径，而非另起炉灶（design.md 否决表）。
/// 完整行立即返回供本 chunk 内下发，不攒批——攒批会让首 token 时延随缓冲深度退化。
/// 上界复用 `SSE_LINE_BUF_MAX_BYTES`（唯一真值源，与 `feed_sse_usage` remainder 同口径）：
/// 持续无换行增长到上限视为异常/恶意上游，丢弃整段残留并 warn（不静默丢——静默丢正是本 bug
/// 长期难被发现的根因，design.md 现状节）。
pub(crate) struct SseLineReassembler {
    buf: String,
}

impl SseLineReassembler {
    pub(crate) fn new() -> Self {
        Self { buf: String::new() }
    }

    /// 喂入一个 chunk 已重组好字节层的文本，返回本次可立即下发解析的完整行文本
    /// （直接可喂 `adapter::parse_upstream_sse`）；不完整的尾行留在内部 buf 里等下次 feed 拼接。
    pub(crate) fn feed(&mut self, text: &str) -> String {
        self.buf.push_str(text);
        let split_pos = if self.buf.ends_with('\n') {
            self.buf.len()
        } else {
            self.buf.rfind('\n').map(|p| p + 1).unwrap_or(0)
        };
        let remainder = self.buf.split_off(split_pos);
        let ready = std::mem::replace(&mut self.buf, remainder);
        if self.buf.len() > SSE_LINE_BUF_MAX_BYTES {
            tracing::warn!(
                len = self.buf.len(),
                "sse content line buf remainder exceeded cap, dropping (malformed/oversized SSE line)"
            );
            self.buf.clear();
        }
        ready
    }

    /// EOF terminates the final SSE data line even when the upstream omitted its trailing newline.
    pub(crate) fn finish(&mut self) -> String {
        std::mem::take(&mut self.buf)
    }
}

impl Drop for SseLineReassembler {
    /// 流末（上游断流 / 客户端断连）时 buf 仍有半行残留：半行本就不是合法帧，解析它只会
    /// 失败。选择「记 warn 再丢」而非静默丢弃——静默丢正是这个 bug 长期难被发现的根因
    /// （design.md）。不 panic：流中途结束是正常时序，不是程序错误。
    fn drop(&mut self) {
        if !self.buf.is_empty() {
            tracing::warn!(
                len = self.buf.len(),
                "SSE stream ended with incomplete trailing line in content path, discarding (not a valid frame)"
            );
        }
    }
}

/// 流式日志聚合状态：旁路累积 token + 上游响应原文 + 转换后下发客户端的 SSE。
/// 闭包内对其加锁是同步短临界区（push），**禁持锁跨 await**。
pub(crate) struct StreamAggregator {
    pub(crate) upstream_body: std::sync::Mutex<Vec<Bytes>>,
    pub(crate) client_body: std::sync::Mutex<Vec<Bytes>>,
    // push 点累积字节计数（红线 1：O(1) 原子读判断是否已达 STREAM_BODY_MAX_BYTES，
    // 达上限后 push_upstream/push_client 跳过 push，禁每 chunk 扫 vec 求 len）。
    upstream_body_bytes: std::sync::atomic::AtomicUsize,
    client_body_bytes: std::sync::atomic::AtomicUsize,
    tokens_in: std::sync::atomic::AtomicI32,
    tokens_out: std::sync::atomic::AtomicI32,
    tokens_cache: std::sync::atomic::AtomicI32,
    // 缓存写入 token（Anthropic cache_creation_input_tokens）：独立于读侧——写入价
    // 1.25×/2× input 价，并入读侧会按读价少计（2026-09-28 cache-write 记账）。
    tokens_cache_write: std::sync::atomic::AtomicI32,
    // 缓存写入 1h TTL token（Anthropic cache_creation.ephemeral_1h_input_tokens，spec B3）：
    // 独立于 5m 桶——1h 写入价 2× input 价，与 5m 的 1.25× 分开计。
    tokens_cache_write_1h: std::sync::atomic::AtomicI32,
    // 按次工具计数桶（spec-按次计费 B2）：anthropic `usage.server_tool_use` 的
    // web_search / web_fetch 请求次数。计数在流内单调不减，fetch_max 取最大即终值
    // （与 token 桶同 idiom）。未知子字段不设桶（未声明工具不计费，B2 容错）。
    tool_search: std::sync::atomic::AtomicI32,
    tool_fetch: std::sync::atomic::AtomicI32,
    // SSE 行重组缓冲：网络 chunk 边界与 SSE event 边界不对齐，单个 `data:` 行可能被
    // 切到两个 reqwest chunk。逐 chunk `.lines()` 解析会把尾部不完整行喂给 serde 解析失败
    // 静默丢弃 usage（尤其 anthropic 尾部 message_delta 携带最终 input/output_tokens 时）。
    // 此缓冲保留每个 chunk 末尾未以换行结束的残行，拼到下个 chunk 头部，保证 usage 解析始终见完整行。
    sse_line_buf: std::sync::Mutex<String>,
    // 上游自报模型名（首见即定格）：流式无单一响应 JSON，模型散布在各 data: 帧里
    // （anthropic message_start.message.model / openai 每 chunk 的 model / responses 的
    // response.model）。usage 提取处（feed_sse_usage）顺带观察，flush 回写时取代路由目标模型
    // 落 proxy_log.actual_model（统计口径，2026-09-21）。首见优先：流中途换名（异常）不覆盖。
    served_model: std::sync::Mutex<Option<String>>,
    // ── 流终态判定位：relay 闭包 / 哨兵写，StreamLogGuard::flush 读（agg 是二者唯一共享 Arc）。──
    // upstream_err：上游 chunk 返 Err（连接被掐 / 解码失败）——上游截断。
    // exhausted：上游流自然耗尽（Stream 返 None）——即便无 [DONE]/message_stop 终止符也算正常收尾
    //   （Gemini streamGenerateContent 就不发终止符，不能一律判客户端断连）。
    // 二者皆假 + guard 被 Drop = 流未读完就没人要了 = 客户端断连。
    upstream_err: std::sync::atomic::AtomicBool,
    exhausted: std::sync::atomic::AtomicBool,
    plugin_stop_published: std::sync::atomic::AtomicBool,
    plugin_incomplete: std::sync::atomic::AtomicBool,
    // filtered_empty：disable_thinking 过滤后无内容（thinking-only 上游）——终态 502 而非 200。
    filtered_empty: std::sync::atomic::AtomicBool,
    // issue #176 流式响应侧丢弃留痕：relay 闭包写入 drop:resp: token，flush_with 取出
    // 追加进 proxy_log.field_trace（请求侧 token 由 forward.rs 预写，此处只追加响应侧）。
    response_drops: std::sync::Mutex<Vec<String>>,
}

impl StreamAggregator {
    pub(crate) fn new() -> Self {
        Self {
            upstream_body: std::sync::Mutex::new(Vec::new()),
            client_body: std::sync::Mutex::new(Vec::new()),
            upstream_body_bytes: std::sync::atomic::AtomicUsize::new(0),
            client_body_bytes: std::sync::atomic::AtomicUsize::new(0),
            tokens_in: std::sync::atomic::AtomicI32::new(0),
            tokens_out: std::sync::atomic::AtomicI32::new(0),
            tokens_cache: std::sync::atomic::AtomicI32::new(0),
            tokens_cache_write: std::sync::atomic::AtomicI32::new(0),
            tokens_cache_write_1h: std::sync::atomic::AtomicI32::new(0),
            tool_search: std::sync::atomic::AtomicI32::new(0),
            tool_fetch: std::sync::atomic::AtomicI32::new(0),
            sse_line_buf: std::sync::Mutex::new(String::new()),
            served_model: std::sync::Mutex::new(None),
            upstream_err: std::sync::atomic::AtomicBool::new(false),
            exhausted: std::sync::atomic::AtomicBool::new(false),
            plugin_stop_published: std::sync::atomic::AtomicBool::new(false),
            plugin_incomplete: std::sync::atomic::AtomicBool::new(false),
            filtered_empty: std::sync::atomic::AtomicBool::new(false),
            response_drops: std::sync::Mutex::new(Vec::new()),
        }
    }

    /// issue #176：记录流式响应侧被丢弃的原生服务端事件 token（幂等追加，flush 一次性取走）。
    pub(crate) fn note_response_drops(&self, tokens: &[String]) {
        if tokens.is_empty() {
            return;
        }
        if let Ok(mut v) = self.response_drops.lock() {
            v.extend(tokens.iter().cloned());
        }
    }

    /// 取走累积的响应侧丢弃 token（消费即清空）。
    pub(crate) fn take_response_drops(&self) -> Vec<String> {
        self.response_drops
            .lock()
            .map(|mut v| std::mem::take(&mut *v))
            .unwrap_or_default()
    }

    /// 上游 chunk 报错 → 标记上游截断（relay 闭包 Err 分支唯一调用点）。
    pub(crate) fn mark_upstream_err(&self) {
        self.upstream_err
            .store(true, std::sync::atomic::Ordering::Relaxed);
    }

    /// 上游流自然耗尽 → 标记正常收尾（chain 哨兵唯一调用点）。
    pub(crate) fn mark_exhausted(&self) {
        self.exhausted
            .store(true, std::sync::atomic::Ordering::Relaxed);
    }

    pub(crate) fn set_plugin_incomplete(&self, incomplete: bool) {
        self.plugin_incomplete.store(incomplete, std::sync::atomic::Ordering::Relaxed);
    }

    /// 插件完整终止帧已发布 Stop → 客户端读到 Stop 后关闭不再按取消记（finish.rs 事件循环调用）。
    pub(crate) fn mark_plugin_stop_published(&self) {
        self.plugin_stop_published
            .store(true, std::sync::atomic::Ordering::Relaxed);
    }

    /// disable_thinking 过滤后无内容 → 日志终态从 200 改记 502（finish.rs 两分支调用）。
    pub(crate) fn mark_filtered_empty(&self) {
        self.filtered_empty
            .store(true, std::sync::atomic::Ordering::Relaxed);
    }

    /// 无终止符时的终态状态码：上游报错 / 过滤后无内容 502 / 自然耗尽 200 / 都不是则客户端断连 499。
    /// 插件路径例外：完整终止帧已发布 Stop 后，客户端读到 Stop 关闭不算取消（成功 200）；
    /// 上游截断（upstream_err 优先于发布位）仍按 502；发布前客户端断开仍按 499。
    fn end_status_code(&self) -> i32 {
        use std::sync::atomic::Ordering::Relaxed;
        if self.upstream_err.load(Relaxed)
            || self.filtered_empty.load(Relaxed)
            || (self.plugin_stop_published.load(Relaxed) && self.plugin_incomplete.load(Relaxed))
        {
            502
        } else if self.exhausted.load(Relaxed) || self.plugin_stop_published.load(Relaxed) {
            200
        } else {
            499
        }
    }

    /// 有界 push 内部实现：O(1) 原子读判断是否已达上限，未达才加锁 push + 累加计数
    /// （红线 1：禁每 chunk 全量扫 vec 求 len）。达上限后静默跳过，vec 不再增长
    /// ——累积期本身有界，而非仅 flush 时事后截断（对照 cap_nonstream_body 语义对称）。
    fn push_capped(
        mutex: &std::sync::Mutex<Vec<Bytes>>,
        counter: &std::sync::atomic::AtomicUsize,
        chunk: &Bytes,
    ) {
        use std::sync::atomic::Ordering::Relaxed;
        if counter.load(Relaxed) >= STREAM_BODY_MAX_BYTES {
            return;
        }
        if let Ok(mut v) = mutex.lock() {
            v.push(chunk.clone());
        }
        counter.fetch_add(chunk.len(), Relaxed);
    }

    /// 四个 push 点之二：上游响应原文旁路累积（finish.rs/passthrough.rs 共用）。
    pub(crate) fn push_upstream(&self, chunk: &Bytes) {
        Self::push_capped(&self.upstream_body, &self.upstream_body_bytes, chunk);
    }

    /// 四个 push 点之二：下发客户端的 SSE 旁路累积（finish.rs/passthrough.rs 共用）。
    pub(crate) fn push_client(&self, chunk: &Bytes) {
        Self::push_capped(&self.client_body, &self.client_body_bytes, chunk);
    }

    /// 从一个网络 chunk 的文本累计 SSE usage，跨 chunk 边界重组 `data:` 行。
    /// 仅用于 usage 提取，不影响向客户端 relay 的原始字节。
    /// 缓冲未以换行结束的尾部残行，拼到后续 chunk；遇 `[DONE]`/解析失败的行静默跳过。
    pub(crate) fn feed_sse_usage(&self, text: &str) {
        let mut buf = match self.sse_line_buf.lock() {
            Ok(b) => b,
            Err(_) => return,
        };
        buf.push_str(text);
        // ponytail: 末尾若无换行 → 残行留到下次。按最后换行位置 split_off 切分：
        // 前段（已完整行）用 lines() 借用迭代（&str，零分配）；后段（残行）保留为 String 写回 buf。
        // 比 split('\n').map(to_string).collect::<Vec<String>>() 少 N 次 String 分配 / chunk。
        // 无换行（split_pos=0）→ 整段作 remainder，不迭代；末尾换行（split_pos=len）→ 全段迭代。
        let split_pos = if buf.ends_with('\n') {
            buf.len()
        } else {
            buf.rfind('\n').map(|p| p + 1).unwrap_or(0)
        };
        let remainder = buf.split_off(split_pos);
        // O8 保守预筛：usage 提取只读顶层 / `message` 下的 "usage" 键；model 观察只读
        // "model" / "response.model" / "message.model" / "modelVersion"（adapter::response_model
        // 的全部键位，均含 "model" 子串）。行内两个子串都不含（或 model 已定格且无 usage）
        // 时解析必无所获，跳过 serde——长流的绝大多数是 content 增量行。
        // 保守性：子串不带引号，"usage"/"model" 出现在字符串**值**里只会多解析不会漏解析；
        // contains 在跨 chunk 行重组完成后对完整行做，usage 键被网络 chunk 切开也不受影响。
        let want_model = self
            .served_model
            .lock()
            .map(|s| s.is_none())
            .unwrap_or(false);
        for line in buf.lines() {
            let line = line.trim();
            if let Some(data) = line.strip_prefix("data: ") {
                let data = data.trim();
                if data == "[DONE]" {
                    continue;
                }
                if !data.contains("usage") && (!want_model || !data.contains("model")) {
                    continue;
                }
                if let Ok(json) = serde_json::from_str::<Value>(data) {
                    self.record_upstream_sse_data(&json);
                }
            }
        }
        // remainder 上界（SSE_LINE_BUF_MAX_BYTES 唯一真值源，见常量注释）：持续无换行增长到
        // 上限视为异常/恶意上游，丢弃整段 remainder 而非无界累积——半截数据本就解析不出 usage。
        if remainder.len() > SSE_LINE_BUF_MAX_BYTES {
            tracing::warn!(
                len = remainder.len(),
                "sse_line_buf remainder exceeded cap, dropping (malformed/oversized SSE line)"
            );
            *buf = String::new();
        } else {
            *buf = remainder;
        }
    }

    pub(crate) fn record_upstream_sse_data(&self, json: &Value) {
        accumulate_sse_usage(
            json,
            &self.tokens_in,
            &self.tokens_out,
            &self.tokens_cache,
            &self.tokens_cache_write,
            &self.tokens_cache_write_1h,
            &self.tool_search,
            &self.tool_fetch,
        );
        self.observe_served_model(json);
    }

    /// 响应头声明的平台实际模型优先于 SSE 帧模型。
    pub(crate) fn set_served_model(&self, model: String) {
        if let Ok(mut slot) = self.served_model.lock()
            && slot.is_none()
        {
            *slot = Some(model);
        }
    }

    /// 从 SSE 帧记录上游自报模型名（首见定格）。见字段注释。
    fn observe_served_model(&self, json: &Value) {
        if let Ok(mut slot) = self.served_model.lock()
            && slot.is_none()
            && let Some(model) = adapter::response_model(json)
        {
            *slot = Some(model);
        }
    }

    /// 观察但不消费 served_model（take_served_model 的只读版）：透传分支用来判断
    /// 上游自报模型与客户端请求模型是否一致——一致则 model 改写可整体跳过。
    pub(crate) fn peek_served_model(&self) -> Option<String> {
        self.served_model.lock().ok().and_then(|s| s.clone())
    }

    /// 转换分支单遍解析（perf-followup 票 10 / spec O8 收尾）：完整行文本一次
    /// serde 解析同时产出事件 + usage 累计 + model 观察，替代
    /// `feed_sse_usage` + `adapter::parse_upstream_sse` 对同一批行的两次解析。
    /// 分帧规则与 parse_upstream_sse 逐字对齐（`data: ` 前缀 + [DONE] 哨兵 +
    /// 解析失败静默跳过）；usage 侧保留 O8 子串预筛（解析免费得 Value 后，
    /// contains("usage") 仍比整树遍历便宜）。
    /// 输入必须是完整行文本（`SseLineReassembler::feed` 的输出）：本函数不自带
    /// 行缓冲，被 chunk 切断的残行由调用方的 reassembler 持有，语义与原两遍版一致。
    pub(crate) fn parse_sse_events_and_usage(
        &self,
        text: &str,
        // issue 68：流式事件解析经平台适配器分派（默认实现 = converter::parse_sse 同一实现）。
        pa: &'static dyn aidog_adapter::platform::PlatformAdapter,
        wire_protocol: &aidog_db::models::Protocol,
    ) -> Vec<adapter::ChatStreamEvent> {
        let want_model = self
            .served_model
            .lock()
            .map(|s| s.is_none())
            .unwrap_or(false);
        let mut events = Vec::new();
        for line in text.lines() {
            let Some(data) = line.strip_prefix("data: ") else {
                continue;
            };
            let data = data.trim();
            if data == "[DONE]" {
                events.push(adapter::ChatStreamEvent::Stop {
                    finish_reason: Some("end_turn".to_string()),
                });
                continue;
            }
            let Ok(json) = serde_json::from_str::<Value>(data) else {
                continue;
            };
            if data.contains("usage") || want_model {
                accumulate_sse_usage(
                    &json,
                    &self.tokens_in,
                    &self.tokens_out,
                    &self.tokens_cache,
                    &self.tokens_cache_write,
                    &self.tokens_cache_write_1h,
                    &self.tool_search,
                    &self.tool_fetch,
                );
                self.observe_served_model(&json);
            }
            events.extend(pa.parse_sse_frame(&json, wire_protocol));
        }
        events
    }

    /// 取观察到的上游自报模型名（消费即取，flush 一次性回写）。
    fn take_served_model(&self) -> Option<String> {
        self.served_model.lock().ok().and_then(|mut s| s.take())
    }
}

/// 流式日志最终回写 guard：[DONE] 正常结束 或 客户端断连 Drop 时，
/// 用聚合的 token + body 回写日志（INSERT OR REPLACE 覆盖返回前的占位 upsert）。
/// flush 幂等（est_fired 守卫），[DONE] 与 Drop 只触发一次。
/// Drop 内不可 await → 用 tokio::spawn fire-and-forget 落库 + 后台预估。
pub(crate) struct StreamLogGuard {
    pub(crate) agg: Arc<StreamAggregator>,
    pub(crate) est_fired: Arc<std::sync::atomic::AtomicBool>,
    // 日志回写上下文
    pub(crate) log: ProxyLog,
    pub(crate) state: Arc<ProxyState>,
    pub(crate) settings: ProxyLogSettings,
    pub(crate) start: std::time::Instant,
    pub(crate) record_upstream_body: bool,
    pub(crate) record_client_body: bool,
    pub(crate) req_span: tracing::Span,
    // 后台预估上下文（None = 不做预估，如透传分支）
    pub(crate) est: Option<StreamEstCtx>,
    // 限频占位句柄：flush 时按实际 usage 修正 TPM 预占（None = 该平台未配限频）。
    pub(crate) rate: Option<Arc<crate::gateway::rate_limit::Access>>,
    // 缓存亲和信号键（票 magpie-08）：Some = 聊天主路径且 cache_affinity 开，flush 时记录信号。
    pub(crate) cache_key: Option<String>,
}

/// 流式 flush 时触发的后台预估上下文。
pub(crate) struct StreamEstCtx {
    pub(crate) platform_id: u64,
    pub(crate) platform_type: Protocol,
    pub(crate) base_url: String,
    pub(crate) api_key: String,
    pub(crate) model: String,
    pub(crate) extra: String,
    pub(crate) coding_plan: bool,
}

/// chunk 文本是否含 SSE 终止标记。插件路径可达的客户端协议终帧全形态：
/// OpenAI 系 `data: [DONE]` / Anthropic `message_stop` / Responses `response.completed`
/// （ResponsesSseState push(Stop) 即产出，flush 无缓冲）/ Gemini `finishReason` 终帧
/// （gemini_stop_frame，流式无 [DONE]）。flush_if_done、流式滑窗脱敏的尾窗冲刷与插件
/// 终态发布判定（finish.rs）共用同一判定，不得各写一份。
pub(crate) fn has_stream_terminator(text: &str) -> bool {
    for line in text.lines() {
        let line = line.trim();
        if let Some(data) = line.strip_prefix("data: ") {
            let data = data.trim();
            if data == "[DONE]" {
                return true;
            }
            // Anthropic message_stop / Responses response.completed 以 data 行携带 type 字段出现
            if data.contains("\"type\":\"message_stop\"")
                || data.contains("\"type\": \"message_stop\"")
                || data.contains("\"type\":\"response.completed\"")
                || data.contains("\"type\": \"response.completed\"")
            {
                return true;
            }
            // Gemini 终帧：candidates[0].finishReason + usageMetadata 同帧收尾
            if data.contains("\"finishReason\"") {
                return true;
            }
        }
        // SSE event 行形式：`event: message_stop` / `event: response.completed`
        if let Some(ev) = line.strip_prefix("event: ")
            && matches!(ev.trim(), "message_stop" | "response.completed")
        {
            return true;
        }
    }
    false
}

impl StreamLogGuard {
    /// 若 chunk 文本含 SSE 终止标记则触发 flush（确定性回写，不依赖 Drop 兜底）。
    /// 覆盖两类协议终止符：
    ///   - OpenAI / 兼容：`data: [DONE]`
    ///   - Anthropic：`event: message_stop`（含 `data: {"type":"message_stop"}`）—— 原生
    ///     Anthropic 流**不发 `[DONE]`**，仅以 message_stop 收尾。漏检此标记会使 anthropic→anthropic
    ///     透传流仅靠 Drop 兜底回写；Drop 内 `tokio::spawn` 在连接 abort 时序下偶发丢写，
    ///     导致 response_body 永久停在 `[stream]` 占位（见修复）。
    ///
    /// 正常结束走此路径回写（token 已累加完整）；仍未命中（如上游中途断裂无终止符）由 Drop 兜底。
    pub(crate) fn flush_if_done(&self, text: &str) {
        if has_stream_terminator(text) {
            // disable_thinking 过滤后无内容（thinking-only 上游）：终止符虽在，客户端收到的是
            // error 帧而非完整消息 → 终态走 end_status_code（502），不记 200 成功。
            let filtered_empty = self
                .agg
                .filtered_empty
                .load(std::sync::atomic::Ordering::Relaxed);
            let status = if filtered_empty {
                self.agg.end_status_code()
            } else {
                200
            };
            self.flush_with(status);
        }
    }

    /// 无终止符路径（Drop 兜底）：按 agg 终态位定状态码后回写。
    pub(crate) fn flush(&self) {
        self.flush_with(self.agg.end_status_code());
    }

    /// 用聚合结果回写日志 + 触发后台预估。幂等：仅首次调用生效。
    /// `status_code`：命中终止符恒 200；Drop 兜底由 `end_status_code()` 判 200/499/502。
    fn flush_with(&self, status_code: i32) {
        use std::sync::atomic::Ordering::Relaxed;
        if self.est_fired.swap(true, Relaxed) {
            return;
        }
        let input_tokens = self.agg.tokens_in.load(Relaxed);
        let output_tokens = self.agg.tokens_out.load(Relaxed);
        let cache_tokens = self.agg.tokens_cache.load(Relaxed);
        let cache_write_tokens = self.agg.tokens_cache_write.load(Relaxed);
        let cache_write_1h_tokens = self.agg.tokens_cache_write_1h.load(Relaxed);
        // 票 16 B2：按次计数桶 → ProxyLog 内存字段（不落列），随 upsert 进 process_upsert 计价。
        let mut tool_call_counts: Vec<(String, i64)> = Vec::new();
        let search = self.agg.tool_search.load(Relaxed);
        if search > 0 {
            tool_call_counts.push(("web_search".to_string(), search as i64));
        }
        let fetch = self.agg.tool_fetch.load(Relaxed);
        if fetch > 0 {
            tool_call_counts.push(("web_fetch".to_string(), fetch as i64));
        }

        let mut final_log = self.log.clone();
        // issue #176：流式响应侧丢弃 token 追加进 field_trace（请求侧 token 已由 forward.rs 预写）
        super::outbound_shape::append_field_trace_tokens(
            &mut final_log.field_trace,
            &self.agg.take_response_drops(),
        );
        // 实际模型口径（统计按上游自报模型聚合，2026-09-21）：流式从 data: 帧首见模型名取
        // actual_model，上游全程未自报则回退客户端请求模型（log.model），不再用路由目标模型。
        final_log.actual_model = self
            .agg
            .take_served_model()
            .unwrap_or_else(|| final_log.model.clone());
        if let Some(r) = &self.rate {
            r.settle(input_tokens as i64 + output_tokens as i64);
        }
        final_log.input_tokens = input_tokens;
        final_log.output_tokens = output_tokens;
        final_log.cache_tokens = cache_tokens;
        final_log.cache_write_tokens = cache_write_tokens;
        final_log.cache_write_1h_tokens = cache_write_1h_tokens;
        final_log.tool_call_counts = tool_call_counts;
        final_log.status_code = status_code;
        final_log.done = true;
        final_log.duration_ms = self.start.elapsed().as_millis() as i32;
        // 缓存亲和（票 magpie-08）：聊天主路径流式 flush 时记录缓存信号。
        if let Some(key) = &self.cache_key {
            self.state.scheduler.cache_signals.record(
                key,
                cache_tokens > 0 || cache_write_tokens > 0 || cache_write_1h_tokens > 0,
                aidog_db::now(),
            );
        }
        // 聚合真实 SSE 内容写入 body（受 record 开关控制；upsert_log 仍按 settings 二次过滤）。
        // 票 06：终态判定由 done=true 承担（上方已置位），body 只承载真实内容 / 空串，
        // 关日志正文时不再有哨兵残留问题。
        if self.record_upstream_body {
            if let Ok(chunks) = self.agg.upstream_body.lock() {
                final_log.response_body = join_stream_body(&chunks);
            }
        } else {
            final_log.response_body = String::new();
        }
        if self.record_client_body
            && let Ok(chunks) = self.agg.client_body.lock()
        {
            final_log.user_response_body = join_stream_body(&chunks);
        }

        tracing::info!(
            platform_id = final_log.platform_id, model = %final_log.actual_model,
            status = status_code, stream = true, duration_ms = final_log.duration_ms,
            input_tokens, output_tokens, cache_tokens, cache_write_tokens, "stream request completed (flush)"
        );

        // O6（spec §3 修法 2/3）：终态写走与首条同一条**非阻塞**路径（try_send + 字节预算
        // 降级），不再另起后台任务阻塞等待队列腾位——旧「spawn + send().await」在 200 并发下
        // 攒出 4776 份不受上限约束的等待任务（票 06 实测 2.9 GB 内存峰值的根因 3）。
        // queue_upsert_log 是同步函数，Drop 路径（客户端 abort / 连接 teardown，可能不在
        // runtime 上下文）可直调，所有收尾路径（[DONE] / message_stop / Drop 兜底）确定性投递。
        // 此处同样禁再显式 remove_log_snapshot：实际落库 + 快照移除在 writer 串行序列内部
        // （process_upsert 终态分支），enqueue 即时返回，抢跑会导致下次 upsert 误判 prev=None
        // 走 INSERT 主键冲突（见 log.rs 需求 5）。
        super::log::queue_upsert_log(&self.state, &final_log, &self.settings);

        if let Some(est) = &self.est {
            spawn_estimate(
                &self.state,
                est.platform_id,
                &est.platform_type,
                est.base_url.clone(),
                est.api_key.clone(),
                est.model.clone(),
                est.extra.clone(),
                input_tokens,
                output_tokens,
                cache_tokens,
                cache_write_tokens,
                cache_write_1h_tokens,
                est.coding_plan,
                final_log.created_at,
                super::log::chat_tool_cost_usd(&est.platform_type, &final_log.tool_call_counts),
                0,    // chat 路径无按次计量次数
                true, // 额度窗口执行范围：聊天计入
                None,
                self.req_span.clone(),
            );
        }
    }
}

impl Drop for StreamLogGuard {
    fn drop(&mut self) {
        // 客户端断连 / 上游无 [DONE] → flush 未触发，此处兜底回写已聚合数据。
        // Drop 内不可 async；flush 内部落库走同步非阻塞投递（queue_upsert_log），无 runtime 要求。
        self.flush();
    }
}

/// 从 SSE event JSON 尽力累计 usage（Anthropic / OpenAI 兼容字段）
///
/// 用 fetch_max（只增不减）而非 store（覆盖）：Anthropic 流式语义下 input/cache 在
/// `message_start` 起始即定值，但后续 `message_delta`（及中转站尾部汇总事件）常携带
/// `input_tokens: 0`，store 覆盖会把真实 input 清零。output 在 message_delta 里是累计值，
/// 取流中最大即终值。OpenAI 末尾一次性给全量，从 0 升上去同样安全。
#[allow(clippy::too_many_arguments)]
pub(crate) fn accumulate_sse_usage(
    json: &Value,
    acc_in: &std::sync::atomic::AtomicI32,
    acc_out: &std::sync::atomic::AtomicI32,
    acc_cache: &std::sync::atomic::AtomicI32,
    acc_cache_write: &std::sync::atomic::AtomicI32,
    acc_cache_write_1h: &std::sync::atomic::AtomicI32,
    acc_tool_search: &std::sync::atomic::AtomicI32,
    acc_tool_fetch: &std::sync::atomic::AtomicI32,
) {
    use std::sync::atomic::Ordering::Relaxed;
    // usage 可能在顶层，也可能在 message.usage（Anthropic message_start）。
    // Gemini 原生响应使用顶层 usageMetadata。
    let usage = json
        .get("usage")
        .or_else(|| json.get("message").and_then(|m| m.get("usage")))
        .or_else(|| json.get("usageMetadata"))
        .or_else(|| json.get("response").and_then(|r| r.get("usage")));
    let usage = match usage {
        Some(u) => u,
        None => return,
    };
    if let Some(gemini) = adapter::parse_gemini_usage_metadata(usage) {
        let previous_cache = acc_cache.load(Relaxed) as i64;
        let cache = previous_cache.max(gemini.cached_content_tokens);
        if gemini.cached_content_tokens > 0 {
            acc_cache.fetch_max(gemini.cached_content_tokens as i32, Relaxed);
        }
        let input = (gemini.prompt_tokens - cache).max(0) as i32;
        if gemini.cached_content_tokens > 0 || previous_cache > 0 {
            // Gemini may report cachedContentTokenCount only on the final frame. Store the
            // corrected ordinary input so an earlier uncached value cannot win forever.
            acc_in.store(input, Relaxed);
        } else {
            acc_in.fetch_max(input, Relaxed);
        }
        acc_out.fetch_max(gemini.output_tokens() as i32, Relaxed);
        return;
    }
    let (cache_read, cache_write, cache_write_1h, in_input) =
        aidog_adapter::platform::usage::usage_cache_arms(usage);
    if let Some(i) = usage
        .get("input_tokens")
        .or_else(|| usage.get("prompt_tokens"))
        .or_else(|| usage.get("promptTokenCount"))
        .and_then(|v| v.as_i64())
    {
        acc_in.fetch_max((i - in_input).max(0) as i32, Relaxed);
    }
    if let Some(o) = usage
        .get("output_tokens")
        .or_else(|| usage.get("completion_tokens"))
        .or_else(|| usage.get("candidatesTokenCount"))
        .and_then(|v| v.as_i64())
    {
        acc_out.fetch_max(o as i32, Relaxed);
    }
    if let Some(c) = cache_read {
        acc_cache.fetch_max(c as i32, Relaxed);
    }
    // 缓存写入（Anthropic cache_creation_input_tokens / responses cache_write_tokens）：
    // 独立累加，计价走 cache_write 单价。
    if let Some(cw) = cache_write {
        acc_cache_write.fetch_max(cw as i32, Relaxed);
    }
    // B3：1h TTL 写入桶（Anthropic cache_creation.ephemeral_1h_input_tokens），计价走
    // cache_write_1h 档（2× input 价），与 5m 桶分开。
    if let Some(cw1h) = cache_write_1h {
        acc_cache_write_1h.fetch_max(cw1h as i32, Relaxed);
    }
    // 票 16 B2：anthropic `server_tool_use` 按次计数，独立 fetch_max 桶（同 token idiom）。
    // 仅认两个已声明键；未知子字段无桶、不计费（B2 容错）。
    let stu = usage.get("server_tool_use");
    if let Some(n) = stu
        .and_then(|s| s.get("web_search_requests"))
        .and_then(|v| v.as_i64())
    {
        acc_tool_search.fetch_max(n as i32, Relaxed);
    }
    if let Some(n) = stu
        .and_then(|s| s.get("web_fetch_requests"))
        .and_then(|v| v.as_i64())
    {
        acc_tool_fetch.fetch_max(n as i32, Relaxed);
    }
}

/// Extract input/output/cache tokens from non-stream response JSON.
/// 返回 (input, output, cache_read, cache_write_5m, cache_write_1h)——cache_write = Anthropic
/// `cache_creation_input_tokens`（2026-09-28 起独立提取，此前全链路丢弃）；1h 桶 =
/// `cache_creation.ephemeral_1h_input_tokens`（B3，2026-10-28 起拆桶）。第 6 元 =
/// 按次工具计数（票 16 B2，`usage.server_tool_use`，键派生见 [`server_tool_counts`]）。
/// 流式判定：请求 body 的 stream 字段与上游响应 content-type 取并。
/// 中转站常对未声明 stream 的请求强制以 `text/event-stream` 响应；仅凭请求字段会误判为非流式，
/// 进而用 JSON 解析 SSE 文本拿不到 usage → token/est_cost 全为 0。OR 语义保证既有流式路径不回归。
pub(crate) fn resolve_is_stream(req_stream: bool, upstream_content_type: &str) -> bool {
    req_stream || upstream_content_type.contains("text/event-stream")
}

/// issue 68：usage 抽取迁入 aidog_adapter::platform::usage（适配器接口⑤默认实现），
/// 此包装保持 `stream::extract_usage` 路径与既有调用（finish / decision / aux_model / 测试）不变。
pub(crate) fn extract_usage(body: &str) -> (i32, i32, i32, i32, i32, Vec<(String, i64)>) {
    aidog_adapter::platform::usage::extract_usage(body)
}

/// Replace "model" field in a JSON response body back to the original model name.
/// 已对齐时直接返回原字节（免重序列化导致的 key 重排 / 大 body 拷贝开销）。
pub(crate) fn replace_model_in_json(bytes: &[u8], original_model: &str) -> Vec<u8> {
    let mut v: Value = match serde_json::from_slice(bytes) {
        Ok(v) => v,
        Err(_) => return bytes.to_vec(),
    };
    if let Some(obj) = v.as_object_mut() {
        if obj.get("model").and_then(|m| m.as_str()) == Some(original_model) {
            return bytes.to_vec();
        }
        obj.insert(
            "model".to_string(),
            Value::String(original_model.to_string()),
        );
    }
    serde_json::to_vec(&v).unwrap_or_else(|_| bytes.to_vec())
}

/// 同协议透传流式路径：把 SSE 完整行文本内 `"model":"..."` 值改写为客户端请求的模型名，
/// 保证下发 model 与用户请求对齐（而非上游实际请求模型 / 上游自报名）。
/// 模型 id 不含引号与转义，`[^"]*` 匹配安全；无 "model" 字段的行由调用方 contains 预筛。
static SSE_MODEL_RE: std::sync::OnceLock<regex::Regex> = std::sync::OnceLock::new();
pub(crate) fn replace_model_in_sse_text(text: &str, model: &str) -> String {
    let re = SSE_MODEL_RE.get_or_init(|| regex::Regex::new(r#""model"\s*:\s*"[^"]*""#).unwrap());
    re.replace_all(text, format!(r#""model":"{model}""#))
        .into_owned()
}

/// Anthropic Messages SSE 的心跳帧（keep-alive）。
pub(crate) const ANTHROPIC_PING_FRAME: &[u8] = b"event: ping\ndata: {\"type\":\"ping\"}\n\n";

/// 静默自发 ping 的间隔。客户端按字节计数，静默 300 秒即 abort 整条流
/// （<https://code.claude.com/docs/en/llm-gateway-protocol#streaming>），此处取 1/10 留足余量。
pub(crate) const IDLE_PING_INTERVAL: std::time::Duration = std::time::Duration::from_secs(30);

/// 给下行 SSE 流包一层「静默即自发 ping」。
///
/// 长思考期间上游没有正文可发，心跳是唯一的流量。openai 系上游根本不发 anthropic 风格的 ping，
/// 转换后这段静默就什么都没有，客户端数到 300 秒把流掐断。官方对这种上游的要求原文是
/// 「When translating from such an upstream, emit your own `ping` events during silent gaps」。
///
/// 两条不变量：
/// - **只在帧边界注入**。上游 chunk 可能停在半个帧上（`event:` 行已下发、`data:` 行还没到），
///   此时插 ping 会把那一帧劈开。故只在已下发字节以空行收尾时才注入，否则本轮跳过等下一次。
/// - **任何上游字节都重置计时器**。上游自己发 ping 时本函数永不触发，零副作用。
pub(crate) fn with_idle_ping<S>(
    stream: S,
    frame: &'static [u8],
    interval: std::time::Duration,
) -> impl futures::Stream<Item = Result<Bytes, std::io::Error>>
where
    S: futures::Stream<Item = Result<Bytes, std::io::Error>>,
{
    use std::future::Future;
    use std::task::Poll;

    let mut inner = Box::pin(stream);
    let mut idle = Box::pin(tokio::time::sleep(interval));
    // 首字节到达前就算在边界上：SSE 响应头已发出，此时的 ping 是合法的流首帧。
    let mut at_frame_boundary = true;

    futures::stream::poll_fn(move |cx| match inner.as_mut().poll_next(cx) {
        Poll::Ready(item) => {
            if let Some(Ok(bytes)) = &item
                && !bytes.is_empty()
            {
                at_frame_boundary = bytes.ends_with(b"\n\n");
                idle.as_mut().reset(tokio::time::Instant::now() + interval);
            }
            Poll::Ready(item)
        }
        Poll::Pending => {
            if at_frame_boundary && idle.as_mut().poll(cx).is_ready() {
                idle.as_mut().reset(tokio::time::Instant::now() + interval);
                return Poll::Ready(Some(Ok(Bytes::from_static(frame))));
            }
            Poll::Pending
        }
    })
}

#[cfg(test)]
#[path = "test_stream.rs"]
mod test_stream;
