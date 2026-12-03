//! 输出后端：系统弹窗、系统提示音。
//!
//! 语音播报（issue #344）统一走 [`crate::audio`] 的 Rust 系统执行路径
//! （播放器子进程 + 真实结束检测）；网页 WebSpeech 播报已移除。

use aidog_ctx::AppCtx;

/// 前端事件名：系统弹窗请求（payload = `{"title","body"}`）。
///
/// 无界面内核自己弹不了系统通知（没有桌面会话、也不依赖 tauri），转而把请求广播给外壳，
/// 由外壳用**自己那套**通知 API 弹（Flutter 外壳走 `flutter_local_notifications`，票 I12）。
/// 内核只负责「该弹了」，谁弹由形态决定。
pub const NOTIF_POPUP: &str = "notif-popup";

/// 系统弹窗：全平台统一走 `tauri-plugin-notification`
/// （macOS UserNotifications / Windows WinRT toast / Linux freedesktop）。
///
/// 注意（macOS）：插件走 UserNotifications framework，要求 app **已签名 + 用户授权**，
/// dev / 未签名场景可能被系统静默吞掉（看不到弹窗）。打包发布版需正确签名才稳定弹出。
///
/// 治理：macOS 打包 **必须签名 + 公证**（codesign + notarytool），bundle 注册后系统
/// 才会默认授予通知权限并稳定投递；缺签名/公证时即使用户未显式拒绝，通知也可能被静默
/// 丢弃。运行期补救见前端通知设置页「打开系统通知设置」引导按钮（仅 macOS），以及
/// 启动时的 request_permission（lib.rs setup）。
///
/// 失败仅记日志，不阻塞调用方。票 06 起插件调用落在
/// `aidog_core::tauri_ctx::TauriCtx::show_popup`，本 crate 只认 `AppCtx`。
pub fn show_popup(ctx: &dyn AppCtx, title: &str, body: &str) {
    ctx.show_popup(title, body);
}

/// 跨平台系统提示音（独立通道，绕过弹窗 / TTS）。
/// - macOS: `afplay /System/Library/Sounds/Pop.aiff`
/// - Windows: PowerShell `[console]::Beep(800, 200)`
/// - Linux: `paplay <freedesktop bell>`，缺则 stdout `\a`
///
/// spawn 后立即返回；失败仅记日志，不阻塞调用方。
pub fn play_beep() {
    std::thread::spawn(|| {
        #[cfg(target_os = "macos")]
        {
            const SOUND: &str = "/System/Library/Sounds/Pop.aiff";
            if let Err(e) = std::process::Command::new("afplay").arg(SOUND).status() {
                tracing::warn!(error = %e, "notify: afplay beep failed");
            }
        }
        #[cfg(target_os = "windows")]
        {
            if let Err(e) = std::process::Command::new("powershell")
                .args(["-NoProfile", "-Command", "[console]::Beep(800, 200)"])
                .status()
            {
                tracing::warn!(error = %e, "notify: powershell beep failed");
            }
        }
        #[cfg(target_os = "linux")]
        {
            const BELL: &str = "/usr/share/sounds/freedesktop/stereo/bell.oga";
            let bell_exists = std::path::Path::new(BELL).exists();
            if bell_exists {
                if let Err(e) = std::process::Command::new("paplay").arg(BELL).status() {
                    tracing::warn!(error = %e, "notify: paplay beep failed");
                }
            } else {
                // 兜底: 终端响铃
                print!("\x07");
                use std::io::Write;
                let _ = std::io::stdout().flush();
            }
        }
    });
}
