// 会话列表（J3 稿）：「正在执行」平铺表（客户端 / 标题 / 状态 / 5 分钟走势 / 速率 / 持续 / 成本）+「最近会话」平铺表，行内展开详情与操作。
// 置顶会话不在最近会话重复显示。行组件 memo（票 12）：事件重拉时只有数据变了的行重渲染；回调须由调用方保持稳定。
import { memo, useCallback, useState } from "react";
import { useTranslation } from "react-i18next";
import { ChevronDown, FolderOpen } from "lucide-react";
import type { ClientUsageSessionRow, SessionRunState } from "../../services/api/clientUsage";
import { formatNumber, formatRelativeTime } from "../../utils/formatters";
import { writeText } from "../../services/platform";
import { SectionHead } from "../stats/insight";
import { CLIENT_COLOR, clientName } from "./ClientIcon";
import { SessionCost } from "./SessionCost";
import { SessionDetail } from "./SessionDetail";
import { SessionSparkline } from "./SessionSparkline";
import { CarryMenu } from "./CarryMenu";
import "./sessions.css";

const rowKey = (r: ClientUsageSessionRow) => `${r.clientCode}:${r.sessionId}`;

function ClientCell({ code }: { code: string }) {
  return (
    <span className="ses-cli c-cli" title={clientName(code)}>
      <i className="ses-dot" aria-hidden style={{ background: CLIENT_COLOR[code] }} />
      <span>{clientName(code)}</span>
    </span>
  );
}

export function SessionGroups({ rows, pinned, stateOf, isResuming, onResume, onOpenDir, onHide, installed, transcriptOn, onCarry, onNeedTranscript }: {
  rows: ClientUsageSessionRow[];
  /** 正在执行区的会话（rows 的子集，已按最近活动排序）。 */
  pinned: ClientUsageSessionRow[];
  stateOf: (r: ClientUsageSessionRow) => SessionRunState;
  isResuming: (r: ClientUsageSessionRow) => boolean;
  onResume: (r: ClientUsageSessionRow) => void;
  onOpenDir: (workdir: string) => void;
  onHide: (r: ClientUsageSessionRow) => void;
  /** 换客户端继续（票 10）：本机已安装客户端码、原文开关、点选回调、未开原文时的引导。 */
  installed: string[];
  transcriptOn: boolean;
  onCarry: (r: ClientUsageSessionRow, to: string) => void;
  onNeedTranscript: () => void;
}) {
  const { t } = useTranslation();
  // 行内展开（spec S6，禁抽屉）：可同时展开多行。
  const [open, setOpen] = useState<Set<string>>(() => new Set());
  const toggle = useCallback((key: string) => setOpen((s) => {
    const n = new Set(s);
    if (!n.delete(key)) n.add(key);
    return n;
  }), []);
  const pinnedKeys = new Set(pinned.map(rowKey));
  const recent = rows.filter((r) => !pinnedKeys.has(rowKey(r)));
  const renderRow = (r: ClientUsageSessionRow, live: boolean) => (
    <SessionRow
      key={rowKey(r)}
      r={r}
      live={live}
      isOpen={open.has(rowKey(r))}
      runState={stateOf(r)}
      resuming={isResuming(r)}
      onToggle={toggle}
      onResume={onResume}
      onOpenDir={onOpenDir}
      onHide={onHide}
      installed={installed}
      transcriptOn={transcriptOn}
      onCarry={onCarry}
      onNeedTranscript={onNeedTranscript}
    />
  );
  return (
    <div data-testid="sessions-list">
      {pinned.length > 0 && (
        <section className="ses-sec ses-live" data-testid="sessions-pinned">
          <SectionHead title={t("sessions.pinnedTitle", "Active now")} hint={t("sessions.pinnedHint", "Token trend over the last 5 minutes")} />
          {pinned.map((r) => renderRow(r, true))}
        </section>
      )}
      {recent.length > 0 && (
        <section className="ses-sec ses-recent" data-testid="sessions-recent">
          <SectionHead title={t("sessions.recentTitle", "Recent sessions")} hint={t("sessions.recentHint", "Sorted by last activity")} />
          <div className="ses-head" aria-hidden>
            <span className="c-cli">{t("sessions.colClient", "Client")}</span>
            <span>{t("sessions.colTitle", "Title / directory")}</span>
            <span>{t("sessions.colState", "Status")}</span>
            <span>{t("sessions.colCalls", "Calls · tokens")}</span>
            <span className="r">{t("sessions.colCost", "Cost")}</span>
            <span className="r c-dur">{t("sessions.colDuration", "Duration")}</span>
            <span className="r">{t("sessions.colActions", "Actions")}</span>
          </div>
          {recent.map((r) => renderRow(r, false))}
        </section>
      )}
    </div>
  );
}

const SessionRow = memo(function SessionRow({ r, live, isOpen, runState, resuming, onToggle, onResume, onOpenDir, onHide, installed, transcriptOn, onCarry, onNeedTranscript }: {
  r: ClientUsageSessionRow;
  live: boolean;
  isOpen: boolean;
  runState: SessionRunState;
  resuming: boolean;
  onToggle: (key: string) => void;
  onResume: (r: ClientUsageSessionRow) => void;
  onOpenDir: (workdir: string) => void;
  onHide: (r: ClientUsageSessionRow) => void;
  installed: string[];
  transcriptOn: boolean;
  onCarry: (r: ClientUsageSessionRow, to: string) => void;
  onNeedTranscript: () => void;
}) {
  const { t, i18n } = useTranslation();
  const key = rowKey(r);
  const [copied, setCopied] = useState(false);
  const [rate, setRate] = useState<number | null>(null);
  const stateLabel: Record<SessionRunState, string> = {
    running: t("sessions.stateRunning", "Running"),
    idle: t("sessions.stateIdle", "Idle"),
    stopped: t("sessions.stateStopped", "Ended"),
  };
  const d = Math.max(0, r.lastCallMs - r.firstCallMs);
  const totalMin = Math.round(d / 60_000);
  const duration = totalMin < 60
    ? t("sessions.durMin", "{{n}} min", { n: totalMin })
    : t("sessions.durHourMin", "{{h}} h {{m}} min", { h: Math.floor(totalMin / 60), m: totalMin % 60 });
  const cache = t("sessions.cacheSplit", "cache read {{read}} / write {{write}}", { read: formatNumber(r.cacheReadTokens), write: formatNumber(r.cacheWriteTokens) });
  const canResume = !(r.clientCode === "gemini_cli" && !r.workdir);
  const stop = { onClick: (e: React.MouseEvent) => e.stopPropagation(), onKeyDown: (e: React.KeyboardEvent) => e.stopPropagation() };
  const status = (
    <span className={`ses-st ${runState === "running" ? "run" : runState === "idle" ? "idle" : ""}`} data-testid="sessions-row-state" data-state={runState}>
      <i aria-hidden />{stateLabel[runState]}
    </span>
  );
  const cost = <SessionCost cost={r.cost} calls={r.calls} unpricedCalls={r.unpricedCalls} testId="sessions-row-cost" />;
  const actions = (
    <div className="ses-btns" data-testid="sessions-row-actions">
      {canResume && (
        <button type="button" className="ins-btn" disabled={resuming} aria-busy={resuming} data-testid="sessions-resume-panel" onClick={() => onResume(r)}>
          {t("sessions.resume", "Resume")}
        </button>
      )}
      <button
        type="button"
        className="ins-btn g"
        data-testid="sessions-copy-id"
        title={r.sessionId}
        onClick={() => { void writeText(r.sessionId).then(() => { setCopied(true); setTimeout(() => setCopied(false), 1500); }); }}
      >
        {copied ? t("common.copied", "Copied") : t("sessions.copySessionId", "Copy session ID")}
      </button>
      <CarryMenu r={r} installed={installed} transcriptOn={transcriptOn} onCarry={onCarry} onNeedTranscript={onNeedTranscript} />
      {r.workdir && (
        <button type="button" className="ins-btn g" data-testid="sessions-open-dir" title={r.workdir} onClick={() => onOpenDir(r.workdir)}>
          <FolderOpen aria-hidden className="size-4" />{t("sessions.openDir", "Open folder")}
        </button>
      )}
      <button type="button" className="ins-btn g" data-testid="sessions-hide" onClick={() => onHide(r)}>
        {t("sessions.hide", "Hide from list")}
      </button>
    </div>
  );
  return (
    <div className="ses-item" data-testid="sessions-item" data-state={isOpen ? "open" : "closed"}>
      <div
        role="button"
        tabIndex={0}
        aria-expanded={isOpen}
        aria-label={isOpen ? t("sessions.collapse", "Hide details") : t("sessions.expand", "Show details")}
        onClick={() => onToggle(key)}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") { e.preventDefault(); onToggle(key); }
        }}
        className="ses-row"
        data-testid="sessions-row"
        data-client={r.clientCode}
        data-session={r.sessionId}
        data-state={isOpen ? "open" : "closed"}
      >
        <ClientCell code={r.clientCode} />
        <div className="ses-ti" data-testid="sessions-row-title">
          <b title={r.title || r.sessionId}>{r.title || r.sessionId}</b>
          <small data-testid="sessions-row-meta" title={r.workdir}>
            {r.workdir && <bdi dir="ltr">{r.workdir}</bdi>}
            {!live && <>{r.workdir ? " · " : ""}<bdi>{formatRelativeTime(r.lastCallMs, i18n.language)}</bdi></>}
          </small>
        </div>
        {status}
        {live ? (
          <>
            <SessionSparkline clientCode={r.clientCode} sessionId={r.sessionId} lastCallMs={r.lastCallMs} onRate={setRate} />
            <span className="ses-num c-rate" data-testid="sessions-row-rate" title={t("sessions.rateNoSource", "Per-session speed is not reported")}>
              {rate == null ? "—" : t("sessions.rateShort", "{{n}} tok/s", { n: formatNumber(Math.round(rate)) })}
            </span>
            <span className="ses-num r c-dur">{duration}</span>
            <span className="ses-cost r">{cost}</span>
          </>
        ) : (
          <>
            <div className="ses-num" data-testid="sessions-row-tokens">
              <bdi>{t("sessions.calls", "{{n}} calls", { n: r.calls })}</bdi>
              <small>{t("sessions.tokenSplit", "in {{input}} / out {{output}}", { input: formatNumber(r.inputTokens), output: formatNumber(r.outputTokens) })}</small>
            </div>
            <span className="ses-cost r">{cost}</span>
            <span className="ses-num r c-dur" data-testid="sessions-row-last">{duration}</span>
            <span className="ses-go" data-testid="sessions-row-go">
              {canResume && (
                <button type="button" className="wb-lnk" disabled={resuming} aria-busy={resuming} data-testid="sessions-resume" {...stop} onClick={(e) => { e.stopPropagation(); onResume(r); }}>
                  {t("sessions.resume", "Resume")}
                </button>
              )}
              <ChevronDown aria-hidden className="chev size-4 shrink-0" />
            </span>
          </>
        )}
      </div>
      {isOpen && (
        <SessionDetail
          clientCode={r.clientCode}
          sessionId={r.sessionId}
          sidechainCalls={r.sidechainCalls}
          actions={actions}
          foot={(
            <>
              <span data-testid="sessions-row-cache" data-read={String(r.cacheReadTokens)} data-write={String(r.cacheWriteTokens)}>{cache}</span>
              <span>{t("sessions.duration", "lasted {{d}}", { d: duration })}</span>
            </>
          )}
        />
      )}
    </div>
  );
});
