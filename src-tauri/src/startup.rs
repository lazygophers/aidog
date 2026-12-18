//! App entry：tauri Builder + invoke_handler 注册（命令实现见 commands/ 子模块）。
#[allow(unused_imports)]
use tauri::Manager;

#[cfg_attr(mobile, tauri::mobile_entry_point)]
pub fn run() {
    // rustls 0.23 需显式装 process-level CryptoProvider（ring），否则首次 TLS builder() panic。
    // 测试侧各自 install_default，生产侧在此统一装一次（幂等，AlreadyInstalled 返 Err 无害）。
    let _ = rustls::crypto::ring::default_provider().install_default();
    // 崩溃日志：release 为 panic=abort，hook 在中止前把记录同步写入 ~/.aidog/logs/crash.txt。
    if let Ok(dir) = aidog_core::shared::aidog_data_dir() {
        aidog_db::logging::install_crash_hook(dir.join("logs"));
    }
    let builder = tauri::Builder::default();
    // Windows / Linux 单实例：必须最先注册；第二实例退出，首实例打开界面。macOS 由 Launch Services
    // 保证单实例，再次启动走 `RunEvent::Reopen`。`deep-link` 特性把第二实例的 aidog:// 参数转给 deep-link 插件。
    #[cfg(not(target_os = "macos"))]
    let builder = builder.plugin(tauri_plugin_single_instance::init(|app, _args, _cwd| {
        crate::ui_window::on_second_instance(app);
    }));
    builder
        .plugin(tauri_plugin_opener::init())
        .plugin(tauri_plugin_notification::init())
        .plugin(tauri_plugin_fs::init())
        .plugin(tauri_plugin_dialog::init())
        .plugin(tauri_plugin_updater::Builder::new().build())
        .plugin(tauri_plugin_process::init())
        .plugin(tauri_plugin_clipboard_manager::init())
        .plugin(tauri_plugin_autostart::init(
            tauri_plugin_autostart::MacosLauncher::LaunchAgent,
            None,
        ))
        // aidog:// deep link 协议：scheme 注册（macOS bundle / Win registry / Linux .desktop）
        // + URL 唤起回调。setup 阶段经 DeepLinkExt 挂 on_open_url + 冷启动 get_current 补发。
        .plugin(tauri_plugin_deep_link::init())
        // popover 失焦即隐 (v1 handler)。tao macOS windowDidResignKey → Rust 此回调
        // (同步派发, 先于 webview IPC); 旧实现走 popover.tsx onFocusChanged (依赖 webview
        // 就绪 + JS→Rust IPC), 实测 macOS 偶发不触发.
        // 此 handler 仅覆盖「点主窗口」场景 (主窗接 key 触发 popover resignKey);
        // 其余 3 失活场景 (点桌面 / silent_launch 主窗 hide 后点别处 / 点 Dock 菜单栏空白)
        // 由 popover_window.rs 每次建窗后设的 NSWindow.setHidesOnDeactivate:YES 覆盖
        // (app 失活即隐藏 → 本回调随后销毁窗口).
        // 按需创建：destroy 而非 hide，webview + NSWindow 全部释放，下次点击重建。
        .on_window_event(|window, event| {
            if let tauri::WindowEvent::Focused(false) = event
                && window.label() == crate::popover_window::LABEL
            {
                crate::popover_window::close(&window.app_handle().clone());
            }
            // 主窗口失焦：延迟后查 is_minimized，真最小化 → 转托盘驻留（tao macOS 不发
            // miniaturize 事件，Focused(false) + is_minimized 是唯一跨平台检测口）。
            if let tauri::WindowEvent::Focused(false) = event
                && window.label() == crate::ui_window::LABEL
            {
                crate::ui_window::on_focus_lost(&window.app_handle().clone());
            }
            // 前端 closeGuard 接管关窗（Tauri 自动 prevent_close）：限时没收到它的 ack 就强制销毁，
            // 防前端挂起时关不掉窗。
            if let tauri::WindowEvent::CloseRequested { .. } = event
                && window.label() == crate::ui_window::LABEL
            {
                crate::ui_window::on_close_requested(
                    &window.app_handle().clone(),
                    crate::ui_window::CLOSE_ACK_TIMEOUT,
                );
            }
            // 主窗口关闭 = 销毁（不再 prevent_close），进入托盘常驻：释放 webview 内存，
            // macOS 同时隐藏 Dock 与顶部菜单（`ui_window::on_closed`）。从托盘经 `ui_window::open` 重建。
            if let tauri::WindowEvent::Destroyed = event
                && window.label() == crate::ui_window::LABEL
            {
                crate::ui_window::on_closed(&window.app_handle().clone());
            }
        })
        .setup(|app| crate::app_setup::setup(app))
        .invoke_handler(tauri::generate_handler![
            // Platform
            aidog_core::platform_cmd::platform::platform_create,
            aidog_core::platform_cmd::platform::platform_list,
            aidog_core::platform_cmd::platform::platform_get,
            aidog_core::platform_cmd::platform::platform_share_export,
            aidog_core::platform_cmd::platform::platform_share_parse,
            aidog_core::platform_cmd::platform::platform_update,
            aidog_core::platform_cmd::platform::platform_delete,
            aidog_core::platform_cmd::platform::platform_purge_disabled,
            aidog_core::platform_cmd::platform::platform_purge_disabled_preview,
            aidog_core::platform_cmd::platform::platform_ensure_auto_group,
            aidog_core::platform_cmd::platform::platform_set_tray,
            aidog_core::platform_cmd::model_fetch::platform_fetch_models,
            aidog_core::platform_cmd::model_fetch::plugin_refresh_models,
            aidog_core::plugin_cmd::plugin_install,
            aidog_core::plugin_cmd::plugin_install_from_url,
            aidog_core::plugin_cmd::plugin_rollback,
            aidog_core::plugin_cmd::plugin_package_list,
            aidog_core::plugin_cmd::plugin_package_detail,
            aidog_core::plugin_cmd::plugin_uninstall_preview,
            aidog_core::plugin_cmd::plugin_uninstall,
            aidog_core::plugin_cmd::plugin_package_set_enabled,
            aidog_core::plugin_cmd::plugin_installed_platform_ids,
            aidog_core::plugin_cmd::plugin_catalog_list,
            aidog_core::plugin_cmd::plugin_catalog_preview,
            aidog_core::plugin_cmd::plugin_catalog_install,
            aidog_core::plugin_cmd::plugin_catalog_update,
            aidog_core::plugin_cmd::plugin_catalog_adopt,
            aidog_core::plugin_cmd::plugin_sideload_inspect,
            aidog_core::plugin_cmd::plugin_trusted_author_add,
            aidog_core::plugin_cmd::plugin_trusted_author_list,
            aidog_core::plugin_cmd::plugin_trusted_author_remove,
            aidog_core::plugin_cmd::plugin_market_list,
            aidog_core::plugin_cmd::plugin_market_add,
            aidog_core::plugin_cmd::plugin_market_remove,
            aidog_core::plugin_cmd::plugin_market_plugins,
            aidog_core::plugin_cmd::plugin_catalog_all,
            aidog_core::plugin_cmd::plugin_market_refresh,
            aidog_core::plugin_cmd::plugin_cache_clear,
            aidog_core::plugin_cmd::plugin_package_auto_update_list,
            aidog_core::plugin_cmd::plugin_package_auto_update_set,
            aidog_core::plugin_cmd::plugin_updates_available,
            aidog_core::plugin_cmd::plugin_market_preview,
            aidog_core::plugin_cmd::plugin_missing_platforms,
            aidog_core::plugin_cmd::plugin_market_install,
            // Batch Operations
            aidog_core::platform_cmd::batch::batch_delete_platforms,
            aidog_core::platform_cmd::batch::batch_override_models,
            aidog_core::platform_cmd::batch::batch_set_status,
            aidog_core::platform_cmd::batch::batch_move_group,
            // Tray Config
            aidog_core::platform_cmd::platform::tray_config_get,
            aidog_core::platform_cmd::platform::tray_config_set,
            aidog_core::platform_cmd::platform::tray_today_stats,
            aidog_core::platform_cmd::platform::tray_peak_status,
            aidog_core::platform_cmd::stats::stats_query_batch,
            aidog_core::popover::popover_data,
            aidog_core::popover::popover_config_get,
            aidog_core::popover::popover_config_set,
            aidog_core::popover::popover_platform_today,
            // 票 I20：Flutter 壳专用（Tauri 壳同进程直调 collect_state）。两张表必须同一批命令。
            aidog_core::menubar_state::menu_bar_state,
            // Group
            aidog_core::platform_cmd::group::group_create,
            aidog_core::platform_cmd::group::group_list,
            aidog_core::platform_cmd::group::group_get,
            aidog_core::platform_cmd::group::group_update,
            aidog_core::platform_cmd::group::group_delete,
            aidog_core::platform_cmd::group::group_set_default,
            aidog_core::platform_cmd::group::group_set_purpose,
            // GroupPlatform
            aidog_core::platform_cmd::group::group_set_platforms,
            aidog_core::platform_cmd::group::group_get_platforms,
            // Aggregate
            aidog_core::platform_cmd::group::group_detail,
            aidog_core::platform_cmd::group::group_detail_list,
            aidog_core::platform_cmd::group::group_detail_list_paged,
            aidog_core::platform_cmd::group::group_reorder,
            aidog_core::platform_cmd::group::group_platform_reorder,
            aidog_core::platform_cmd::group::group_platform_set_level_priority,
            aidog_core::platform_cmd::group::group_platform_move,
            // UI 态持久化（_ui_* extra 键）
            aidog_core::platform_cmd::ui_extra::set_ui_extra,
            // Proxy
            aidog_core::proxy_cmd::proxy::proxy_start,
            aidog_core::proxy_cmd::proxy::proxy_stop,
            aidog_core::proxy_cmd::proxy::proxy_status,
            aidog_core::proxy_cmd::proxy::proxy_get_settings,
            aidog_core::proxy_cmd::proxy::proxy_set_autostart,
            aidog_core::proxy_cmd::proxy::proxy_set_bind_lan,
            // 管理接口开关与可选凭据（ADR 0010）。
            aidog_core::kernel_settings::kernel_settings_get,
            aidog_core::kernel_settings::kernel_settings_set,
            aidog_core::kernel_settings::api_call_log_list,
            aidog_core::proxy_cmd::search::search_searx_instances,
            aidog_core::proxy_cmd::search::search_searx_test,
            aidog_core::proxy_cmd::search::search_sources,
            aidog_core::proxy_cmd::search::search_source_stats,
            aidog_core::mcp_tools::mcp_tools_settings_get,
            aidog_core::proxy_cmd::tool_log::tool_log_list,
            aidog_core::proxy_cmd::tool_log::tool_log_get,
            aidog_core::proxy_cmd::tool_log::tool_log_stats,
            aidog_core::proxy_cmd::tool_log::tool_log_retention_get,
            aidog_core::proxy_cmd::tool_log::tool_log_retention_set,
            aidog_core::kernel_settings::api_test_send,
            aidog_core::display_currency::display_currency_get,
            aidog_core::display_currency::display_currency_set,
            aidog_core::display_currency::balance_currency_map,
            aidog_core::proxy_cmd::proxy::app_set_autolaunch,
            aidog_core::proxy_cmd::proxy::app_get_autolaunch,
            aidog_core::proxy_cmd::proxy::app_set_silent_launch,
            // Proxy Client Settings
            aidog_core::proxy_cmd::proxy::proxy_client_get_settings,
            aidog_core::proxy_cmd::proxy::proxy_client_set_settings,
            // 隐私脱敏设置 + 试一试预览（票 04）
            // Config Export
            aidog_core::sync_settings::export_claude_config,
            aidog_core::ai_tools_cmd::agent_config::agent_config_uninstall,
            aidog_core::ai_tools_cmd::profile::profile_save,
            aidog_core::ai_tools_cmd::profile::profile_apply,
            aidog_core::ai_tools_cmd::profile::profile_list,
            aidog_core::ai_tools_cmd::profile::profile_delete,
            aidog_core::sync_settings::sync_group_settings,
            aidog_core::sync_settings::get_managed_paths,
            // Proxy Logs
            aidog_core::proxy_cmd::proxy_log::proxy_log_list,
            aidog_core::proxy_cmd::proxy_log::proxy_log_list_filtered,
            aidog_core::proxy_cmd::proxy_log::proxy_log_count_filtered,
            aidog_core::proxy_cmd::ui_data::proxy_status_detail,
            aidog_core::proxy_cmd::ui_data::daily_budget_get,
            aidog_core::proxy_cmd::ui_data::daily_budget_set,
            aidog_core::proxy_cmd::ui_data::quota_overview,
            aidog_core::proxy_cmd::ui_data::platform_live_all,
            aidog_core::proxy_cmd::ui_data::alerts_summary,
            aidog_core::proxy_cmd::ui_data::proxy_log_count_by_status,
            aidog_core::proxy_cmd::ui_data::proxy_log_distinct_clients,
            aidog_core::proxy_cmd::proxy_log::proxy_log_distinct_models,
            aidog_core::proxy_cmd::proxy_log::proxy_log_get,
            aidog_core::proxy_cmd::proxy_log::proxy_log_clear,
            aidog_core::proxy_cmd::proxy_log::proxy_log_count,
            aidog_core::proxy_cmd::proxy_log::proxy_log_settings_get,
            aidog_core::proxy_cmd::proxy_log::proxy_log_settings_set,
            aidog_core::proxy_cmd::proxy_log::proxy_log_cleanup_expired,
            aidog_core::proxy_cmd::proxy_log::proxy_log_cleanup_estimate,
            // Request Logs (test/quota page)
            aidog_core::proxy_cmd::proxy_log::request_log_list,
            aidog_core::proxy_cmd::proxy_log::request_log_count,
            aidog_core::proxy_cmd::proxy_log::request_log_count_by_kind,
            aidog_core::proxy_cmd::proxy_log::request_log_get,
            // Stats aggregation settings + rebuild
            aidog_core::platform_cmd::stats::stats_settings_get,
            aidog_core::platform_cmd::stats::stats_settings_set,
            aidog_core::platform_cmd::stats::stats_rebuild_from_logs,
            // DB Maintenance (Tier 1: VACUUM reclaim)
            aidog_backup::commands::db_compact,
            // Proxy Timeout
            aidog_core::proxy_cmd::proxy_timeout::proxy_timeout_get,
            aidog_core::proxy_cmd::proxy_timeout::proxy_timeout_set,
            // 会话一键继续（日志统计-会话列表）：终端开 claude --resume
            aidog_core::proxy_cmd::session_cmd::session_open_terminal,
            aidog_core::proxy_cmd::session_cmd::session_resume,
            // 换客户端继续（扩展-会话页 票 10）
            aidog_core::client_usage_cmd::carry::session_carry,
            aidog_core::client_usage_cmd::carry::session_installed_clients,
            // Middleware Rule Engine (C1)
            aidog_core::proxy_cmd::middleware::middleware_list_rules,
            aidog_core::proxy_cmd::middleware::middleware_create_rule,
            aidog_core::proxy_cmd::middleware::middleware_update_rule,
            aidog_core::proxy_cmd::middleware::middleware_delete_rule,
            aidog_core::proxy_cmd::middleware::middleware_reset_rule,
            aidog_core::proxy_cmd::redaction::middleware_redaction_list,
            aidog_core::proxy_cmd::redaction::middleware_redaction_transform,
            aidog_core::proxy_cmd::middleware::middleware_budget_status,
            aidog_core::proxy_cmd::middleware::middleware_settings_get,
            aidog_core::proxy_cmd::middleware::middleware_try,
            aidog_core::proxy_cmd::middleware::middleware_stats,
            aidog_core::proxy_cmd::middleware::middleware_rule_hits,
            aidog_core::proxy_cmd::middleware::middleware_settings_set,
            aidog_core::system_cmd::scheduling::scheduling_settings_get,
            aidog_core::system_cmd::scheduling::scheduling_settings_set,
            // Notification (N1)
            aidog_core::system_cmd::notification::notification_settings_get,
            aidog_core::system_cmd::notification::notification_settings_set,
            aidog_core::system_cmd::notification::notification_inbox_list,
            aidog_core::system_cmd::notification::notification_clear,
            aidog_core::system_cmd::notification::notification_mark_read,
            aidog_core::system_cmd::notification::notification_unread_count,
            aidog_core::system_cmd::notification::notification_delivery_stats,
            aidog_core::system_cmd::notification::notification_test,
            aidog_core::system_cmd::notification::notification_test_channel,
            aidog_core::system_cmd::notification::notification_rule_validate,
            aidog_core::system_cmd::notification::notification_delivery_list,
            aidog_core::system_cmd::notification::notification_test_tts,
            aidog_core::system_cmd::notification::notification_test_popup,
            aidog_core::system_cmd::notification::notification_test_beep,
            // Notification Hook Integration (N2)
            aidog_core::hooks::inject_hooks,
            aidog_core::hooks::remove_hooks,
            aidog_core::hooks::get_default_hooks_enabled,
            aidog_core::hooks::set_default_hooks_enabled,
            aidog_core::hooks::build_notify_hooks_fragment,
            // 脚本执行器（uv / python3）
            aidog_core::ai_tools_cmd::script_executor::check_uv,
            aidog_core::ai_tools_cmd::script_executor::install_uv,
            aidog_core::ai_tools_cmd::script_executor::set_script_executor,
            // Skills 管理
            aidog_core::ai_tools_cmd::skills::skills_check_env,
            aidog_core::ai_tools_cmd::skills::skills_browse_catalog,
            aidog_core::ai_tools_cmd::skills::skills_search,
            aidog_core::ai_tools_cmd::skills::skills_list_installed,
            aidog_core::ai_tools_cmd::skills::skills_list_refresh,
            aidog_core::ai_tools_cmd::skills::skills_enable,
            aidog_core::ai_tools_cmd::skills::skills_install,
            aidog_core::ai_tools_cmd::skills::skill_detail,
            aidog_core::ai_tools_cmd::skills::skill_read_file,
            aidog_core::ai_tools_cmd::skills::skills_disable,
            aidog_core::ai_tools_cmd::skills::skills_update,
            aidog_core::ai_tools_cmd::skills::skills_check_updates,
            aidog_core::ai_tools_cmd::skills::skills_uninstall_all,
            aidog_core::ai_tools_cmd::skills::skills_uninstall,
            aidog_core::ai_tools_cmd::skills::skills_install_batch,
            aidog_core::ai_tools_cmd::skills::skills_uninstall_batch,
            aidog_core::ai_tools_cmd::skills::skills_align_agents,
            aidog_core::ai_tools_cmd::skills::skills_enable_all,
            // MCP 管理
            aidog_core::ai_tools_cmd::mcp::mcp_list,
            aidog_core::ai_tools_cmd::mcp::mcp_scan,
            aidog_core::ai_tools_cmd::mcp::mcp_import,
            aidog_core::ai_tools_cmd::mcp::mcp_import_json,
            aidog_core::ai_tools_cmd::mcp::mcp_set_agent,
            aidog_core::ai_tools_cmd::mcp::mcp_delete,
            aidog_core::ai_tools_cmd::mcp::mcp_update,
            aidog_core::ai_tools_cmd::mcp::mcp_add,
            aidog_core::ai_tools_cmd::mcp::mcp_resync,
            aidog_core::ai_tools_cmd::mcp::mcp_sync_status,
            aidog_core::ai_tools_cmd::mcp::mcp_set_description,
            aidog_core::ai_tools_cmd::mcp::mcp_share_export,
            aidog_core::ai_tools_cmd::mcp::mcp_self_install,
            aidog_core::ai_tools_cmd::mcp::mcp_recommended_list,
            // 导入导出子系统
            aidog_backup::commands::export_to_file,
            aidog_backup::commands::export_preview,
            aidog_backup::commands::backup_settings_get,
            aidog_backup::commands::backup_settings_set,
            aidog_backup::commands::backup_run_now,
            aidog_backup::commands::import_read_file,
            aidog_backup::commands::import_apply,
            aidog_backup::commands::ccswitch_detect,
            aidog_backup::commands::ccswitch_read,
            aidog_backup::commands::ccswitch_import,
            aidog_backup::commands::sub2api_parse,
            aidog_backup::commands::sub2api_read_file,
            aidog_backup::commands::sub2api_import,
            // App Logging
            aidog_core::system_cmd::app_log::app_log_settings_get,
            aidog_core::system_cmd::app_log::app_log_settings_set,
            aidog_core::system_cmd::app_log::app_log_frontend,
            // Auto-update toggle (gates startup daily check; manual button unaffected)
            aidog_core::system_cmd::auto_update::get_auto_update_enabled,
            aidog_core::system_cmd::overview::settings_overview,
            aidog_core::system_cmd::overview::update_settings_get,
            aidog_core::system_cmd::auto_update::set_auto_update_enabled,
            // 更新收尾（票 04）：确认重启后置排空态、等在途清零再重启进新版
            crate::update_relaunch::update_begin_drain,
            crate::update_relaunch::update_abort_drain,
            crate::update_relaunch::update_relaunch_when_drained,
            aidog_core::workbench::workbench_enabled_get,
            aidog_core::workbench::workbench_enabled_set,
            // CC / Codex integration toggles
            aidog_core::ai_tools_cmd::coding_tools::coding_tools_settings_get,
            aidog_core::ai_tools_cmd::coding_tools::coding_tools_settings_set,
            // Subagents (扩展 → 子代理)
            aidog_core::ai_tools_cmd::subagents::subagents_list,
            aidog_core::ai_tools_cmd::subagents::subagents_save,
            aidog_core::ai_tools_cmd::subagents::subagents_delete,
            aidog_core::ai_tools_cmd::subagents::subagents_import,
            aidog_core::ai_tools_cmd::subagents::subagents_import_preview,
            // Context compression (扩展 → 上下文压缩：RTK / sqz)
            aidog_core::ai_tools_cmd::context_compress::context_compress_status,
            aidog_core::ai_tools_cmd::context_compress::context_compress_install,
            aidog_core::ai_tools_cmd::context_compress::context_compress_rtk_set,
            aidog_core::ai_tools_cmd::context_compress::context_compress_rtk_set_client,
            aidog_core::ai_tools_cmd::context_compress::context_compress_sqz_set,
            aidog_core::ai_tools_cmd::context_compress::context_compress_stats,
            aidog_core::ai_tools_cmd::context_compress::context_compress_stats_cached,
            aidog_core::ai_tools_cmd::context_compress::context_mode_sessions,
            // Plugins (扩展 → 插件管理：Claude Code 原生插件 + Codex 插件 CLI)
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_list,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_probe,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_install,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_set,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_set_agents,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_remove,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_update,
            aidog_core::ai_tools_cmd::plugin_bundle::plugins_bundle_check_updates,
            aidog_core::ai_tools_cmd::plugins::plugins_codex_list,
            aidog_core::ai_tools_cmd::plugins::plugins_codex_add,
            aidog_core::ai_tools_cmd::plugins::plugins_codex_remove,
            aidog_core::ai_tools_cmd::plugins::plugins_codex_marketplace_add,
            aidog_core::ai_tools_cmd::plugins::plugins_codex_marketplace_remove,
            aidog_core::ai_tools_cmd::variables::variables_save,
            aidog_core::ai_tools_cmd::variables::variables_history,
            // Settings
            aidog_core::system_cmd::fs_autocomplete::fs_autocomplete,
            aidog_core::settings::settings_get,
            aidog_core::settings::settings_set,
            aidog_core::settings::settings_delete,
            aidog_core::settings::custom_slot_usage_count,
            aidog_core::settings::custom_slot_purge,
            aidog_core::settings::settings_list,
            aidog_core::settings::preview_statusline_script,
            aidog_core::settings::read_claude_code_settings,
            aidog_core::settings::claude_output_styles_list,
            aidog_core::presets::settings_preset_list,
            // Codex Config
            aidog_core::gateway::codex::codex_config_read,
            aidog_core::gateway::codex::codex_config_write,
            aidog_core::gateway::codex::codex_config_path,
            // pi Config
            aidog_core::gateway::pi::pi_models_path,
            aidog_core::gateway::pi::pi_settings_read,
            aidog_core::gateway::pi::pi_settings_write,
            // Statistics
            aidog_core::platform_cmd::stats::stats_query,
            aidog_core::platform_cmd::stats::scatter_histogram,
            aidog_core::platform_cmd::stats::quota_snapshots,
            aidog_core::ai_tools_cmd::model_test::model_test,
            aidog_core::ai_tools_cmd::model_test::image_test,
            // Platform Usage
            aidog_core::proxy_cmd::proxy_log::platform_usage_stats,
            aidog_core::proxy_cmd::proxy_log::group_usage_stats,
            aidog_core::proxy_cmd::proxy_log::all_group_usage_stats,
            aidog_core::proxy_cmd::proxy_log::group_last_requests,
            aidog_core::proxy_cmd::proxy_log::group_latest_routing,
            aidog_core::proxy_cmd::proxy_log::session_stats,
            aidog_core::proxy_cmd::proxy_log::group_daily_usage,
            aidog_core::proxy_cmd::proxy_log::stats_flow_breakdown,
            aidog_core::proxy_cmd::proxy_log::all_platform_usage_stats,
            aidog_core::proxy_cmd::proxy_log::get_last_test_result,
            aidog_core::proxy_cmd::proxy_log::platform_usage_series,
            aidog_core::proxy_cmd::proxy_log::platform_model_distribution,
            aidog_core::proxy_cmd::proxy_log::platform_health_detail,
            aidog_core::proxy_cmd::proxy_log::platform_quota_window_levels,
            aidog_core::proxy_cmd::proxy_log::platform_rate_occupancy,
            // Platform Quota
            aidog_core::platform_cmd::quota::platform_magpie_quota_names,
            aidog_core::platform_cmd::quota::platform_quota_tier_snapshots,
            aidog_core::platform_cmd::quota::platform_query_quota,
            aidog_core::platform_cmd::quota::platform_query_quota_newapi,
            aidog_core::platform_cmd::quota::platform_query_quota_devin,
            aidog_core::platform_cmd::platform::platform_reorder,
            aidog_core::platform_cmd::platform::platform_error_status,
            // Model Prices
            aidog_core::platform_cmd::price::price_sync_settings_get,
            aidog_core::platform_cmd::price::price_sync_settings_set,
            aidog_core::platform_cmd::model_entry::model_entry_list,
            aidog_core::platform_cmd::model_entry::model_entry_get,
            aidog_core::platform_cmd::model_entry::model_info_snapshot,
            aidog_core::platform_cmd::model_entry::model_prices_resolve,
            // About
            aidog_core::system_cmd::about::about_info,
            aidog_core::system_cmd::about::db_master_key_reveal,
            // CLI 工具环境（Claude Code / Codex 版本 / 安装 / 升级 / 冲突诊断）
            aidog_core::cli_env::cli_check_versions,
            aidog_core::cli_env::cli_install,
            aidog_core::cli_env::cli_upgrade,
            aidog_core::cli_env::cli_diagnose_conflicts,
            aidog_core::cli_env::cli_check_updates,
            aidog_core::cli_env::agent_update_check,
            aidog_core::cli_env::agent_update_apply,
            // Platform defaults JSON（内置 const，无远端同步）
            aidog_core::defaults::get_defaults_json,
            aidog_core::defaults::holiday_calendar_list,
            aidog_core::defaults::holiday_calendar_get,
            aidog_core::defaults::get_protocol_logo_path,
            aidog_core::defaults::get_protocol_logo_data_url,
            aidog_core::defaults::sync_protocol_logo,
            // Client types JSON（内置 const）
            aidog_core::defaults::get_client_types_json,
            aidog_core::client_vocab::get_client_vocab,
            // 客户端本地会话用量（issue #65 票 02）
            aidog_core::client_usage_cmd::client_usage_consent_get,
            aidog_core::client_usage_cmd::client_usage_consent_set,
            aidog_core::client_usage_cmd::client_usage_status,
            aidog_core::client_usage_cmd::client_usage_summary,
            aidog_core::client_usage_cmd::client_usage_trend,
            aidog_core::client_usage_cmd::client_usage_by_model,
            aidog_core::client_usage_cmd::client_usage_sessions,
            aidog_core::client_usage_cmd::client_usage_session_detail,
            aidog_core::client_usage_cmd::client_usage_session_hide,
            aidog_core::client_usage_cmd::client_usage_session_unhide,
            aidog_core::client_usage_cmd::client_usage_hidden_sessions,
            aidog_core::client_usage_cmd::client_usage_hidden_count,
            aidog_core::client_usage_cmd::state::client_usage_session_states,
            aidog_core::client_usage_cmd::client_usage_refresh,
            aidog_core::client_usage_cmd::client_usage_retention_get,
            aidog_core::client_usage_cmd::client_usage_retention_set,
            aidog_core::client_usage_cmd::client_usage_transcript_consent_get,
            aidog_core::client_usage_cmd::client_usage_transcript_consent_set,
            // 计费预计算票 11：事前花费模拟器
            aidog_core::proxy_cmd::cost_simulator::simulator_est_cost,
        ])
        .build(tauri::generate_context!())
        .expect("error while building tauri application")
        .run(|app, event| {
            match &event {
                // 最后一个窗口销毁也会触发 code=None 的 ExitRequested；界面已不在时那是进托盘常驻，拦下。
                tauri::RunEvent::ExitRequested { code, api, .. } => {
                    if crate::ui_window::should_prevent_exit(*code) {
                        api.prevent_exit();
                    } else {
                        crate::ui_window::mark_exiting();
                    }
                }
                tauri::RunEvent::Exit => crate::ui_window::mark_exiting(),
                _ => {}
            }
            #[cfg(target_os = "macos")]
            if let tauri::RunEvent::Reopen { .. } = event {
                crate::ui_window::on_reopen(app);
            }
            #[cfg(not(target_os = "macos"))]
            let _ = app;
        });
}
