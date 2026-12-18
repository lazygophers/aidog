// proxy.ts — 从 services/api.ts 拆出（arch-redesign）；纯移动，零逻辑变更。

import { invoke } from "../transport";
import { listen, type UnlistenFn } from "../transport";
import type { ProxyStatusDetail, ProxyLogStatusCounts, ProxySettings, ProxyStartError, ProxyClientSettings, RequestLogSummary, RequestLogFilter, RequestLogKindCount, ProxyLogPage, ProxyLogDetail, ProxyLogSettings, ProxyTimeoutSettings, ProxyLogFilter, CleanupEstimate } from "./types";

// proxy_start 失败时 invoke() 以 ProxyStartError 结构体（非纯字符串）reject（Rust 侧
// serde 序列化的 struct，Tauri 原样传回 JS）。类型守卫供调用方判别 kind，别用字符串匹配。
export function isProxyStartError(e: unknown): e is ProxyStartError {
  return typeof e === "object" && e !== null && "kind" in e && "port" in e;
}

// ─── Proxy API ─────────────────────────────────────────────

export const proxyApi = {
  start: (port: number) => invoke<string>("proxy_start", { port }),
  stop: () => invoke<void>("proxy_stop"),
  status: () => invoke<boolean>("proxy_status"),
  /** 运行态 + 实际端口 + 启动时刻（unix ms，已运行时长前端算）；`status()` 的 bool 形态保持不变。 */
  statusDetail: () => invoke<ProxyStatusDetail>("proxy_status_detail"),
  getSettings: () => invoke<ProxySettings>("proxy_get_settings"),
  setAutostart: (enabled: boolean) =>
    invoke<void>("proxy_set_autostart", { enabled }),
  setBindLan: (enabled: boolean) =>
    invoke<void>("proxy_set_bind_lan", { enabled }),
  setAutolaunch: (enabled: boolean) =>
    invoke<void>("app_set_autolaunch", { enabled }),
  getAutolaunch: () => invoke<boolean>("app_get_autolaunch"),
  setSilentLaunch: (enabled: boolean) =>
    invoke<void>("app_set_silent_launch", { enabled }),
  getProxyClientSettings: () => invoke<ProxyClientSettings>("proxy_client_get_settings"),
  setProxyClientSettings: (settings: ProxyClientSettings) =>
    invoke<void>("proxy_client_set_settings", { settings }),
};

// ─── Claude Code Config Export ─────────────────────────────



// ─── Proxy Log API ─────────────────────────────────────────

export const proxyLogApi = {
  // logs-query-ipc-slimming s2：不再返精确总数，改 has_more 探测（LIMIT limit+1 由 Rust 侧截断）。
  listFiltered: (filter: ProxyLogFilter, limit = 50, offset = 0) =>
    invoke<ProxyLogPage>("proxy_log_list_filtered", { filter, limit, offset }),
  get: (id: string) =>
    invoke<ProxyLogDetail | null>("proxy_log_get", { id }),
  clear: () => invoke<void>("proxy_log_clear"),
  cleanupExpired: () => invoke<void>("proxy_log_cleanup_expired"),
  // 只读预估：超期行数 + 这些行 body 字节总和 + log.db 当前大小。手动清理前展示给用户。
  cleanupEstimate: () => invoke<CleanupEstimate>("proxy_log_cleanup_estimate"),
  count: () => invoke<number>("proxy_log_count"),
  countFiltered: (filter: ProxyLogFilter) =>
    invoke<number>("proxy_log_count_filtered", { filter }),
  // logs-query-ipc-slimming s4：model 下拉选项直取 DISTINCT，替代拉整页日志前端去重。
  // actual=true → actual_model 列，false → model 列（请求模型 / 实际模型两个下拉各取一列）。
  distinctModels: (filter: ProxyLogFilter, actual: boolean, limit = 200) =>
    invoke<string[]>("proxy_log_distinct_models", { filter, actual, limit }),
  /** 页头「成功 N / 失败 N / 总数」：忽略 filter.status，其余筛选相同。 */
  countByStatus: (filter: ProxyLogFilter) =>
    invoke<ProxyLogStatusCounts>("proxy_log_count_by_status", { filter }),
  /** 「客户端」筛选下拉候选：当前筛选下近期出现过的客户端码（去重升序）。 */
  distinctClients: (filter: ProxyLogFilter) =>
    invoke<string[]>("proxy_log_distinct_clients", { filter }),
  getSettings: () =>
    invoke<ProxyLogSettings>("proxy_log_settings_get"),
  setSettings: (settings: ProxyLogSettings) =>
    invoke<void>("proxy_log_settings_set", { settings }),
};

// ─── Request Log API (test/quota/fetch-models/probe 页，独立表 request_log) ───────────
// 与代理日志（proxy_log）互不相干：无模型 / token；详情复用 ProxyLogDetail 形状（缺失字段为默认值）。

export const requestLogApi = {
  list: (filter?: RequestLogFilter, limit = 50, offset = 0) =>
    invoke<RequestLogSummary[]>("request_log_list", { filter: filter ?? {}, limit, offset }),
  count: (filter?: RequestLogFilter) =>
    invoke<number>("request_log_count", { filter: filter ?? {} }),
  /** 按 kind 计数（忽略 filter.kind，其余筛选照常），数量降序；kind 取值 test / quota / fetch-models / probe。 */
  countByKind: (filter?: RequestLogFilter) =>
    invoke<RequestLogKindCount[]>("request_log_count_by_kind", { filter: filter ?? {} }),
  get: (id: string) => invoke<ProxyLogDetail | null>("request_log_get", { id }),
};

// ─── Proxy Timeout API ──────────────────────────────────────



// ─── Proxy Timeout API ──────────────────────────────────────

export const proxyTimeoutApi = {
  get: () => invoke<ProxyTimeoutSettings>("proxy_timeout_get"),
  set: (settings: ProxyTimeoutSettings) =>
    invoke<void>("proxy_timeout_set", { settings }),
};

// ─── Builtin Tool Compat Global Switch ──────────────────────
// 全局总开关（scope "proxy" / key "builtin_tool_compat"），与平台级 platform.extra.
// builtin_tool_compat.enabled AND 关系，两层默认均 false。走通用 settings_get/set：
// settings_set 内部自动 refresh_proxy_settings_cache，代理热路径立即生效。

export const builtinToolCompatGlobalApi = {
  get: () =>
    invoke<{ enabled: boolean } | null>("settings_get", { scope: "proxy", key: "builtin_tool_compat" }),
  set: (enabled: boolean) =>
    invoke<void>("settings_set", { input: { scope: "proxy", key: "builtin_tool_compat", value: { enabled } } }),
};

// ─── Middleware Rule Engine API (C1 契约冻结点) ─────────────
// 字段名与 Rust serde（src-tauri/src/gateway/models.rs MiddlewareRule/MiddlewareSettings
// + 枚举 RuleType/RuleScope/MatchType/RuleAction）严格 snake_case 一致。
// 契约由 C1 冻结，C5(UI) 仅消费不改。设计见 design.md。
// 注：熔断器已移出中间件层（归 group 独立 task），MiddlewareSettings 不含 breaker。

/** 规则类型（8 类中间件能力）。 */


export const PROXY_LOG_UPDATED = "proxy-log-updated";

// ─── proxy-log-updated hub (single shared listen per JS context) ────────
// ponytail: 1 underlying Tauri listen() per webview, fan-out to N subscribers.
// Previously each page called listen() separately (7 concurrent listeners in
// main window). Each webview has its own JS context → its own module state:
// main window = 1 listener for all pages; popover window = 1 for its own.
// Subscribers carry their own debounce; hub just fans out the raw event with
// platform_id (Rust emit payload = platform_id number).
type ProxyLogSubscriber = (platformId: number | null) => void;
const proxyLogSubscribers = new Set<ProxyLogSubscriber>();
let proxyLogListenPromise: Promise<UnlistenFn> | null = null;

function ensureProxyLogListener(): Promise<UnlistenFn> {
  if (!proxyLogListenPromise) {
    proxyLogListenPromise = listen(PROXY_LOG_UPDATED, (event) => {
      const pid = typeof event.payload === "number" ? event.payload : null;
      proxyLogSubscribers.forEach((cb) => {
        try { cb(pid); } catch (e) { console.error(e); }
      });
    });
  }
  return proxyLogListenPromise;
}

/**
 * 监听 proxy-log-updated（共享单 listener），debounce 合并突发后调 callback。
 * 返回 cleanup 函数：清 timer + 注销 subscriber，供 useEffect cleanup 使用。
 */
export function onProxyLogUpdated(callback: (platformId?: number | null) => void, debounceMs = 500): () => void {
  let timer: ReturnType<typeof setTimeout> | null = null;
  let pendingWhileHidden = false;
  // 当前防抖窗口内的平台：全是同一平台 → 该 id；混合或 payload 无效 → null；窗口内无事件 → undefined
  let windowPid: number | null | undefined;
  const wrapped: ProxyLogSubscriber = (pid) => {
    if (document.hidden) { pendingWhileHidden = true; return; }
    pendingWhileHidden = false;
    windowPid = windowPid === undefined || windowPid === pid ? pid : null;
    if (timer) clearTimeout(timer);
    timer = setTimeout(() => { const p = windowPid ?? null; windowPid = undefined; callback(p); }, debounceMs);
  };
  // 隐藏期间积累的变化在恢复可见时补拉一次：callback 触发的 reload 拉当下数据，最终一致。
  const onVisible = () => {
    if (!document.hidden && pendingWhileHidden) {
      pendingWhileHidden = false;
      callback();
    }
  };
  document.addEventListener("visibilitychange", onVisible);
  proxyLogSubscribers.add(wrapped);
  ensureProxyLogListener().catch((e) => console.error(e));
  return () => {
    proxyLogSubscribers.delete(wrapped);
    document.removeEventListener("visibilitychange", onVisible);
    if (timer) clearTimeout(timer);
  };
}

// ─── Skills API ────────────────────────────────────────────
// 字段名严格 snake_case，与 Rust gateway/skills.rs 模型一一对齐（cross-layer-rules）。

/** 目标 agent（决定 --agent 参数 + 本地配置目录）。 */

