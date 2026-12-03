//! issue #343 串行执行与渠道超时测试。
//!
//! 假音频执行器（`audio::test_audio`）+ 本地假 HTTP 端点：不真实播音、不外发请求。
//! 假执行器 / 超时配置 / 隔离位是进程级单例，音频相关测试一律先持 `audio_test_lock()`；
//! 断言只取本测试前缀（`serial-`）的事件，不受并行测试干扰。
//!
//! 完成信号 = webhook 投递记录（外部渠道是每条通知的最后一个渠道，
//! 且 deliver_external 必落一条终态记录）：记录齐 = 该通知全部渠道已到终态。

use std::sync::atomic::{AtomicUsize, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use aidog_ctx::{AppCtx, ProxyHandle};
use aidog_db::models::{
    Channel, NotificationDelivery, NotificationSettings, Rule, RuleAction, TtsBackend, WebhookCfg,
};
use aidog_db::Db;
use aidog_middleware::MiddlewareEngine;

use crate::audio::{self, test_audio, TestAudioState};
use crate::dispatch;
use crate::queue::Queue;

fn vars(pairs: &[(&str, &str)]) -> std::collections::HashMap<String, String> {
    pairs.iter().map(|(k, v)| (k.to_string(), v.to_string())).collect()
}

async fn mem_db() -> Arc<Db> {
    let db = Db::new(":memory:").await.unwrap();
    aidog_db::schema::init_tables_raw(&db, Arc::new(|_c, _m| Ok(())))
        .await
        .unwrap();
    Arc::new(db)
}

async fn set_rules(db: &Arc<Db>, f: impl FnOnce(&mut NotificationSettings)) {
    let mut s = NotificationSettings::default();
    f(&mut s);
    if s.rules.is_empty() {
        s.rules = aidog_db::models::preset_rules();
    }
    aidog_db::set_setting(
        db,
        aidog_db::models::SetSettingInput {
            scope: "notification".to_string(),
            key: "settings".to_string(),
            value: serde_json::to_value(&s).unwrap(),
        },
    )
    .await
    .unwrap();
}

fn user_rule(id: &str, typ: &str, channels: Vec<Channel>) -> Rule {
    Rule {
        id: id.to_string(),
        name: id.to_string(),
        enabled: true,
        preset: false,
        match_type: Some(typ.to_string()),
        condition: None,
        action: RuleAction { channels, bypass_dnd: false, dedup_window_secs: 0 },
    }
}

/// 测试 AppCtx：弹窗 / speak_via_ui 只计数，不产生真实系统副作用。
struct Stub {
    popups: AtomicUsize,
    speaks: AtomicUsize,
    proxy: ProxyHandle,
}

impl Stub {
    fn leaked() -> &'static Stub {
        Box::leak(Box::new(Stub {
            popups: AtomicUsize::new(0),
            speaks: AtomicUsize::new(0),
            proxy: ProxyHandle::new(),
        }))
    }
}

impl AppCtx for Stub {
    fn db(&self) -> &Db {
        unreachable!("dispatch 测试不经 ctx 读库")
    }
    fn middleware(&self) -> &Arc<MiddlewareEngine> {
        unreachable!("dispatch 测试不用中间件")
    }
    fn proxy_handle(&self) -> &ProxyHandle {
        &self.proxy
    }
    fn emit(&self, _: &str, _: serde_json::Value) {}
    fn show_popup(&self, _: &str, _: &str) -> bool {
        self.popups.fetch_add(1, Ordering::SeqCst);
        true
    }
    fn speak_via_ui(&self, _: &str) -> bool {
        self.speaks.fetch_add(1, Ordering::SeqCst);
        true
    }
}

/// 本地假 webhook 端点：收请求回 200，可捕获最后一次请求行。
fn fake_endpoint() -> (String, Arc<std::sync::Mutex<Option<String>>>) {
    let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
    let port = listener.local_addr().unwrap().port();
    let captured = Arc::new(std::sync::Mutex::new(None));
    let cap = captured.clone();
    std::thread::spawn(move || {
        for _ in 0..16 {
            if let Ok((mut sock, _)) = listener.accept() {
                use std::io::{Read, Write};
                let mut buf = [0u8; 8192];
                let _ = sock.read(&mut buf);
                let head = String::from_utf8_lossy(&buf).to_string();
                *cap.lock().unwrap() = head.lines().next().map(String::from);
                let resp = "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok";
                let _ = sock.write_all(resp.as_bytes());
            } else {
                break;
            }
        }
    });
    (format!("http://127.0.0.1:{port}/hook"), captured)
}

/// 隔离本机代理环境变量：127.0.0.1 直连（channels.rs 测试同款）。
fn disable_proxy_env() {
    unsafe {
        std::env::set_var("NO_PROXY", "127.0.0.1,localhost");
        std::env::set_var("no_proxy", "127.0.0.1,localhost");
    }
}

fn reset_audio(state: TestAudioState) {
    *test_audio().lock().unwrap() = state;
    audio::set_timeouts(5_000, 5_000);
    audio::reset_audio_suspended();
}

/// 轮询到 webhook 成功记录达 n 条（= 各通知全部渠道已到终态），返回全部投递记录。
async fn wait_all_channels_done(db: &Arc<Db>, n: usize) -> Vec<NotificationDelivery> {
    let deadline = Instant::now() + Duration::from_secs(10);
    loop {
        let rows = aidog_db::list_notification_deliveries(db, None, 128).await.unwrap();
        let ok = rows.iter().filter(|r| r.channel == "webhook" && r.status == "success").count();
        if ok >= n {
            return rows;
        }
        assert!(Instant::now() < deadline, "channels did not finish: webhook ok {ok}/{n}");
        tokio::time::sleep(Duration::from_millis(50)).await;
    }
}

fn my_events(prefix: &str) -> Vec<(String, &'static str, Instant)> {
    test_audio()
        .lock()
        .unwrap()
        .events
        .iter()
        .filter(|(t, _, _)| t.starts_with(prefix))
        .cloned()
        .collect()
}

/// R1：经队列串行投递 3 条通知，断言同一时刻仅一条在执行（全局时间线互不重叠）、
/// 单条内提示音结束后才语音、下一条在上一条全部渠道终止后开始。
#[tokio::test]
async fn r1_serial_one_at_a_time_channels_sequential() {
    let _g = audio::audio_test_lock().await;
    disable_proxy_env();
    reset_audio(TestAudioState { delay_ms: 15, ..Default::default() });
    let db = mem_db().await;
    let (url, _cap) = fake_endpoint();
    set_rules(&db, |s| {
        s.tts_backend = TtsBackend::MacSay;
        s.channels.webhook = Some(WebhookCfg { url, template: String::new() });
        s.rules = vec![user_rule(
            "r-serial",
            "task_complete",
            vec![Channel::Inbox, Channel::Popup, Channel::Sound, Channel::Tts, Channel::Webhook],
        )];
    })
    .await;
    let ctx = Stub::leaked();
    let q = Queue::new();
    let projects = ["serial-P1", "serial-P2", "serial-P3"];
    for p in projects {
        let db = db.clone();
        q.submit(Box::pin(async move {
            dispatch(&db, Some(ctx), None, "task_complete", None, &vars(&[("project", p)])).await;
        }))
        .unwrap();
    }
    let rows = wait_all_channels_done(&db, 3).await;
    assert_eq!(rows.iter().filter(|r| r.channel == "webhook").count(), 3, "{rows:?}");
    assert_eq!(ctx.popups.load(Ordering::SeqCst), 3, "每条通知弹窗一次");
    // R1 时间戳断言：sound → tts 逐对相接，任一 start 不早于上一 end（全局互不重叠）。
    let events = my_events("serial-P");
    let mut expect: Vec<&str> = Vec::new();
    for p in projects {
        // 提示音(text=title) → 系统语音(text=body 含 project)，各一对 start/end。
        expect.extend([p, p, p, p]);
    }
    assert_eq!(events.len(), expect.len(), "事件数不符：{events:?}");
    let mut prev_end: Option<Instant> = None;
    for (i, ((text, phase, at), want_text)) in events.iter().zip(expect.iter()).enumerate() {
        assert!(
            text.starts_with(want_text) && !text.is_empty(),
            "事件 {i} 归属不符：{text} !~ {want_text}"
        );
        if *phase == "start" {
            if let Some(prev) = prev_end {
                assert!(*at >= prev, "全局时间线重叠：事件 {i}（{phase}）早于上一结束");
            }
        } else {
            prev_end = Some(*at);
        }
        // 单条内 sound → tts：偶数位事件（0,2,4…）应为 start，奇数位为 end。
        assert_eq!(
            *phase,
            if i % 2 == 0 { "start" } else { "end" },
            "事件 {i} 相位不符：{events:?}"
        );
    }
}

/// R2：音频挂起超时且无法确认停止 → 新音频被隔离（记失败），其余渠道与后续通知继续。
#[tokio::test]
async fn r2_unconfirmed_timeout_suspends_audio_queue_continues() {
    let _g = audio::audio_test_lock().await;
    disable_proxy_env();
    reset_audio(TestAudioState { timeout_confirm: Some(false), ..Default::default() });
    audio::set_timeouts(50, 50);
    let db = mem_db().await;
    let (url, _cap) = fake_endpoint();
    set_rules(&db, |s| {
        s.tts_backend = TtsBackend::MacSay;
        s.channels.webhook = Some(WebhookCfg { url, template: String::new() });
        s.rules = vec![user_rule(
            "r-timeout",
            "task_complete",
            vec![Channel::Inbox, Channel::Sound, Channel::Tts, Channel::Webhook],
        )];
    })
    .await;
    let ctx = Stub::leaked();
    let q = Queue::new();
    for p in ["serial-T1", "serial-T2"] {
        let db = db.clone();
        q.submit(Box::pin(async move {
            dispatch(&db, Some(ctx), None, "task_complete", None, &vars(&[("project", p)])).await;
        }))
        .unwrap();
    }
    let rows = wait_all_channels_done(&db, 2).await;
    // 隔离生效：只有 T1 提示音真正发起过播放（挂起被硬上限截断）；T2 音频不再进执行器。
    assert!(audio::audio_suspended());
    let events = my_events("serial-T");
    assert_eq!(
        events.iter().filter(|(_, ph, _)| *ph == "start").count(),
        1,
        "隔离后不应有新播放：{events:?}"
    );
    assert!(events.iter().all(|(t, _, _)| t == "serial-T1"), "{events:?}");
    // 记录：sound/tts 各 2 条失败；webhook 2 条成功（其余渠道照常）。
    let count = |ch: &str, status: &str| {
        rows.iter().filter(|r| r.channel == ch && r.status == status).count()
    };
    assert_eq!(count("sound", "failed"), 2, "{rows:?}");
    assert_eq!(count("tts", "failed"), 2, "{rows:?}");
    assert_eq!(count("webhook", "success"), 2, "{rows:?}");
    audio::reset_audio_suspended();
}

/// R3：单渠道（提示音）失败 → 语音、外部渠道与后续通知继续，失败被记录。
#[tokio::test]
async fn r3_channel_failure_continues_and_is_recorded() {
    let _g = audio::audio_test_lock().await;
    disable_proxy_env();
    reset_audio(TestAudioState { fail: Some("fake audio failure".into()), ..Default::default() });
    let db = mem_db().await;
    let (url, _cap) = fake_endpoint();
    set_rules(&db, |s| {
        s.tts_backend = TtsBackend::MacSay;
        s.channels.webhook = Some(WebhookCfg { url, template: String::new() });
        s.rules = vec![user_rule(
            "r-fail",
            "task_complete",
            vec![Channel::Inbox, Channel::Sound, Channel::Tts, Channel::Webhook],
        )];
    })
    .await;
    let ctx = Stub::leaked();
    let q = Queue::new();
    for p in ["serial-F1", "serial-F2"] {
        let db = db.clone();
        q.submit(Box::pin(async move {
            dispatch(&db, Some(ctx), None, "task_complete", None, &vars(&[("project", p)])).await;
        }))
        .unwrap();
    }
    let rows = wait_all_channels_done(&db, 2).await;
    assert!(!audio::audio_suspended(), "普通失败不触发音频隔离");
    let by = |ch: &str, status: &str| -> Vec<&String> {
        rows.iter().filter(|r| r.channel == ch && r.status == status).map(|r| &r.error).collect()
    };
    // 失败记录：sound 2 条（原因保留），tts 2 条；webhook 成功 2 条；后续通知正常投递。
    let sound_errs = by("sound", "failed");
    assert_eq!(sound_errs.len(), 2, "{rows:?}");
    assert!(sound_errs.iter().all(|e| e.contains("fake audio failure")));
    assert_eq!(by("tts", "failed").len(), 2, "{rows:?}");
    assert_eq!(by("webhook", "success").len(), 2, "{rows:?}");
    // 本条内渠道继续：sound 失败后 tts 仍执行（每通知 sound+tts 各一对事件）。
    let events = my_events("serial-F");
    assert_eq!(events.len(), 8, "{events:?}");
    for pair in events.chunks(2) {
        assert_eq!(pair[0].1, "start");
        assert_eq!(pair[1].1, "end");
    }
}

/// R4：未启用渠道被跳过且不产生副作用（无弹窗、无播报、无外部请求）。
#[tokio::test]
async fn r4_disabled_channels_skipped_without_side_effects() {
    let _g = audio::audio_test_lock().await;
    disable_proxy_env();
    reset_audio(TestAudioState::default());
    let db = mem_db().await;
    let (url, cap) = fake_endpoint();
    set_rules(&db, |s| {
        s.tts_backend = TtsBackend::MacSay;
        // webhook 配置存在但规则未启用该渠道：配置 ≠ 启用。
        s.channels.webhook = Some(WebhookCfg { url, template: String::new() });
        s.rules = vec![user_rule("r-inbox-only", "task_complete", vec![Channel::Inbox])];
    })
    .await;
    let ctx = Stub::leaked();
    let r = dispatch(
        &db,
        Some(ctx),
        None,
        "task_complete",
        None,
        &vars(&[("project", "serial-S1")]),
    )
    .await;
    assert!(r.dispatched && r.inbox);
    assert!(!r.popup && !r.sound && !r.tts);
    assert_eq!(ctx.popups.load(Ordering::SeqCst), 0, "弹窗未启用不应弹");
    assert_eq!(ctx.speaks.load(Ordering::SeqCst), 0, "语音未启用不应交 UI");
    assert!(my_events("serial-S").is_empty(), "音频未启用不应进执行器");
    let rows = aidog_db::list_notification_deliveries(&db, None, 64).await.unwrap();
    assert!(rows.is_empty(), "外部渠道未启用不应有投递记录：{rows:?}");
    assert!(cap.lock().unwrap().is_none(), "不应有外部请求");
}
