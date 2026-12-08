// 设置 › 客户端统计：读取授权（四个客户端）、导入状态、保留与原文。
// 读取开关由客户端统计页迁来（扩展-会话页 票 01）；开关即时写入，失败回滚并报错。
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { RefreshCw } from "lucide-react";
import { Button } from "../ui/button";
import { Input } from "../ui/input";
import { Switch } from "../ui/switch";
import { clientUsageApi, type ClientUsageConsent, type ClientUsageStatus } from "../../services/api/clientUsage";
import { formatDateTime } from "../../utils/formatters";
import { StBig, StPageHead, StRow, StSec } from "./st";

// 显示名为品牌专名不译。dir 为各客户端读取器的会话根目录（client_usage_cmd 的 reader_*）。
export const USAGE_CLIENTS = [
  { code: "claude_code", name: "Claude Code", dir: "~/.claude/projects", letter: "C", color: "#EE8460" },
  { code: "codex", name: "Codex", dir: "~/.codex/sessions", letter: "X", color: "#5566EE" },
  { code: "gemini_cli", name: "Gemini CLI", dir: "~/.gemini/tmp", letter: "G", color: "#3D97E0" },
  { code: "opencode", name: "OpenCode", dir: "~/.local/share/opencode", letter: "O", color: "#16A99A" },
] as const;

const fmtInt = (n: number) => new Intl.NumberFormat().format(n);

interface PerClient { calls: number; lastMs: number }

export function ClientUsageSettings() {
  const { t } = useTranslation();
  const [consent, setConsent] = useState<ClientUsageConsent>({ asked: false, enabled: {} });
  const [transcript, setTranscript] = useState(false);
  const [days, setDays] = useState("");
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState("");
  const [status, setStatus] = useState<ClientUsageStatus | null>(null);
  const [per, setPer] = useState<Record<string, PerClient>>({});
  const [refreshing, setRefreshing] = useState(false);

  const loadStats = useCallback(async () => {
    try {
      const s = await clientUsageApi.status?.();
      if (s) setStatus(s);
    } catch { /* 状态缺失时读数留「—」 */ }
    const now = Date.now();
    const next: Record<string, PerClient> = {};
    await Promise.all(USAGE_CLIENTS.map(async (c) => {
      try {
        const [sum, rows] = await Promise.all([clientUsageApi.summary?.(0, now, c.code), clientUsageApi.sessions?.(0, now, c.code, 1)]);
        if (sum) next[c.code] = { calls: sum.calls, lastMs: rows?.[0]?.lastCallMs ?? 0 };
      } catch { /* 单客户端失败不影响其余 */ }
    }));
    setPer(next);
  }, []);

  useEffect(() => {
    let cancelled = false;
    clientUsageApi.consentGet().then((c) => { if (!cancelled) setConsent(c); }).catch((e) => setError(String(e)));
    clientUsageApi.retentionGet().then((d) => { if (!cancelled) setDays(String(d)); }).catch((e) => setError(String(e)));
    clientUsageApi.transcriptConsentGet().then((v) => { if (!cancelled) setTranscript(v); }).catch((e) => setError(String(e)));
    void loadStats();
    return () => { cancelled = true; };
  }, [loadStats]);

  const toggleClient = async (code: string, on: boolean) => {
    setError("");
    const prev = consent;
    const next: ClientUsageConsent = { asked: true, enabled: { ...consent.enabled, [code]: on } };
    setConsent(next);
    try {
      await clientUsageApi.consentSet(next);
    } catch (e) {
      setConsent(prev);
      setError(String(e));
    }
  };

  const toggleTranscript = async (on: boolean) => {
    setError("");
    setTranscript(on);
    try {
      await clientUsageApi.transcriptConsentSet(on);
    } catch (e) {
      setTranscript(!on);
      setError(String(e));
    }
  };

  const saveRetention = async () => {
    setSaved(false);
    const n = Number(days);
    if (days.trim() === "" || !Number.isInteger(n) || n < 0) return;
    setError("");
    try {
      await clientUsageApi.retentionSet(n);
      setSaved(true);
    } catch (e) {
      setError(String(e));
    }
  };

  const refresh = async () => {
    setRefreshing(true);
    try {
      await clientUsageApi.refresh?.();
      await loadStats();
    } catch (e) {
      setError(String(e));
    } finally {
      setRefreshing(false);
    }
  };

  const authorized = USAGE_CLIENTS.filter((c) => consent.enabled[c.code]).length;
  const totalCalls = Object.values(per).reduce((a, p) => a + p.calls, 0);

  return (
    <div data-testid="client-usage-settings">
      <StPageHead
        title={t("appSettings.clientUsageTab")}
        sub={t("clientUsage.pageDesc", "Reads the local session files of AI coding clients and prices usage at official API rates. Only tokens, cost and similar metadata are recorded; conversation text is never stored.")}
      />
      <StSec id="consent" first title={t("clientUsage.consentTitle", "Read Authorization")} sub={t("clientUsage.consentDesc", "Choose which clients to track. When enabled, the client's local session files are read and imported into the statistics.")}>
        {USAGE_CLIENTS.map((c) => {
          const p = per[c.code];
          return (
            <div className="st-lg" key={c.code}>
              <span className="ic" style={{ background: c.color }} aria-hidden>{c.letter}</span>
              <div>
                <b>{c.name}</b>
                <small className="mono">{c.dir}</small>
                <small>
                  {p
                    ? `${t("clientUsage.importedCalls", "{{n}} calls imported", { n: fmtInt(p.calls) })}${p.lastMs ? ` · ${t("st.cu.lastCall", "last call {{time}}", { time: formatDateTime(p.lastMs) })}` : ""}`
                    : "—"}
                </small>
              </div>
              <Switch
                checked={consent.enabled[c.code] ?? false}
                onCheckedChange={(on) => void toggleClient(c.code, on)}
                aria-label={c.name}
                data-testid={`client-switch-${c.code}`}
              />
            </div>
          );
        })}
      </StSec>

      <StSec id="import" title={t("st.cu.import", "Import status")} sub={t("st.cu.importDesc", "A full incremental scan runs at startup; afterwards file changes are watched and a periodic pass realigns.")}>
        <StBig
          items={[
            { key: "auth", label: t("st.cu.authorized", "Authorized clients"), value: authorized, unit: `/ ${USAGE_CLIENTS.length}` },
            { key: "calls", label: t("st.cu.calls", "Call records"), value: Object.keys(per).length ? fmtInt(totalCalls) : "—" },
            { key: "last", label: t("st.cu.lastImport", "Added in last import"), value: status ? fmtInt(status.import.callsImported) : "—" },
            { key: "err", label: t("st.cu.parseErrors", "Parse errors"), value: status ? fmtInt(status.persistedParseErrors) : "—" },
          ]}
        />
        <StRow title={t("st.cu.refreshNow", "Refresh now")} desc={t("st.cu.refreshDesc", "Rescan the session files of authorized clients.")}>
          <Button size="sm" variant="outline" data-testid="client-usage-refresh" disabled={refreshing} onClick={() => void refresh()}>
            <RefreshCw size={14} aria-hidden />{t("st.cu.refreshNow", "Refresh now")}
          </Button>
        </StRow>
      </StSec>

      <StSec id="retention" title={t("st.cu.retention", "Retention and transcripts")}>
        <StRow title={t("clientUsage.retentionTitle", "Retention days")} desc={t("clientUsage.retentionDesc", "Call details older than this are cleaned up. 0 = keep forever; default 90 days.")}>
          <Input
            data-testid="retention-days"
            type="number"
            min={0}
            value={days}
            style={{ width: 96 }}
            aria-label={t("clientUsage.retentionTitle", "Retention days")}
            onChange={(e) => { setDays(e.target.value); setSaved(false); }}
          />
          <span className="st-hint">{t("unit.days", "days")}</span>
          <Button data-testid="retention-save" size="sm" onClick={() => void saveRetention()}>
            {t("toolLog.save", "Save")}
          </Button>
          {saved && <span className="st-hint" data-testid="retention-saved">{t("toolLog.saved", "Saved")}</span>}
        </StRow>
        <StRow title={t("clientUsage.transcriptTitle", "Allow reading conversation transcripts")} desc={t("clientUsage.transcriptDesc", "Transcripts are read only when you continue a session in another client, and are written to that client's own storage. They are never stored in the AiDog database. Off by default.")}>
          <Switch
            checked={transcript}
            onCheckedChange={(on) => void toggleTranscript(on)}
            aria-label={t("clientUsage.transcriptTitle", "Allow reading conversation transcripts")}
            data-testid="transcript-consent"
          />
        </StRow>
      </StSec>

      {error && <p role="alert" className="st-hint" style={{ color: "var(--err)" }} data-testid="client-usage-settings-error">{error}</p>}
    </div>
  );
}
