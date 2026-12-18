import { useState, memo } from "react";
import { writeText } from "../../services/platform";
import { F } from "../../domains/shared/tokens";
import type { ProxyLogSummary, RequestLogSummary } from "../../services/api";
import type { TFunc } from "./types";
import { formatBytes, formatClockTime, formatDurationMs, formatMoney, formatNumber } from "../../utils/formatters";
import { JsonCodeEditor } from "../../components/shared";
import { Seg } from "../../components/stats/insight";
import { Button } from "@/components/ui/button";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

export const PAGE_SIZE_OPTIONS = [20, 50, 100] as const;

// radix Select 的 SelectItem value="" 会抛错 → 用 __none__ 哨兵映射回空值（= 不筛选）
const NONE = "__none__";

// ── 行内固定 style 提模块级常量（避免每行每次渲染重建对象，且让 LogRow memo 不被 inline 对象击穿）──
export const ROW_STYLE: React.CSSProperties = { cursor: "pointer" };
export const INLINE_FLEX_STYLE: React.CSSProperties = { display: "inline-flex", alignItems: "center", gap: 6 };
export const PLATFORM_NAME_STYLE: React.CSSProperties = { fontSize: F.small, color: "var(--text-secondary)" };
export const RETRY_BADGE_STYLE: React.CSSProperties = { fontSize: 14, padding: "1px 5px", background: "color-mix(in srgb, var(--color-warning) 16%, transparent)", color: "var(--color-warning)" };
export const MODEL_NAME_STYLE: React.CSSProperties = { fontWeight: 500, fontSize: F.small };
export const SSE_BADGE_STYLE: React.CSSProperties = { fontSize: 14, padding: "1px 5px", background: "var(--accent-subtle)", color: "var(--accent)" };
export const ACTION_BTN_STYLE: React.CSSProperties = { padding: 2 };
export const UA_CELL_STYLE: React.CSSProperties = { display: "inline-block", maxWidth: 180, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", verticalAlign: "bottom", fontSize: F.small, color: "var(--text-secondary)" };
export const GROUP_BADGE_STYLE: React.CSSProperties = { fontSize: 14 };

// ponytail: CopyButton 自管 copied state（不挤占父级 copied/copiedId），复用已 import 的 writeText + 现有 copy/check svg 对
const COPY_ICON_STYLE: React.CSSProperties = {
  position: "absolute", top: 4, right: 4, zIndex: 2,
  display: "inline-flex", alignItems: "center", justifyContent: "center",
  width: 24, height: 24, padding: 0,
  background: "color-mix(in srgb, var(--bg-surface) 70%, transparent)",
  border: "1px solid var(--border)", borderRadius: 6, cursor: "pointer",
  color: "var(--text-secondary)", opacity: 0.55, transition: "opacity 0.15s ease",
};

export function CopyButton({ text, title }: { text: string; title?: string }) {
  const [copied, setCopied] = useState(false);
  if (!text) return null;
  return (
    <Button
      type="button"
      variant="ghost"
      className="copy-btn"
      style={COPY_ICON_STYLE}
      title={title}
      onClick={async (e) => {
        e.stopPropagation();
        try {
          await writeText(text);
          setCopied(true);
          setTimeout(() => setCopied(false), 2000);
        } catch (err) { console.error(err); }
      }}
    >
      {copied ? (
        <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="var(--color-success)" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><path d="M2 7.5l3 3 7-7" /></svg>
      ) : (
        <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round"><rect x="4" y="4" width="8" height="8" rx="1" /><path d="M10 10v1.5a1 1 0 01-1 1h-6a1 1 0 01-1-1v-6a1 1 0 011-1H4.5" /></svg>
      )}
    </Button>
  );
}

export function MetaItem({ label, value, highlight, copyText, testId, t }: { label: string; value: string; highlight?: "ok" | "err"; copyText?: string; testId?: string; t?: TFunc }) {
  return (
    <div style={{ position: "relative" }}>
      <div style={{ fontSize: F.small, color: "var(--text-tertiary)", marginBottom: 2 }}>{label}</div>
      <div style={{
        fontSize: F.body, fontWeight: 600,
        color: highlight === "ok" ? "var(--color-success)" : highlight === "err" ? "var(--color-danger)" : "var(--text-primary)",
        paddingRight: copyText ? 24 : undefined,
        overflowWrap: "anywhere",
      }} data-testid={testId}>
        {value}
      </div>
      {copyText && copyText !== "-" && <CopyButton text={copyText} title={t?.("logs.copy", "Copy")} />}
    </div>
  );
}

/** 用户侧 / 上游侧分段切换，按 part 只渲染请求半边或响应半边（详情弹窗「请求」「响应」两个 tab 共用） */
export function RequestTabs({
  userTab, upstreamTab, part, t,
}: {
  userTab: { title: string; subtitle: string; protocol?: string; url?: string; statusCode?: number; reqHeaders: any; reqBody: any; respHeaders: any; respBody: any };
  upstreamTab: { title: string; subtitle: string; protocol?: string; url?: string; statusCode?: number; reqHeaders: any; reqBody: any; respHeaders: any; respBody: any };
  part: "request" | "response";
  t: TFunc;
}) {
  const [active, setActive] = useState<"user" | "upstream">("user");
  const tab = active === "user" ? userTab : upstreamTab;

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 12 }} data-testid={`request-tabs-${part}`}>
      <div style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
        <Seg
          value={active}
          onChange={setActive}
          options={[
            { id: "user" as const, label: <>{userTab.title}<span style={{ marginInlineStart: 6, color: "var(--muted-foreground)", fontWeight: 400 }}>{userTab.subtitle}</span></>, testId: "request-tab-user" },
            { id: "upstream" as const, label: <>{upstreamTab.title}<span style={{ marginInlineStart: 6, color: "var(--muted-foreground)", fontWeight: 400 }}>{upstreamTab.subtitle}</span></>, testId: "request-tab-upstream" },
          ]}
        />
        {tab.protocol && <span className="ins-tag mo">{tab.protocol}</span>}
        {part === "response" && tab.statusCode != null && tab.statusCode > 0 && (
          <span className={`ins-sc${tab.statusCode >= 200 && tab.statusCode < 300 ? "" : " e"}`}>{tab.statusCode}</span>
        )}
      </div>
      <RequestSectionContent {...tab} part={part} t={t} />
    </div>
  );
}

/** 请求 / 响应内容渲染（无折叠，纯内容） */
function RequestSectionContent({
  url, reqHeaders, reqBody, respHeaders, respBody, part, t,
}: {
  url?: string;
  reqHeaders: any;
  reqBody: any;
  respHeaders: any;
  respBody: any;
  part: "request" | "response";
  t: TFunc;
}) {
  const bodyStr = (v: any) => typeof v === "string" ? v : JSON.stringify(v, null, 2);
  // ponytail: 占位串（未捕获 / 流式未记录）不复制的判定基准 — 对比当前 locale 翻译后的占位文本
  const streamPlaceholder = t("logs.streamResponse", "(Stream response, content not recorded)");
  const isPlaceholder = (s: string) => !s || s === streamPlaceholder;
  const headersText = (h: any) => typeof h === "string" ? h : JSON.stringify(h, null, 2);
  const headersEmpty = (h: any) => !h || headersText(h) === "{}";
  const copyTitle = t("logs.copy", "Copy");
  const label = (text: string) => (
    <div style={{ fontSize: 14, fontWeight: 600, color: "var(--text-secondary)", marginBottom: 4 }}>{text}</div>
  );

  if (part === "request" ? !reqBody : !respBody) {
    return (
      <div style={{ fontSize: 14, color: "var(--text-tertiary)", fontStyle: "italic" }}>
        {t("logs.noUpstream", "(not captured)")}
      </div>
    );
  }

  // 2026-09-22：各块的 `maxHeight` 全部去掉，正文整段铺开，由详情面板那一层滚动承接。
  return (
    <>
      {part === "request" ? (
        <>
          {url && (
            <div>
              {label("URL")}
              <div style={{ position: "relative" }}>
                <pre className="code-block" style={{ wordBreak: "break-all", whiteSpace: "pre-wrap" }}>{url}</pre>
                <CopyButton text={url} title={copyTitle} />
              </div>
            </div>
          )}
          <div>
            {label(t("logs.requestHeaders", "Request Headers"))}
            <div style={{ position: "relative" }}>
              <JsonCodeEditor value={headersText(reqHeaders)} minHeight={60} />
              {!headersEmpty(reqHeaders) && <CopyButton text={headersText(reqHeaders)} title={copyTitle} />}
            </div>
          </div>
          <div>
            {label(t("logs.requestBody", "Request Body"))}
            <div style={{ position: "relative" }}>
              <JsonCodeEditor value={bodyStr(reqBody)} minHeight={60} />
              {!isPlaceholder(bodyStr(reqBody)) && <CopyButton text={bodyStr(reqBody)} title={copyTitle} />}
            </div>
          </div>
        </>
      ) : (
        <>
          <div>
            {label(t("logs.responseHeaders", "Response Headers"))}
            <div style={{ position: "relative" }}>
              <JsonCodeEditor value={headersText(respHeaders)} minHeight={60} />
              {!headersEmpty(respHeaders) && <CopyButton text={headersText(respHeaders)} title={copyTitle} />}
            </div>
          </div>
          <div>
            {label(t("logs.responseBody", "Response Body"))}
            <div style={{ position: "relative" }}>
              <JsonCodeEditor value={bodyStr(respBody)} minHeight={60} />
              {!isPlaceholder(bodyStr(respBody)) && <CopyButton text={bodyStr(respBody)} title={copyTitle} />}
            </div>
          </div>
        </>
      )}
    </>
  );
}

/** blocked_reason → 短标签（rate-limit-aware 票 04：被调度排除/拦截的行标记）。 */
export function blockedReasonLabel(reason: string, t: (k: string, d: string) => string): string {
  switch (reason) {
    case "rate_limit": return t("logs.blockedRateLimit", "Rate limited");
    case "peak": return t("logs.blockedPeak", "Peak disabled");
    case "quota_exhausted": return t("logs.blockedQuotaExhausted", "Quota exhausted");
    case "client_not_allowed": return t("logs.blockedClientNotAllowed", "Client not allowed");
    case "client_not_allowed_mixed": return t("logs.blockedClientNotAllowedMixed", "Client not allowed (mixed)");
    case "observe": return t("logs.blockedObserve", "Observed");
    case "image_variations_unsupported": return t("logs.blockedImageVariations", "Image variations not supported");
    default: return reason;
  }
}

/** 请求路径：完整 URL 只取 pathname，解析失败原样。 */
function pathOf(url: string): string {
  try { return new URL(url).pathname || url; } catch { return url; }
}

/**
 * 日志列表单行（J3 观测稿）：时间 / 状态 / 请求 / 模型 / 平台·分组 / 输入 Token / 费用 / 耗时。
 * React.memo + 稳定 props（platformName 传字符串、onOpen 传 useCallback）→ 轮询刷新时未变化的行不重渲染。
 * 费用 = 摘要行 est_cost；首字延迟 = ttfb_ms（>0 才显示副行）。
 */
interface LogRowProps {
  log: ProxyLogSummary;
  idx?: number;
  platformName: string;
  groupName: string;
  onOpen: (id: string, source?: HTMLElement | null) => void;
  onCopy?: (id: string) => void;
  /** 实时到达的新行：滑入动画（data-state="entering"） */
  entering?: boolean;
  t: TFunc;
}

type LogRowData = ProxyLogSummary & { est_cost?: number; ttfb_ms?: number };

export const LogRow = memo(function LogRow({ log: row, platformName, groupName, onOpen, entering, t }: LogRowProps) {
  const log = row as LogRowData;
  const tunnel = log.source_protocol === "http-connect";
  const ok = log.status_code >= 200 && log.status_code < 300;
  const flag = log.blocked_reason
    ? blockedReasonLabel(log.blocked_reason, t)
    : log.status_code === 499 ? t("logs.statusInterrupted", "Interrupted")
      : log.status_code === 429 ? t("logs.blockedRateLimit", "Rate limited") : "";
  const showRequestedModel = log.model && log.model !== log.actual_model;
  const cacheWriteTokens = log.cache_write_tokens ?? 0;
  const longCacheWriteTokens = log.cache_write_1h_tokens ?? 0;
  return (
    <tr className="row log-row" data-testid="log-row" data-state={entering ? "entering" : undefined} onClick={(e) => onOpen(log.id, e.currentTarget)}>
      <td className="num" style={{ color: "var(--ins-tx2)" }} title={new Date(log.created_at).toLocaleString()}>{formatClockTime(log.created_at)}</td>
      <td>
        <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
          <span className={`ins-sc${ok ? "" : log.status_code === 429 || log.status_code === 499 || log.status_code === 0 ? " w" : " e"}`} data-testid="log-row-status">
            {log.status_code === 0 ? t("logs.statusIncomplete", "Incomplete") : log.status_code}
          </span>
          {flag && <span className="ins-tag wr" title={log.blocked_reason ? `${t("logs.blockedBy", "Blocked")}: ${log.blocked_by} · ${log.blocked_reason}` : undefined}>{flag}</span>}
        </span>
      </td>
      {tunnel ? (
        <td colSpan={2}>
          <span className="mono" data-testid="log-row-tunnel-host">{log.request_url}</span>
          <span className="sub2" data-testid="log-row-bytes">↑{formatBytes(log.up_bytes)} ↓{formatBytes(log.down_bytes)}</span>
        </td>
      ) : (
        <>
          <td className="ell" style={{ maxWidth: 240 }}>
            <span className="mono" title={log.request_url || undefined}>{pathOf(log.request_url) || "-"}</span>
            <span className="sub2" title={log.user_agent || undefined} data-testid="log-row-ua">
              {log.client || log.user_agent || "-"} · {log.is_stream ? t("logs.streaming", "Streaming") : t("logs.nonStreaming", "Non-streaming")}
            </span>
          </td>
          <td className="ell" style={{ maxWidth: 260 }}>
            <span className="mono" data-testid="log-row-actual-model" title={log.actual_model || undefined}>
              {log.actual_model || (log.blocked_reason ? t("logs.notForwarded", "Not forwarded") : "-")}
            </span>
            {showRequestedModel && (
              <span className="sub2" title={log.model}>
                {t("logs.model", "Requested Model")} <bdi className="mono" data-testid="log-row-model">{log.model}</bdi>
              </span>
            )}
          </td>
        </>
      )}
      <td className="ell hide2" style={{ maxWidth: 220 }}>
        {platformName}
        <span className="sub2">
          {groupName || "-"}
          {log.retry_count > 0 && (
            <span className="ins-wr" style={{ fontWeight: 600 }} data-testid="log-row-attempts"> · {t("logs.attemptsN", "{{n}} attempts", { n: log.retry_count + 1 })}</span>
          )}
        </span>
      </td>
      <td className="r num" style={{ paddingBlock: 4 }}>
        <span data-testid="log-row-input-tokens">{!tunnel && <>{t("logs.inputTokens", "Input Tokens")} <bdi>{formatNumber(log.input_tokens)}</bdi></>}</span>
        <span className="sub2" data-testid="log-row-output-tokens">{!tunnel && <>{t("logs.outputTokens", "Output Tokens")} <bdi>{formatNumber(log.output_tokens)}</bdi></>}</span>
        {!tunnel && <>
          <span className="sub2" data-testid="log-row-cache-tokens">{t("logs.routing.cacheRead", "Cache read")} <bdi>{formatNumber(log.cache_tokens ?? 0)}</bdi></span>
          {cacheWriteTokens > 0 && <span className="sub2" data-testid="log-row-cache-write-tokens">{t("clientUsage.cacheWrite", "Cache write")} <bdi>{formatNumber(cacheWriteTokens)}</bdi></span>}
          {longCacheWriteTokens > 0 && <span className="sub2" data-testid="log-row-long-cache-write-tokens">{t("clientUsage.cacheWrite", "Cache write")} <bdi>1h</bdi> <bdi>{formatNumber(longCacheWriteTokens)}</bdi></span>}
        </>}
      </td>
      <td className="r num hide2" data-testid="log-row-cost" title={log.est_cost != null ? undefined : log.blocked_reason ? t("logs.costNone.blocked", "Not forwarded, so no cost") : log.status_code === 0 ? t("logs.costNone.pending", "Request not finished yet; cost is recorded when it ends") : t("logs.costNone.unpriced", "No price is recorded for this model, so the cost can't be estimated")}>{log.est_cost != null ? formatMoney(log.est_cost) : "—"}</td>
      <td className="r num">
        {formatDurationMs(log.duration_ms)}
        {log.ttfb_ms != null && log.ttfb_ms > 0 && <span className="sub2" data-testid="log-row-ttfb">{t("logs.ttfbShort", "TTFB {{v}}", { v: formatDurationMs(log.ttfb_ms) })}</span>}
      </td>
    </tr>
  );
});

/** 请求记录（独立表 request_log）列表行：类型 / 平台 / 目标（request_url）/ 状态 / 耗时 / 结果（result_summary）；字段缺失（旧数据 / 原始信息开关关闭）显示「—」。 */
export const RequestLogRow = memo(function RequestLogRow({ log, platformName, onOpen, t }: {
  log: RequestLogSummary; idx?: number; platformName?: string; onOpen: (id: string) => void; onCopy?: (id: string) => void; t: TFunc;
}) {
  const ok = log.status_code >= 200 && log.status_code < 300;
  const probe = log.kind === "hello" || log.kind === "probe";
  const kindKey = log.kind === "quota" ? "requestLog.typeQuota" : log.kind === "fetch-models" ? "requestLog.typeFetch" : probe ? "requestLog.typeProbe" : "requestLog.typeTest";
  const kindDefault = log.kind === "quota" ? "Balance" : log.kind === "fetch-models" ? "Fetch models" : probe ? "Probe" : "Test";
  return (
    <tr className="row log-row" data-testid="request-log-row" onClick={() => onOpen(log.id)}>
      <td className="num" style={{ color: "var(--ins-tx2)" }} title={new Date(log.created_at).toLocaleString()}>{formatClockTime(log.created_at)}</td>
      <td><span className={`ins-tag ${log.kind === "quota" ? "ok" : log.kind === "fetch-models" ? "" : probe ? "wr" : "bd"}`} data-testid="request-log-row-kind">{t(kindKey, kindDefault)}</span></td>
      <td title={log.user_agent || undefined} data-testid="request-log-row-ua">{platformName || log.group_key || "-"}</td>
      <td className="mono hide2 ell" data-testid="request-log-row-target" title={log.request_url || undefined} style={{ color: "var(--muted-foreground)", maxWidth: 260 }}>{log.request_url ? log.request_url.replace(/^https?:\/\//, "") : "—"}</td>
      <td>
        <span className={`ins-sc${ok ? "" : log.status_code === 429 || log.status_code === 0 ? " w" : " e"}`}>
          {log.status_code === 0 ? t("logs.statusIncomplete", "Incomplete") : log.status_code}
        </span>
      </td>
      <td className="r num">{formatDurationMs(log.duration_ms)}</td>
      <td className="hide2 ell" data-testid="request-log-row-result" data-ok={log.result_summary ? String(log.result_summary.ok) : ""} title={log.result_summary?.detail || undefined} style={{ color: log.result_summary && !log.result_summary.ok ? "var(--err)" : "var(--muted-foreground)", maxWidth: 260 }}>
        {log.result_summary ? (log.result_summary.ok ? t("requestLog.resultOk", "OK") : (log.result_summary.detail || String(log.result_summary.status_code))) : "—"}
      </td>
    </tr>
  );
});

/**
 * 分页导航：上一页/下一页 + 「有更多/没有更多」状态 + 每页条数。
 * logs-query-ipc-slimming s2：不再精确 COUNT(*)，无 total/totalPages，退化为 hasMore 探测。
 */
export function Pagination({
  currentPage, hasMore, pageSize, onPageChange, onPageSizeChange, t,
}: {
  currentPage: number;
  hasMore: boolean;
  resultCount?: number;
  pageSize: number;
  onPageChange: (page: number) => void;
  onPageSizeChange: (size: number) => void;
  t: TFunc;
}) {
  return (
    <div className="ins-pgr">
      <span>{t("logs.pageSize", "Per page")}</span>
      <Select value={String(pageSize)} onValueChange={v => onPageSizeChange(Number(v))}>
        <SelectTrigger aria-label={t("logs.pageSize", "Per page")} style={{ fontSize: 14, padding: "2px 8px", height: 28, width: 76, fontWeight: 600 }}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          {PAGE_SIZE_OPTIONS.map(size => (
            <SelectItem key={size} value={String(size)}>{size}</SelectItem>
          ))}
        </SelectContent>
      </Select>
      <span className="sp" />
      <button type="button" disabled={currentPage <= 1} onClick={() => onPageChange(currentPage - 1)} data-testid="logs-prev">{t("stats.prevPage", "Previous Page")}</button>
      <span className="num">{t("logs.pageNo", "Page {{n}}", { n: currentPage })}</span>
      <button type="button" disabled={!hasMore} onClick={() => onPageChange(currentPage + 1)} data-testid="logs-next">{t("stats.nextPage", "Next Page")}</button>
    </div>
  );
}

/** 通用筛选下拉（短列表，shadcn Select；空值用 __none__ 哨兵映射回 ""） */
export function FilterSelect({
  value,
  onChange,
  options,
  placeholder,
  prefix,
  allLabel,
}: {
  value: string;
  onChange: (v: string) => void;
  options: { value: string; label: string }[];
  placeholder: string;
  /** 设计稿式「状态: 全部」：触发器显示 prefix: 当前项（未选 = allLabel） */
  prefix?: string;
  allLabel?: string;
}) {
  return (
    <Select
      value={value || NONE}
      onValueChange={v => onChange(v === NONE ? "" : v)}
    >
      <SelectTrigger style={{ fontSize: 14, padding: "4px 10px", height: 34, width: "auto", maxWidth: 160 }}>
        <SelectValue placeholder={placeholder}>{prefix ? `${prefix}: ${options.find(o => o.value === value)?.label ?? allLabel ?? placeholder}` : undefined}</SelectValue>
      </SelectTrigger>
      <SelectContent>
        <SelectItem value={NONE}>{allLabel ?? placeholder}</SelectItem>
        {options.map(o => (
          <SelectItem key={o.value} value={o.value}>{o.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
