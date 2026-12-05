//! 渠道音频执行器（issue #343）：提示音与系统语音的有限等待、真实结束检测、
//! 超时停止确认与「无法确认停止」后的音频隔离。
//!
//! - 真实结束信号 = 播放器子进程退出（macOS `say` / `afplay`，Windows PowerShell，
//!   Linux paplay）：轮询 `try_wait`，到 deadline 先 kill 再 `wait` 拿到退出即确认停止。
//! - 任何一次播放未确认播放器已停止（超时未确认、`try_wait` 出错且无法确认）→
//!   `AUDIO_SUSPENDED` 置位，后续音频不再启动（记失败；其他渠道与后续通知照常）。
//!   进程内状态，重启自然复位。
//! - 测试 / test-util 未注入执行器时短路成功（cfg 短路 idiom）；
//!   注入 [`set_audio_executor`] 的假执行器可控制完成、失败与超时，不真实播音。

use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, OnceLock};
use std::time::{Duration, Instant};

/// 音频通道种类。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum AudioKind {
    Sound,
    Speech,
}

impl AudioKind {
    /// 渠道等待上限。测试可经 [`set_timeouts`] 调小。
    fn timeout(self) -> Duration {
        let ms = match self {
            AudioKind::Sound => SOUND_TIMEOUT_MS.load(Ordering::SeqCst),
            AudioKind::Speech => SPEECH_TIMEOUT_MS.load(Ordering::SeqCst),
        };
        Duration::from_millis(ms)
    }
}

static SOUND_TIMEOUT_MS: AtomicU64 = AtomicU64::new(15_000);
static SPEECH_TIMEOUT_MS: AtomicU64 = AtomicU64::new(300_000);

/// 执行器未按约定在 deadline 内自停时的硬上限余量。
const HARD_DEADLINE_MARGIN: Duration = Duration::from_secs(1);

#[cfg(any(test, feature = "test-util"))]
pub fn set_timeouts(sound_ms: u64, speech_ms: u64) {
    SOUND_TIMEOUT_MS.store(sound_ms, Ordering::SeqCst);
    SPEECH_TIMEOUT_MS.store(speech_ms, Ordering::SeqCst);
}

/// 一次播放的终态。
#[derive(Debug, Clone)]
pub struct AudioOutcome {
    pub ok: bool,
    /// 失败原因（ok = true 时为空）。
    pub error: String,
    pub timed_out: bool,
    /// 超时后是否确认播放器已停止。
    pub stopped_confirmed: bool,
}

impl AudioOutcome {
    pub fn success() -> Self {
        Self { ok: true, error: String::new(), timed_out: false, stopped_confirmed: true }
    }
    pub fn failure(error: impl Into<String>) -> Self {
        Self { ok: false, error: error.into(), timed_out: false, stopped_confirmed: true }
    }
}

/// 音频执行器：在 `timeout` 内播放并等待真实结束；超时须停止播放器并确认退出。
pub trait AudioExecutor: Send + Sync {
    fn play(&self, kind: AudioKind, text: &str, timeout: Duration) -> AudioOutcome;
}

static AUDIO_SUSPENDED: AtomicBool = AtomicBool::new(false);

/// 无法确认停止后被置位：暂停启动新音频，其余渠道与后续通知照常。
pub fn audio_suspended() -> bool {
    AUDIO_SUSPENDED.load(Ordering::SeqCst)
}
/// 测试复位隔离状态。
#[cfg(any(test, feature = "test-util"))]
pub fn reset_audio_suspended() {
    AUDIO_SUSPENDED.store(false, Ordering::SeqCst);
}

static EXECUTOR: OnceLock<Arc<dyn AudioExecutor>> = OnceLock::new();

/// 注入音频执行器（幂等，重复调用保留首个）。测试 / 特殊形态用；生产用 [`SystemAudio`]。
#[cfg(any(test, feature = "test-util"))]
pub fn set_audio_executor(executor: Arc<dyn AudioExecutor>) {
    let _ = EXECUTOR.set(executor);
}

/// 播放一次音频并等待终态（有限等待 + 停止确认 + 隔离判定）。
pub async fn play_audio(kind: AudioKind, text: String) -> AudioOutcome {
    if audio_suspended() {
        return AudioOutcome::failure("audio suspended: previous audio stop not confirmed");
    }
    let timeout = kind.timeout();
    let outcome = match EXECUTOR.get() {
        Some(exec) => run_with_deadline(exec.clone(), kind, text, timeout).await,
        // 单元测试 / 依赖方 test-util 未注入执行器：不播音直接成功（沿用 speak 的短路 idiom）。
        None if cfg!(any(test, feature = "test-util")) => AudioOutcome::success(),
        None => run_with_deadline(Arc::new(SystemAudio), kind, text, timeout).await,
    };
    if !outcome.stopped_confirmed {
        AUDIO_SUSPENDED.store(true, Ordering::SeqCst);
        tracing::warn!("notify: audio player stop not confirmed, suspending new audio until restart");
    }
    outcome
}

async fn run_with_deadline(
    exec: Arc<dyn AudioExecutor>,
    kind: AudioKind,
    text: String,
    timeout: Duration,
) -> AudioOutcome {
    let hard = timeout + HARD_DEADLINE_MARGIN;
    let waited = tokio::time::timeout(
        hard,
        tokio::task::spawn_blocking(move || exec.play(kind, &text, timeout)),
    )
    .await;
    match waited {
        Ok(Ok(outcome)) => outcome,
        Ok(Err(e)) => AudioOutcome::failure(format!("audio task failed: {e}")),
        // 执行器超出硬上限仍未返回（未按约定自停）：无法确认停止 → 调用方隔离。
        Err(_) => AudioOutcome {
            ok: false,
            error: "audio exceeded hard deadline, stop not confirmed".into(),
            timed_out: true,
            stopped_confirmed: false,
        },
    }
}

/// 生产执行器：播放器子进程退出 = 真实结束；到 deadline kill + wait = 确认停止。
pub struct SystemAudio;

impl AudioExecutor for SystemAudio {
    fn play(&self, kind: AudioKind, text: &str, timeout: Duration) -> AudioOutcome {
        let mut cmd = match (kind, text) {
            // 提示音忽略 text（固定系统音）。
            (AudioKind::Sound, _) => sound_command(),
            (AudioKind::Speech, t) if !t.is_empty() => speech_command(t),
            (AudioKind::Speech, _) => speech_command("(empty)"),
        };
        let Some(cmd) = cmd.as_mut() else {
            // 平台无系统音频命令（非 macOS 语音等）：记录失败，队列继续；不回退任何播报。
            return AudioOutcome::failure("no audio command available for this platform");
        };
        let child = match cmd.spawn() {
            Ok(c) => c,
            Err(e) => return AudioOutcome::failure(format!("spawn audio player: {e}")),
        };
        wait_for_exit(child, timeout)
    }
}

/// 等待播放器子进程到终态：退出状态决定成败；到 deadline 或 `try_wait`
/// 出错时尝试 kill + `wait` 确认停止，确认不了由调用方隔离后续音频。
#[cfg(any(target_os = "macos", target_os = "windows", target_os = "linux"))]
fn wait_for_exit(mut child: std::process::Child, timeout: Duration) -> AudioOutcome {
    let deadline = Instant::now() + timeout;
    loop {
        match child.try_wait() {
            // 进程退出 = 真实播放结束；只有零退出算成功。
            Ok(Some(status)) => {
                return if status.success() {
                    AudioOutcome::success()
                } else {
                    AudioOutcome::failure(format!("audio player exited: {status}"))
                };
            }
            Ok(None) if Instant::now() >= deadline => {
                // 到时停止并确认退出：尝试 kill 后 wait 拿到退出即确认。
                let _ = child.kill();
                let confirmed = child.wait().is_ok();
                return AudioOutcome {
                    ok: false,
                    error: "audio timed out".into(),
                    timed_out: true,
                    stopped_confirmed: confirmed,
                };
            }
            Ok(None) => std::thread::sleep(Duration::from_millis(20)),
            Err(e) => {
                // try_wait 失败：仍须尝试停止并确认，确认不了 → 隔离（与超时未确认同口径）。
                let _ = child.kill();
                let confirmed = child.wait().is_ok();
                return AudioOutcome {
                    ok: false,
                    error: format!("wait audio player: {e}"),
                    timed_out: false,
                    stopped_confirmed: confirmed,
                };
            }
        }
    }
}

/// 提示音命令（与 tts::play_beep 同平台选择；None 交由调用方记录失败）。
/// 各 cfg 块以块尾表达式给值（同平台仅一块存活并成为函数尾）。
fn sound_command() -> Option<std::process::Command> {
    #[cfg(target_os = "macos")]
    {
        let mut c = std::process::Command::new("afplay");
        c.arg("/System/Library/Sounds/Pop.aiff");
        Some(c)
    }
    #[cfg(target_os = "windows")]
    {
        let mut c = std::process::Command::new("powershell");
        c.args(["-NoProfile", "-Command", "[console]::Beep(800, 200)"]);
        Some(c)
    }
    #[cfg(target_os = "linux")]
    {
        const BELL: &str = "/usr/share/sounds/freedesktop/stereo/bell.oga";
        if std::path::Path::new(BELL).exists() {
            let mut c = std::process::Command::new("paplay");
            c.arg(BELL);
            Some(c)
        } else {
            None
        }
    }
    #[cfg(not(any(target_os = "macos", target_os = "windows", target_os = "linux")))]
    None
}

/// 语音命令：macOS `say`（MacSay 与 CrossPlatform 在 macOS 都落 `say`）。
#[cfg(target_os = "macos")]
fn speech_command(text: &str) -> Option<std::process::Command> {
    let mut c = std::process::Command::new("say");
    c.arg(text);
    Some(c)
}

#[cfg(target_os = "windows")]
fn speech_command(text: &str) -> Option<std::process::Command> {
    let mut c = std::process::Command::new("powershell");
    c.args(["-NoProfile", "-NonInteractive", "-Command", "Add-Type -AssemblyName System.Speech; $s = New-Object System.Speech.Synthesis.SpeechSynthesizer; $s.Speak($env:AIDOG_SPEECH_TEXT)"])
        .env("AIDOG_SPEECH_TEXT", text);
    Some(c)
}

// Linux：speech-dispatcher CLI（-w = 阻塞到播完），与被移除的 tts crate Linux 后端同底层；
// 命令缺失时 spawn 失败 → 记录失败并继续队列（issue #344）。
#[cfg(target_os = "linux")]
fn speech_command(text: &str) -> Option<std::process::Command> {
    let mut c = std::process::Command::new("spd-say");
    c.arg("-w").arg(text);
    Some(c)
}

#[cfg(not(any(target_os = "macos", target_os = "windows", target_os = "linux")))]
fn speech_command(_text: &str) -> Option<std::process::Command> {
    None
}

/// 执行器只允许注入一次（OnceLock）：测试共用一个模式可切换的假执行器。
#[cfg(any(test, feature = "test-util"))]
#[derive(Default)]
pub struct TestAudioState {
    /// Normal：延迟 delay_ms 后成功。
    pub delay_ms: u64,
    /// Some(true) = 到 deadline 自停并确认；Some(false) = 挂起到硬上限外，无法确认停止。
    pub timeout_confirm: Option<bool>,
    /// 简单失败（不超时）。
    pub fail: Option<String>,
    /// (text, "start"/"end", 时刻)：R1 时间戳断言用。
    pub events: Vec<(String, &'static str, Instant)>,
}

#[cfg(any(test, feature = "test-util"))]
impl AudioExecutor for std::sync::Mutex<TestAudioState> {
    fn play(&self, _kind: AudioKind, text: &str, timeout: Duration) -> AudioOutcome {
        // 取模式快照即放锁：播放睡眠不阻塞断言方与并行测试的配置写入。
        let (delay_ms, timeout_confirm, fail) = {
            let mut st = self.lock().unwrap();
            st.events.push((text.to_string(), "start", Instant::now()));
            (st.delay_ms, st.timeout_confirm, st.fail.clone())
        };
        let outcome = if let Some(reason) = fail {
            AudioOutcome::failure(reason)
        } else if let Some(confirmed) = timeout_confirm {
            if confirmed {
                // 模拟执行器在 deadline 自停并确认退出。
                std::thread::sleep(timeout);
                AudioOutcome {
                    ok: false,
                    error: "timed out".into(),
                    timed_out: true,
                    stopped_confirmed: true,
                }
            } else {
                // 挂起到硬上限外：无法确认停止。
                std::thread::sleep(HARD_DEADLINE_MARGIN + timeout + Duration::from_secs(1));
                AudioOutcome {
                    ok: false,
                    error: "hung".into(),
                    timed_out: true,
                    stopped_confirmed: false,
                }
            }
        } else {
            std::thread::sleep(Duration::from_millis(delay_ms));
            AudioOutcome::success()
        };
        self.lock()
            .unwrap()
            .events
            .push((text.to_string(), "end", Instant::now()));
        outcome
    }
}

/// 测试共用假执行器（全进程唯一注入）。
#[cfg(any(test, feature = "test-util"))]
pub fn test_audio() -> &'static std::sync::Mutex<TestAudioState> {
    static AUDIO: OnceLock<Arc<std::sync::Mutex<TestAudioState>>> = OnceLock::new();
    AUDIO.get_or_init(|| {
        let state = Arc::new(std::sync::Mutex::new(TestAudioState::default()));
        set_audio_executor(state.clone());
        state
    })
}

/// 全局假执行器 + 超时配置 + 隔离位是进程级单例：音频相关测试串行持锁。
/// 仅 crate 内测试使用（依赖方经 test-util 只取 tts 静默）；test-util 构建的 lib 目标
/// 无调用方，收窄为 cfg(test) 避免 clippy dead_code 硬错。
/// tokio::sync::Mutex：async 测试跨 `.await` 持锁（std MutexGuard 跨 await 是 clippy 硬错）。
#[cfg(test)]
pub(crate) static AUDIO_TEST_LOCK: tokio::sync::Mutex<()> = tokio::sync::Mutex::const_new(());

#[cfg(test)]
pub(crate) async fn audio_test_lock() -> tokio::sync::MutexGuard<'static, ()> {
    AUDIO_TEST_LOCK.lock().await
}

#[cfg(test)]
mod tests {
    use super::*;

    /// 超时停止确认：执行器在 deadline 自停并确认 → 不隔离，后续音频可播。
    #[tokio::test]
    async fn timeout_with_confirmed_stop_does_not_suspend() {
        let _g = audio_test_lock().await;
        let audio = test_audio();
        *audio.lock().unwrap() = TestAudioState { timeout_confirm: Some(true), ..Default::default() };
        set_timeouts(50, 50);
        reset_audio_suspended();
        let out = play_audio(AudioKind::Sound, String::new()).await;
        assert!(out.timed_out && out.stopped_confirmed, "{out:?}");
        assert!(!audio_suspended());
        // 队列继续：下一次播放正常发起。
        let next = play_audio(AudioKind::Sound, String::new()).await;
        assert!(next.timed_out && next.stopped_confirmed, "{next:?}");
    }

    /// 挂起超时且无法确认停止 → 置位隔离，后续音频不再启动。
    #[tokio::test]
    async fn unconfirmed_stop_suspends_new_audio() {
        let _g = audio_test_lock().await;
        let audio = test_audio();
        *audio.lock().unwrap() = TestAudioState { timeout_confirm: Some(false), ..Default::default() };
        set_timeouts(50, 50);
        reset_audio_suspended();
        let out = play_audio(AudioKind::Speech, "x".into()).await;
        assert!(!out.ok && audio_suspended(), "{out:?}");
        // 后续播放直接短路失败，不再进执行器（比对 start 相位数：挂起线程的滞后 end 不计）。
        let plays_before = audio
            .lock()
            .unwrap()
            .events
            .iter()
            .filter(|(_, ph, _)| *ph == "start")
            .count();
        let next = play_audio(AudioKind::Speech, "y".into()).await;
        assert!(!next.ok);
        assert!(next.error.contains("suspended"), "{next:?}");
        let plays_after = audio
            .lock()
            .unwrap()
            .events
            .iter()
            .filter(|(_, ph, _)| *ph == "start")
            .count();
        assert_eq!(plays_after, plays_before, "隔离后不进执行器");
        reset_audio_suspended();
    }

    /// 非零退出状态不是成功（R2 回归）：spawn `false`（退出码 1）→ 失败。
    #[test]
    #[cfg(unix)]
    fn nonzero_exit_status_is_failure() {
        let child = std::process::Command::new("/usr/bin/false")
            .spawn()
            .expect("spawn /usr/bin/false");
        let out = wait_for_exit(child, Duration::from_secs(10));
        assert!(!out.ok, "{out:?}");
        assert!(!out.timed_out && out.stopped_confirmed, "{out:?}");
        assert!(out.error.contains("exited"), "{out:?}");
    }

    /// 零退出状态仍是成功（R2 回归）：spawn `true` → 成功。
    #[test]
    #[cfg(unix)]
    fn zero_exit_status_is_success() {
        let child = std::process::Command::new("/usr/bin/true")
            .spawn()
            .expect("spawn /usr/bin/true");
        let out = wait_for_exit(child, Duration::from_secs(10));
        assert!(out.ok, "{out:?}");
    }
}
