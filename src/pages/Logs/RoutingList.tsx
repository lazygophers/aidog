import { useMemo } from "react";
import type { RouteReason } from "../../services/api/types/generated/RouteReason";
import type { RoutingSnapshot } from "../../services/api/types/generated/RoutingSnapshot";
import type { ModelVia } from "../../services/api/types/generated/ModelVia";
import { formatDurationMs, formatNumber } from "../../utils/formatters";
import { blockedReasonLabel } from "./primitives";
import {
  buildFlow, attemptOk, REASON_KEY, TAG_KEY, MODE_KEY, BYPASS_KEY, KIND_KEY, CLASS_KEY, EXCLUSION_KEY, EFFECT_KEY, STOP_KEY, WHY_KEY, viaLabel,
  type AttemptLite, type T,
} from "./RoutingCanvas";

/** 请求详情「路由决策」列表版（J3 稿）：入站 / 路由判定 / 候选筛选与逐平台转发 / 响应 四栏，无连线。数据口径同 RoutingCanvas（buildFlow）。 */
type CS = "ok" | "warn" | "na" | "unrec" | "inferred";

function Row({ id, k, children, state }: { id?: string; k: string; children?: React.ReactNode; state?: CS }) {
  return (
    <li data-check={id} data-state={state}>
      <span className="k">{k}</span>
      <span className="v">{children}</span>
    </li>
  );
}

export function RoutingList({
  routing, attempts, platformMap, durationMs, statusCode, requestModel, groupName, client, kind, path, protocol, stream,
  inputTokens, outputTokens, cacheTokens, retryCount, blockedBy, blockedReason, t,
}: {
  routing: RoutingSnapshot | null;
  attempts: AttemptLite[] | undefined;
  platformMap: Map<number, string>;
  durationMs: number;
  statusCode: number;
  requestModel?: string;
  groupName?: string;
  client?: string;
  kind?: string;
  path?: string;
  protocol?: string;
  stream?: string;
  inputTokens?: number;
  outputTokens?: number;
  cacheTokens?: number;
  retryCount?: number;
  blockedBy?: string;
  blockedReason?: string;
  t: T;
}) {
  const statusOk = statusCode >= 200 && statusCode < 300;
  const flow = useMemo(() => (routing && routing.entries.length > 0 ? buildFlow(routing, attempts, statusOk) : null), [routing, attempts, statusOk]);
  if (!flow || !routing) {
    return <span style={{ fontSize: 14, color: "var(--text-tertiary)" }} data-testid="routing-empty">{t("logs.routing.noSnapshot", "No routing decision recorded")}</span>;
  }
  const entries = routing.entries;
  const newFormat = routing.max_retries !== undefined || routing.shortcut !== undefined || routing.eval_ms !== undefined;
  const viaAny = (v: ModelVia) => entries.some((c) => (c.model_via ?? []).includes(v));
  const backfillN = entries.filter((c) => (c.tags ?? []).includes("breaker-backfill")).length;
  const clientBlocked = entries.filter((c) => c.reason === "client-not-allowed").length;
  const sc = routing.shortcut;
  const modeLabel = routing.mode != null && MODE_KEY[routing.mode] !== undefined ? t(MODE_KEY[routing.mode]!) : null;
  const winTtfb = flow.winStep?.attempt?.ttfb_ms;
  const blockedLabel = blockedReason ? (blockedReason === "quota_exhausted" ? blockedReasonLabel(blockedReason, (k, d) => t(k, d)) : blockedReason) : "";
  const failed = (attempts ?? []).map((a, i) => ({ a, i })).filter(({ a }) => !attemptOk(a));
  const firstFail = failed[0];
  const note = firstFail
    ? [
        firstFail.a.error_class ? t(CLASS_KEY[firstFail.a.error_class] ?? firstFail.a.error_class) : "",
        firstFail.a.exclusion ? t(EXCLUSION_KEY[firstFail.a.exclusion] ?? firstFail.a.exclusion) : "",
        ...(firstFail.a.effects ?? []).map((ef) => t(EFFECT_KEY[ef] ?? ef)),
      ].filter(Boolean).join(" · ")
    : "";

  return (
    <div className="rl" data-testid="routing-canvas">
      <div className="rl-col" data-testid="routing-flow">
        <div className="rl-t">{t("logs.routing.col.inbound")}</div>
        <ul>
          {client && <Row id="client" k={t("logs.client", "Client")}><span data-testid="routing-client">{client}</span></Row>}
          {kind && <Row id="kind" k={t("logs.routing.kindLabel", "Type")}>{kind}</Row>}
          {path && <Row id="path" k={t("logs.routing.pathLabel", "Path")}><span className="mono">{path}</span></Row>}
          {protocol && <Row id="proto" k={t("logs.sourceProtocol", "Client Format")}>{protocol}</Row>}
          {requestModel && <Row id="requestModel" k={t("logs.model", "Requested Model")}><span className="mono wrap" data-testid="routing-request-model" title={requestModel}>{requestModel}</span></Row>}
          {stream && <Row id="stream" k={t("logs.stream", "Transport")}>{stream}</Row>}
        </ul>
      </div>
      <div className="rl-col">
        <div className="rl-t">{t("logs.routing.col.route")}</div>
        <ul>
          {groupName && <Row id="group" k={t("logs.routing.group")}><span data-testid="routing-group">{groupName}</span></Row>}
          {modeLabel && <Row id="mode" k={t("logs.routing.modeLabel", "Routing mode")}><span data-testid="routing-mode">{modeLabel}</span></Row>}
          <Row id="gate" k={t("logs.routing.check.gate")} state="inferred">{t("logs.routing.val.pass")}</Row>
          <Row id="clientGate" k={t("logs.routing.check.clientGate")} state={clientBlocked > 0 ? "warn" : "ok"}>
            {clientBlocked > 0 ? `${t("logs.routing.val.excluded")} ${clientBlocked}` : t("logs.routing.val.pass")}
          </Row>
          <Row id="mapping" k={t("logs.routing.check.mapping")} state={viaAny("mapped") ? "ok" : "na"}>{viaAny("mapped") ? t("logs.routing.val.hit") : t("logs.routing.val.miss")}</Row>
          <Row id="direct" k={t("logs.routing.check.direct")} state="na">
            {viaAny("passthrough") || entries.some((c) => c.reason === "not-declared") ? t("logs.routing.val.hit") : t("logs.routing.val.miss")}
          </Row>
          <Row id="shortcut" k={t("logs.routing.check.shortcut")} state={sc ? "warn" : newFormat ? "na" : "unrec"}>
            {sc ? (
              <span data-literal={String(sc.literal)}>
                {t(sc.literal ? "logs.routing.val.literal" : "logs.routing.val.equivalent")}
                {(sc.bypassed ?? []).map((b) => <span key={b} className="ins-tag wr" data-testid="routing-bypass" data-bypass={b}>{t(BYPASS_KEY[b])}</span>)}
              </span>
            ) : newFormat ? t("logs.routing.val.notTriggered") : <span data-testid="routing-unrecorded">{t("logs.routing.unrecorded")}</span>}
          </Row>
          <Row id="backfill" k={t("logs.routing.check.backfill")} state={backfillN > 0 ? "warn" : "na"}>
            {backfillN > 0 ? `${t("logs.routing.val.backfilled")} ${backfillN}` : t("logs.routing.val.notTriggered")}
          </Row>
          <Row id="maxRetries" k={t("logs.routing.check.maxRetries")}>
            {routing.max_retries !== undefined ? <span data-value={routing.max_retries}>{routing.max_retries}</span> : <span data-testid="routing-unrecorded">{t("logs.routing.unrecorded")}</span>}
          </Row>
          {routing.eval_ms !== undefined && <Row id="eval" k={t("logs.routing.route", "Route")}><span className="mono" data-testid="routing-eval-ms" data-ms={routing.eval_ms}>{formatDurationMs(routing.eval_ms)}</span></Row>}
        </ul>
      </div>
      <div className="rl-col rl-wide">
        <div className="rl-t">{t("logs.routing.col.flow")}</div>
        {flow.lanes.map((ln, idx) => {
          const e = ln.entry;
          const excluded = e.reason !== "selected";
          const name = platformMap.get(e.platform_id) || e.platform || `#${e.platform_id}`;
          const timed = ln.steps.flatMap((s) => (s.attempt?.duration_ms !== undefined ? [s.attempt.duration_ms] : []));
          const totalMs = timed.reduce((x, y) => x + y, 0);
          const winA = ln.state === "win" ? ln.steps.find((s) => s.state === "ok")?.attempt : undefined;
          const failA = ln.state === "fail" ? ln.steps.filter((s) => s.state === "bad").slice(-1)[0]?.attempt : undefined;
          return (
            <div className="rl-lane" key={ln.id} data-node-id={ln.id} data-state={ln.state}>
              <span className={`no ${ln.state}`}>{excluded || ln.state === "dim" ? (excluded ? "–" : idx + 1) : idx + 1}</span>
              <div className="mid">
                <div className="hd">
                  <b className="rc-name">{name}</b>
                  {!excluded && <span className="ins-tag mo" data-testid="routing-order" data-order={e.order}>L{e.level_priority}</span>}
                  {(e.tags ?? []).map((tg) => <span key={tg} className="cp" data-testid="routing-tag" data-tag={tg}>{t(TAG_KEY[tg])}</span>)}
                  {(e.model_via ?? []).map((v) => <span key={v} className="rl-via" data-testid="routing-model-via" data-via={v}>{viaLabel(v, t)}</span>)}
                  {timed.length > 0 && <span className="rl-ms" data-testid="routing-platform-total" data-ms={totalMs}>{formatDurationMs(totalMs)}</span>}
                </div>
                {e.target_model && !excluded && ln.steps.length === 0 && <div className="sb mono" data-testid="routing-target-model">{e.target_model}</div>}
                {ln.steps.map((s) => {
                  const a = s.attempt;
                  const shown = s.rateSkip ? "skip" : s.state;
                  return (
                    <div key={s.id} className={`sb step ${shown}`} data-node-id={s.id} data-state={shown} data-kind={a?.kind ?? "normal"}>
                      <span className="mono" data-testid="routing-step-model">{s.model ?? e.target_model ?? "-"}</span>
                      {a && !s.rateSkip && <span className="mono" data-testid="routing-step-status">{a.status_code === 0 ? t("logs.routing.step.connectFailed") : a.status_code}</span>}
                      {a?.kind && <span className="ins-tag" data-testid="routing-step-kind" data-kind={a.kind}>{t(KIND_KEY[a.kind] ?? a.kind)}</span>}
                      {a && shown === "bad" && a.error_class && <span className="ins-tag er" data-testid="routing-step-class" data-class={a.error_class}>{t(CLASS_KEY[a.error_class] ?? a.error_class)}</span>}
                      {a?.exclusion && <span className="ins-tag wr" data-testid="routing-step-exclusion" data-scope={a.exclusion}>{t(EXCLUSION_KEY[a.exclusion] ?? a.exclusion)}</span>}
                      {a && shown === "bad" && !a.kind && !a.error_class && <span data-testid="routing-unrecorded">{t("logs.routing.unrecorded")}</span>}
                      {a?.duration_ms !== undefined && <span data-testid="routing-step-ms" data-ms={a.duration_ms}>{formatDurationMs(a.duration_ms)}</span>}
                      {a?.code_meaning && <span data-testid="routing-step-meaning">{a.code_meaning}</span>}
                      {a?.error_rule && <span data-testid="routing-step-rule">{a.error_rule}</span>}
                      {(a?.effects ?? []).map((ef) => <span key={ef} className="ins-tag wr" data-testid="routing-step-effect" data-effect={ef}>{t(EFFECT_KEY[ef] ?? ef)}</span>)}
                      {s.state === "untried" && <span data-testid="routing-step-untried">{t("logs.routing.chain.untried")}</span>}
                      {s.stop && <span data-testid="routing-step-stop" data-stop={s.stop}>{t(STOP_KEY[s.stop] ?? s.stop)}</span>}
                      {a && a.ttfb_ms !== undefined && s.state === "ok" && <span data-testid="routing-step-ttfb" data-ms={a.ttfb_ms}>{t("logs.routing.ttfb", "TTFB")} {formatDurationMs(a.ttfb_ms)}</span>}
                    </div>
                  );
                })}
              </div>
              <span className={`ins-tag ${ln.state === "win" ? "ok" : ln.state === "fail" || excluded ? (excluded ? "wr" : "er") : ""} rl-pill`} data-testid="routing-not-chosen" data-reason={ln.notChosen}>
                {ln.state === "win"
                  ? `${t("logs.routing.reason.selected")} · ${winA?.status_code ?? statusCode}${winA?.duration_ms !== undefined ? ` · ${formatDurationMs(winA.duration_ms)}` : ""}`
                  : ln.state === "fail"
                    ? `${t("logs.statusError", "Failed")} · ${failA?.status_code ?? ""}${failA?.error_class ? ` · ${t(CLASS_KEY[failA.error_class] ?? failA.error_class)}` : ""}`
                    : excluded
                      ? `${t("logs.routing.notChosen")}${t(REASON_KEY[ln.notChosen as RouteReason])}`
                      : ln.notChosen && ln.notChosen in WHY_KEY ? t(WHY_KEY[ln.notChosen as keyof typeof WHY_KEY]) : ""}
              </span>
            </div>
          );
        })}
        {note && <div className="rl-note" data-testid="routing-note">{t("logs.routing.noteFail", "Attempt {{n}} failed: {{detail}}", { n: firstFail!.i + 1, detail: note })}</div>}
      </div>
      <div className="rl-col">
        <div className="rl-t">{t("logs.routing.col.resp")}</div>
        <ul data-node-id="resp" data-state={statusOk ? "win" : "fail"}>
          <Row k={t("logs.status", "Status")}><span className={`ins-sc${statusOk ? "" : " e"}`} data-testid="routing-resp-status" data-value={statusCode}>{statusCode}</span></Row>
          {winTtfb !== undefined && <Row k={t("logs.routing.ttfb", "TTFB")}><span className="num" data-testid="routing-resp-ttfb" data-ms={winTtfb}>{formatDurationMs(winTtfb)}</span></Row>}
          <Row k={t("logs.routing.totalTime", "Total")}><span className="num" data-testid="routing-resp-duration" data-ms={durationMs}>{formatDurationMs(durationMs)}</span></Row>
          {inputTokens !== undefined && outputTokens !== undefined && (
            <Row k={t("logs.routing.tokensInOut", "Tokens in / out")}><span className="num" data-testid="routing-resp-tokens" data-in={inputTokens} data-out={outputTokens}>{formatNumber(inputTokens)} / {formatNumber(outputTokens)}</span></Row>
          )}
          {cacheTokens !== undefined && <Row k={t("logs.routing.cacheRead", "Cache read")}><span className="num">{formatNumber(cacheTokens)}</span></Row>}
          {retryCount !== undefined && <Row k={t("logs.routing.resp.retry")}><span className="num" data-testid="routing-resp-retry" data-value={retryCount}>{retryCount}</span></Row>}
          {(blockedBy || blockedReason) && <Row k={t("logs.blockedBy", "Blocked")}><span data-testid="routing-resp-blocked" data-by={blockedBy ?? ""} data-reason={blockedReason ?? ""} data-label={blockedLabel}>{blockedBy}{blockedBy && blockedReason ? " · " : ""}{blockedLabel}</span></Row>}
        </ul>
      </div>
    </div>
  );
}
