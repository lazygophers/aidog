// scheduling.ts — 从 services/api.ts 拆出（arch-redesign）；纯移动，零逻辑变更。

import { invoke } from "../transport";
import type { MiddlewareRule, CreateMiddlewareRule, UpdateMiddlewareRule, MiddlewareSettings, MiddlewareBudgetStatus, MiddlewareTryResult, MiddlewareStats, MiddlewareRuleHit, SchedulingBreakerSettings } from "./types";

export type RedactionPage = {
  mappings: { id: number; placeholder: string; original: string; last_used_at: number; expires_at: number }[];
  fixed_events: { rule_name: string; matched_at: number }[];
  has_more: boolean;
};

export const middlewareApi = {
  redactionList: (offset: number) => invoke<RedactionPage>("middleware_redaction_list", { input: { offset } }),
  redactionTransform: (text: string, direction: "mask" | "restore") =>
    invoke<{ output: string; matched_id: number | null }>("middleware_redaction_transform", { input: { text, direction } }),
  /** 列出全部规则（后端按 priority 升序、id 升序）。 */
  listRules: () => invoke<MiddlewareRule[]>("middleware_list_rules"),
  /** 创建规则，返回新规则；后端写库后自动 reload 引擎缓存。 */
  createRule: (input: CreateMiddlewareRule) =>
    invoke<MiddlewareRule>("middleware_create_rule", { input }),
  /** 全量更新规则，返回更新后规则；写库后自动 reload。 */
  updateRule: (input: UpdateMiddlewareRule) =>
    invoke<MiddlewareRule>("middleware_update_rule", { input }),
  /** 删除规则；写库后自动 reload。 */
  deleteRule: (id: number) => invoke<void>("middleware_delete_rule", { id }),
  /** 「还原默认」（内置规则）：内容与启停回内置规格值、清除修改标记；写库后自动 reload。 */
  resetRule: (id: number) => invoke<MiddlewareRule>("middleware_reset_rule", { id }),
  /** 票 06：各预算闸门规则本自然月的已用 / 剩余额度（无 budget_gate 规则 → 空数组）。 */
  budgetStatus: () => invoke<MiddlewareBudgetStatus[]>("middleware_budget_status"),
  /** 读取中间件总设置（无配置 → 默认 enabled=true）。 */
  getSettings: () => invoke<MiddlewareSettings>("middleware_settings_get"),
  /** 保存中间件总设置。 */
  setSettings: (settings: MiddlewareSettings) =>
    invoke<void>("middleware_settings_set", { settings }),
  /** 试一试：样例文本按当前启用的全部请求侧规则依次执行（与转发同一引擎），返回替换后文本 / 命中规则名 / 还原后文本。 */
  tryRun: (text: string) => invoke<MiddlewareTryResult>("middleware_try", { text }),
  /** 本月命中 / 拦截 / 有效占位符读数。 */
  stats: () => invoke<MiddlewareStats>("middleware_stats"),
  /** 各规则本月命中数（没命中过的规则不在列表里）。 */
  ruleHits: () => invoke<MiddlewareRuleHit[]>("middleware_rule_hits"),
};

// ─── Scheduling & Breaker Settings ─────────────────────────
// 字段名与 Rust serde（src-tauri/src/gateway/models.rs SchedulingBreakerSettings）一致。
// Platform 的 breaker_* 字段为 0 时继承本结构对应默认值（5/1800/2）。

/** 全局调度 + 熔断默认设置（settings scope=scheduling）。 */


export const schedulingApi = {
  /** 读取全局调度+熔断设置（无配置 → 默认 5/1800/2，load_balance，enabled=true）。 */
  getSettings: () => invoke<SchedulingBreakerSettings>("scheduling_settings_get"),
  /** 保存全局调度+熔断设置。 */
  setSettings: (settings: SchedulingBreakerSettings) =>
    invoke<void>("scheduling_settings_set", { settings }),
};

// ─── Notification（N1 — 系统通知模块；契约冻结，N3 消费）────
// 字段名与 Rust serde（src-tauri/src/gateway/models.rs / notification.rs）一致。

/** 通知类型（serde snake_case）。3 类型：task_complete / waiting_input / error。 */

