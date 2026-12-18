import { useTranslation } from "react-i18next";
import { writeText } from "../../services/platform";
import { useState } from "react";
import { CopyButton, MetaItem, RequestTabs } from "./primitives";
import { safeParseJson } from "./types";
import { pickUserResponseBody } from "./userResponseBody";
import type { LogsDetailData } from "./useLogsDetail";
import { formatDateTime, formatDurationMs, formatMoney, formatNumber } from "../../utils/formatters";
import { Tag, StatusCode, Ico, MoreMenu } from "../../components/stats/insight";
import { CopyCurlButtons } from "./CopyCurlButtons";
import { RoutingList } from "./RoutingList";
import { useProtocolLabel } from "../../domains/platforms/useProtocolMeta";
import type { Protocol } from "../../services/api";
import { requestClassLabel, compactionLabel, parseToolDurations } from "../../utils/requestClass";
import { Dialog, DialogContent, DialogTitle } from "@/components/ui/dialog";
import { LOG_MORPH } from "../../utils/viewTransition";

/**
 * 日志详情视图（J3 观测稿）：居中 Dialog 叠在列表上，列表筛选 / 分页状态原位保留；
 * 顶部 = 标题 + 复制动作，其下读数条 + 四 tab（路由决策 / 尝试记录 / 请求 / 响应）。detail 置空即关闭。
 */

/** DetailPanel 消费的字段：detail 段 + platformMap/groupName（list/detail 共用，来自 filters 段）。 */
export type DetailPanelData = LogsDetailData & {
  platformMap: Map<number, string>;
  groupName: (k: string) => string;
  /** 请求记录详情：不展示模型 / token / 路由决策（request_log 不存这些）。 */
  slim?: boolean;
};

export function DetailPanel({ d }: { d: DetailPanelData }) {
  const { detail, t, copied, copiedId, setCopiedId, openDetail, copyDetail, platformMap, groupName, setDetail, slim } = d;
  return (
    <Dialog open={detail !== null} onOpenChange={(o) => { if (!o) setDetail(null); }}>
      <DialogContent className="ins-dlg" data-testid="detail-page" aria-describedby={undefined} style={{ viewTransitionName: LOG_MORPH }}>
        {detail && (
          <DetailBody
            detail={detail}
            t={t}
            copied={copied}
            copiedId={copiedId}
            setCopiedId={setCopiedId}
            openDetail={openDetail}
            copyDetail={copyDetail}
            platformMap={platformMap}
            groupName={groupName}
            slim={slim}
          />
        )}
      </DialogContent>
    </Dialog>
  );
}

interface DetailBodyProps {
  detail: NonNullable<DetailPanelData["detail"]>;
  t: DetailPanelData["t"];
  copied: boolean;
  copiedId: boolean;
  setCopiedId: (v: boolean) => void;
  openDetail: (id: string) => void;
  copyDetail: (d: NonNullable<DetailPanelData["detail"]>) => void;
  platformMap: DetailPanelData["platformMap"];
  groupName: (k: string) => string;
  slim?: boolean;
}

function pathOf(url: string): string {
  try { return new URL(url).pathname || url; } catch { return url; }
}
const pad2 = (n: number) => String(n).padStart(2, "0");
function isoLocal(ms: number): string {
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())} ${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`;
}

type DetailTab = "route" | "attempts" | "req" | "resp";

function DetailBody({ detail, t, copied, copiedId, setCopiedId, openDetail, copyDetail, platformMap, groupName, slim }: DetailBodyProps) {
  const [tab, setTab] = useState<DetailTab>(slim ? "req" : "route");
  const reqHeaders = safeParseJson(detail.request_headers);
  const reqBody = safeParseJson(detail.request_body);
  const upstreamHeaders = safeParseJson(detail.upstream_request_headers);
  const upstreamBody = detail.upstream_request_body
    ? safeParseJson(detail.upstream_request_body)
    : null;
  const upstreamRespHeaders = safeParseJson(detail.upstream_response_headers || "{}");
  // 票 06：哨兵已废；空串 = 流式中 / 日志开关关闭 / 内容未捕获。
  const upstreamRespBody = !detail.response_body
    ? t("logs.streamResponse", "(Stream response, content not recorded)")
    : safeParseJson(detail.response_body);
  const userRespHeaders = safeParseJson(detail.user_response_headers || "{}");
  const userRespBodyText = pickUserResponseBody(detail.user_response_body, detail.response_body);
  const userRespBody = userRespBodyText
    ? safeParseJson(userRespBodyText)
    : t("logs.streamResponse", "(Stream response, content not recorded)");

  // 协议直观名（共享 hook，fallback locale→en→key; copyText 仍保裸值供审计）
  const { i18n } = useTranslation();
  const sourceLabel = useProtocolLabel(detail.source_protocol as Protocol | undefined, i18n.language);
  const targetLabel = useProtocolLabel(detail.target_protocol as Protocol | undefined, i18n.language);

  const requestClassText = requestClassLabel(t, detail.request_class);
  const toolDurations = parseToolDurations(detail.prev_tool_durations ?? "");
  const statusText = detail.status_code === 0
    ? t("logs.statusIncomplete", "Incomplete")
    : detail.status_code === 499 ? t("logs.statusInterrupted", "Interrupted") : String(detail.status_code);
  const mapped = !!detail.actual_model && detail.actual_model !== detail.model;
  const attemptCount = detail.attempts?.length ?? 0;

  const tabs: { id: DetailTab; label: string; count?: number }[] = [
    ...(slim ? [] : [
      { id: "route" as const, label: t("logs.routingDecision", "Routing decisions") },
      { id: "attempts" as const, label: t("logs.attempts", "Attempts"), count: attemptCount },
    ]),
    { id: "req" as const, label: t("logs.tabRequest", "Request") },
    { id: "resp" as const, label: t("logs.tabResponse", "Response") },
  ];

  return (
    <>
      <div className="ins-dh">
        <DialogTitle asChild><h3>{t("logs.detail", "Request Detail")}</h3></DialogTitle>
        <span className="mono" title={detail.id} data-testid="detail-id" style={{ fontSize: 14, color: "var(--muted-foreground)" }}>{detail.id.slice(0, 8)}</span>
        <StatusCode code={detail.status_code} label={statusText} />
        {attemptCount > 1 && (
          <Tag tone="wr">{t("logs.retriedHint", "Retried {{n}} time(s)").replace("{{n}}", String(attemptCount - 1))}</Tag>
        )}
        <span style={{ flex: 1 }} />
        <button
          type="button"
          className="ins-btn g"
          title={t("logs.copyRequestId", "Copy Request ID")}
          onClick={async () => {
            await writeText(`request_id=${detail.id}`);
            setCopiedId(true);
            setTimeout(() => setCopiedId(false), 2000);
          }}
        >{copiedId ? <Ico name="check" /> : <Ico name="copy" />}{t("logs.requestId", "Request ID")}</button>
        {/* 票 passthrough-log-fixes/04：一键复制用户侧/上游侧 curl */}
        <CopyCurlButtons detail={detail} />
        <MoreMenu label={t("logs.more", "More")} testId="detail-more" items={[
          { key: "refresh", label: t("logs.refresh", "Refresh"), onSelect: () => openDetail(detail.id) },
          { key: "copyAll", label: copied ? "✓" : t("logs.copyAll", "Copy full info"), onSelect: () => copyDetail(detail), testId: "detail-copy-all" },
        ]} />
      </div>

      <div className="ins-db">
        <div className="ins-kv" style={{ ["--n" as string]: slim ? 4 : 6 }} data-testid="detail-kv">
          <div><small>{t("logs.time", "Time")}</small><b className="num">{detail.created_at ? isoLocal(detail.created_at) : "-"}</b></div>
          <div><small>{t("logs.group", "Group")} / {t("logs.platform", "Platform")}</small><b>{groupName(detail.group_key)} · {platformMap.get(detail.platform_id) || "-"}</b></div>
          {!slim && (
            <>
              <div data-testid="detail-kv-model"><small>{t("logs.model", "Requested Model")}</small><b className="mono" title={mapped ? detail.actual_model : undefined}>{detail.model || "-"}{mapped ? <span style={{ color: "var(--muted-foreground)", fontWeight: 400 }}> → {detail.actual_model}</span> : null}</b></div>
              <div><small>{t("logs.tokenInOut", "Token in / out")}</small><b className="num">{formatNumber(detail.input_tokens)} / {formatNumber(detail.output_tokens)}</b></div>
              <div data-testid="detail-kv-cost"><small>{t("logs.cost", "Cost")}</small><b className="num">{formatMoney(detail.est_cost)}{detail.fee_state ? <> <Tag tone="ok">{t(`logs.feeState.${detail.fee_state}`, detail.fee_state)}</Tag></> : null}</b></div>
            </>
          )}
          <div><small>{t("logs.duration", "Duration")}</small><b className="num">{formatDurationMs(detail.duration_ms)}</b></div>
          {slim && <div><small>{t("logs.status", "Status")}</small><b>{statusText}</b></div>}
        </div>

        <div className="ins-tabs2" role="tablist" data-testid="detail-tabs">
          {tabs.map((x) => (
            <button key={x.id} type="button" role="tab" aria-selected={tab === x.id} data-testid={`detail-tab-${x.id}`} onClick={() => setTab(x.id)}>
              {x.label}{x.count != null && <span className="ins-tag" style={{ marginInlineStart: 6 }}>{x.count}</span>}
            </button>
          ))}
        </div>

        <div style={{ paddingTop: 14 }}>
          {tab === "route" && !slim && (
            /* ── 路由决策画布（票 02：请求→路由→平台→响应 workflow；快照为空显示占位）── */
            <RoutingList
              routing={detail.routing}
              attempts={detail.attempts}
              platformMap={platformMap}
              durationMs={detail.duration_ms}
              statusCode={detail.status_code}
              kind={detail.request_class ? requestClassText : undefined}
              path={pathOf(detail.request_url)}
              protocol={sourceLabel || detail.source_protocol || undefined}
              stream={detail.is_stream ? t("logs.streaming", "Streaming") : t("logs.nonStreaming", "Non-streaming")}
              cacheTokens={detail.cache_tokens}
              requestModel={detail.model || undefined}
              groupName={groupName(detail.group_key)}
              client={detail.client || undefined}
              inputTokens={detail.input_tokens}
              outputTokens={detail.output_tokens}
              retryCount={detail.retry_count}
              blockedBy={detail.blocked_by || undefined}
              blockedReason={detail.blocked_reason || undefined}
              t={t}
            />
          )}

          {/* ── 平台尝试时序（多平台重试时展示每次尝试：平台/状态码/耗时/错误）── */}
          {tab === "attempts" && !slim && (
            attemptCount >= 1 ? (
              <div style={{ display: "flex", flexDirection: "column" }} data-testid="detail-attempts">
                {detail.attempts.map((a, i) => {
                  // 尝试轮：round_starts[k] = 第 k+2 轮开始时已有的尝试条数；缺省 = 只有第 1 轮
                  const roundStarts = detail.routing?.round_starts ?? [];
                  const round = 1 + roundStarts.filter((s) => s <= i).length;
                  const ok = a.status_code >= 200 && a.status_code < 300;
                  const platName = a.platform_name || platformMap.get(a.platform_id) || `#${a.platform_id}`;
                  // 摘要串：平台名 | 状态码 | 耗时ms | 错误(若有)
                  const summary = [platName, String(a.status_code), `${a.duration_ms}ms`, a.error].filter(Boolean).join(" | ");
                  return (
                    <div key={i} className="ins-att" data-ok={ok ? "yes" : "no"}>
                      <span className={`no ${ok ? "ok" : "er"}`}>{i + 1}</span>
                      <span style={{ display: "flex", flexDirection: "column", minWidth: 0 }}>
                        <span style={{ fontWeight: 600, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
                          {platName}
                          {a.model && (
                            <span data-testid="attempt-model" className="mono" style={{ marginInlineStart: 8, fontWeight: 400, color: "var(--muted-foreground)" }}>
                              {a.model}
                            </span>
                          )}
                          {roundStarts.length > 0 && (
                            <span data-testid="attempt-round" data-round={round} className="ins-tag" style={{ marginInlineStart: 8 }}>
                              {t("logs.attemptRound", "Round {{n}}").replace("{{n}}", String(round))}
                            </span>
                          )}
                        </span>
                        {a.error && (
                          <span className="ins-er" style={{ overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={a.error}>
                            {a.error}
                          </span>
                        )}
                      </span>
                      <span className={`ins-sc${ok ? "" : " e"}`}>{a.status_code === 0 ? t("logs.connFailed", "Conn failed") : a.status_code}</span>
                      <span className="num" style={{ color: "var(--muted-foreground)" }}>{a.duration_ms}ms</span>
                      <span style={{ position: "relative", width: 28, height: 28 }}><CopyButton text={summary} title={t("logs.copy", "Copy")} /></span>
                    </div>
                  );
                })}
              </div>
            ) : (
              <div className="ins-empty">{t("logs.routing.noSnapshot", "No routing decision recorded")}</div>
            )
          )}

          {tab === "req" && (
            <div style={{ display: "flex", flexDirection: "column", gap: 16 }}>
              <MetaItem label={t("logs.requestId", "Request ID")} value={detail.id} copyText={detail.id} t={t} />
              {/* 元数据全集（请求 tab 顶部） */}
      <div className="ins-meta" data-testid="detail-meta">
        <MetaItem label={t("logs.group", "Group")} value={groupName(detail.group_key)} copyText={detail.group_key} t={t} />
        <MetaItem label={t("logs.platform", "Platform")} value={platformMap.get(detail.platform_id) || "-"} copyText={platformMap.get(detail.platform_id)} t={t} />
        {!slim && (<>
        <MetaItem label={t("logs.model", "Requested Model")} value={detail.model || "-"} copyText={detail.model} t={t} />
        <MetaItem label={t("logs.actualModel", "Actual Model")} value={detail.actual_model && detail.actual_model !== detail.model ? detail.actual_model : "-"} copyText={detail.actual_model && detail.actual_model !== detail.model ? detail.actual_model : undefined} t={t} />
        </>)}
        <MetaItem label={t("logs.client", "Client")} value={detail.client || "-"} copyText={detail.client || undefined} testId="detail-client" t={t} />
        <MetaItem label={t("logs.userAgent", "UA")} value={detail.user_agent || "-"} copyText={detail.user_agent || undefined} testId="detail-user-agent" t={t} />
        <MetaItem label={t("logs.requestClassLabel", "Request class")} value={requestClassText} copyText={detail.request_class || undefined} testId="detail-request-class" t={t} />
        <MetaItem label={t("logs.agentType", "Agent type")} value={detail.agent_type || "-"} copyText={detail.agent_type || undefined} testId="detail-agent-type" t={t} />
        <MetaItem label={t("logs.promptId", "Prompt ID")} value={detail.prompt_id || "-"} copyText={detail.prompt_id || undefined} testId="detail-prompt-id" t={t} />
        <MetaItem label={t("logs.claudeSessionId", "Session ID")} value={detail.session_id || detail.session_key || "-"} copyText={detail.session_id || detail.session_key || undefined} testId="detail-session-id" t={t} />
        <MetaItem label={t("logs.agentId", "Agent ID")} value={detail.agent_id || "-"} copyText={detail.agent_id || undefined} testId="detail-agent-id" t={t} />
        <MetaItem label={t("logs.parentAgentId", "Parent agent ID")} value={detail.parent_agent_id || "-"} copyText={detail.parent_agent_id || undefined} testId="detail-parent-agent-id" t={t} />
        <MetaItem label={t("logs.compactionLabel", "Compaction trigger")} value={compactionLabel(t, detail.compaction ?? "")} copyText={detail.compaction || undefined} testId="detail-compaction" t={t} />
        <MetaItem label={t("logs.contextCompacted", "First request after compaction")} value={compactionLabel(t, detail.context_compacted ?? "")} copyText={detail.context_compacted || undefined} testId="detail-context-compacted" t={t} />
        {toolDurations.length > 0 && (
          <div style={{ gridColumn: "1 / -1" }} data-testid="detail-tool-durations">
            <div style={{ fontSize: 14, color: "var(--text-tertiary)", marginBottom: 4 }}>{t("logs.prevToolDurations", "Previous tool durations")}</div>
            <div style={{ display: "flex", flexWrap: "wrap", gap: 6 }}>
              {toolDurations.map((d, i) => (
                <span key={i} data-testid="detail-tool-duration" style={{ display: "inline-flex", gap: 6, fontSize: 14, padding: "2px 8px", borderRadius: 6, background: "var(--accent-subtle)" }}>
                  <span style={{ fontFamily: "monospace" }}>{d.name}</span>
                  <span>{d.ms} ms</span>
                </span>
              ))}
            </div>
          </div>
        )}
        <MetaItem label={t("logs.sourceProtocol", "Client Format")} value={sourceLabel || detail.source_protocol || "-"} copyText={detail.source_protocol} t={t} />
        <MetaItem label={t("logs.targetProtocol", "Request Format")} value={targetLabel || detail.target_protocol || "-"} copyText={detail.target_protocol} t={t} />
        <MetaItem
          label={t("logs.status", "Status")}
          value={
            detail.status_code === 0
              ? t("logs.statusIncomplete", "Incomplete")
              : detail.status_code === 499
                ? t("logs.statusInterrupted", "Interrupted")
                : `${detail.status_code}`
          }
          highlight={detail.status_code >= 200 && detail.status_code < 300 ? "ok" : "err"}
          copyText={`${detail.status_code}`}
          t={t}
        />
        <MetaItem
          label={t("logs.upstreamStatus", "Upstream status")}
          value={
            detail.upstream_status_code === 0 || detail.upstream_status_code == null
              ? t("logs.notCaptured", "Not captured")
              : `${detail.upstream_status_code}`
          }
          highlight={
            detail.upstream_status_code === 0 || detail.upstream_status_code == null
              ? undefined
              : detail.upstream_status_code >= 200 && detail.upstream_status_code < 300 ? "ok" : "err"
          }
          copyText={
            detail.upstream_status_code === 0 || detail.upstream_status_code == null
              ? undefined
              : `${detail.upstream_status_code}`
          }
          t={t}
        />
        <MetaItem label={t("logs.stream", "Transport")} value={detail.is_stream ? t("logs.streaming", "Streaming") : t("logs.nonStreaming", "Non-streaming")} copyText={detail.is_stream ? t("logs.streaming", "Streaming") : t("logs.nonStreaming", "Non-streaming")} t={t} />
        <MetaItem label={t("logs.duration", "Duration")} value={`${detail.duration_ms} ms`} copyText={`${detail.duration_ms} ms`} t={t} />
        {!slim && (<>
        <MetaItem label={t("logs.inputTokens", "Input Tokens")} value={`${detail.input_tokens}`} copyText={`${detail.input_tokens}`} t={t} />
        <MetaItem label={t("logs.outputTokens", "Output Tokens")} value={`${detail.output_tokens}`} copyText={`${detail.output_tokens}`} t={t} />
        <MetaItem label={t("logs.cacheTokens", "Cache Tokens")} value={`${detail.cache_tokens}`} copyText={`${detail.cache_tokens}`} t={t} />
        {detail.fee_state && (
          <MetaItem
            label={t("logs.feeState", "Fee status")}
            value={t(`logs.feeState.${detail.fee_state}`, detail.fee_state)}
            copyText={detail.fee_state}
            testId="detail-fee-state"
            t={t}
          />
        )}
        </>)}
        {detail.body_omitted ? (
          <MetaItem label={t("logs.bodyOmitted", "Bodies omitted")} value={t("logs.bodyOmittedHint", "write overload, metadata only")} t={t} />
        ) : null}
        <MetaItem label={t("logs.time", "Time")} value={formatDateTime(detail.created_at) || "-"} copyText={formatDateTime(detail.created_at) || "-"} t={t} />
      </div>
              <RequestTabs
                part="request"
                userTab={{
                  title: t("logs.userRequest", "User Request"),
                  subtitle: "Client → Proxy",
                  protocol: detail.source_protocol?.toUpperCase(),
                  url: detail.request_url,
                  statusCode: detail.status_code,
                  reqHeaders,
                  reqBody,
                  respHeaders: userRespHeaders,
                  respBody: userRespBody,
                }}
                upstreamTab={{
                  title: t("logs.upstreamRequest", "Upstream Request"),
                  subtitle: "Proxy → Platform",
                  protocol: detail.target_protocol?.toUpperCase(),
                  url: detail.upstream_request_url,
                  statusCode: detail.upstream_status_code,
                  reqHeaders: upstreamHeaders,
                  reqBody: upstreamBody,
                  respHeaders: upstreamRespHeaders,
                  respBody: upstreamRespBody,
                }}
                t={t}
              />
            </div>
          )}

          {tab === "resp" && (
            <RequestTabs
              part="response"
              userTab={{
                title: t("logs.userRequest", "User Request"),
                subtitle: "Client → Proxy",
                protocol: detail.source_protocol?.toUpperCase(),
                url: detail.request_url,
                statusCode: detail.status_code,
                reqHeaders,
                reqBody,
                respHeaders: userRespHeaders,
                respBody: userRespBody,
              }}
              upstreamTab={{
                title: t("logs.upstreamRequest", "Upstream Request"),
                subtitle: "Proxy → Platform",
                protocol: detail.target_protocol?.toUpperCase(),
                url: detail.upstream_request_url,
                statusCode: detail.upstream_status_code,
                reqHeaders: upstreamHeaders,
                reqBody: upstreamBody,
                respHeaders: upstreamRespHeaders,
                respBody: upstreamRespBody,
              }}
              t={t}
            />
          )}
        </div>
      </div>
    </>
  );
}
