import { useEffect, useRef } from "react";
import type { McpData } from "./useMcpData";
import { TransportBadge } from "./primitives";
import { ClipboardPaste, Plus, RefreshCw, ScanSearch } from "lucide-react";
import { AgentChip, HBtn, MoreMenu, useUnits } from "./wb";
import { AGENTS, agentSupported, cmdSummary, descFor } from "./constants";
import { InsightPage, PageHead, Readouts, SectionHead, TableWrap, Tag } from "@/components/stats/insight";
import { PiUnsupportedNote } from "@/components/shared";
import { formatRelativeTime } from "../../utils/formatters";
import { usePluginOrigins, PluginOriginBadge } from "@/components/PluginOrigin";

/** 客户端缩写（设计稿芯片）。 */
const AGENT_CODE: Record<string, string> = { "claude-code": "CC", codex: "CX", "gemini-cli": "GM", opencode: "OC", jetbrains: "JB" };

/**
 * 主列表视图（J3 扩展与工作台稿）：页头 + 读数条 + 服务器细线表格 + 推荐清单。
 * 扫描导入 / 粘贴导入 / 重新同步 / 添加仍在页头；消息条保留。
 */
export function McpView({ d }: { d: McpData }) {
  const {
    t, i18n, servers, loading, busyKey, message, syncStatus,
    openAdd, openScan, handleResync, setPasteOpen, setPasteText, setMessage, loadRecommended, recommended,
  } = d;
  const origins = usePluginOrigins("servers");
  const u = useUnits();
  const lang = i18n.resolvedLanguage ?? i18n.language ?? "en-US";

  const recOnce = useRef(false);
  useEffect(() => { if (!recOnce.current) { recOnce.current = true; void loadRecommended(); } }, [loadRecommended]);

  const transports = ["stdio", "http", "sse"].map((k) => [k, servers.filter((s) => s.transport === k).length] as const).filter(([, n]) => n > 0);
  const agentsUsed = AGENTS.filter((a) => servers.some((s) => s.enabledAgents.includes(a)));
  const enabledCount = servers.reduce((n, s) => n + s.enabledAgents.length, 0);
  const installed = new Set(servers.map((s) => s.name));
  const recs = (recommended ?? []).filter((e) => !installed.has(e.name));
  // 描述行：优先 mcp_list.description；未填时取同名推荐条目的说明，其余不显示。
  const descByName = new Map((recommended ?? []).map((e) => [e.name, descFor(e, lang)] as const));

  return (
    <InsightPage testId="mcp-page" flat>
      <PageHead title={t("mcp.title", "MCP")} sub={t("mcp.pageDesc", "Manage MCP servers for every client in one place and write them to each client config by toggle.")}>
        <HBtn icon={ScanSearch} disabled={busyKey !== null} onClick={() => void openScan()} data-testid="mcp-scan">{t("mcp.scanImport", "Scan & Import")}</HBtn>
        <HBtn icon={RefreshCw} disabled={busyKey !== null} onClick={() => void handleResync()} title={t("mcp.resyncHint", "Rewrite all enabled agent config files from the aidog database, fixing entries polluted by external tools")} data-testid="mcp-resync">{t("mcp.resync", "Resync")}</HBtn>
        <HBtn icon={Plus} primary disabled={busyKey !== null} onClick={openAdd} data-testid="mcp-add">{t("mcp.add", "Add MCP")}</HBtn>
        <MoreMenu
          testId="mcp-more"
          items={[{ key: "paste", icon: ClipboardPaste, label: t("mcp.pasteImport", "Paste JSON"), disabled: busyKey !== null, onSelect: () => { setPasteText(""); setMessage(null); setPasteOpen(true); } }]}
        />
      </PageHead>

      <Readouts
        testId="mcp-readouts"
        items={[
          { key: "srv", label: t("mcp.ro.servers", "Servers"), value: servers.length, unit: u.item, sub: transports.map(([k, n]) => `${k} ${n}`).join(" · ") || "—" },
          { key: "agents", label: t("mcp.ro.agents", "Clients written"), value: agentsUsed.length, unit: u.item, sub: agentsUsed.map((a) => t(`mcp.agent.${a}`, a)).join(" · ") || "—" },
          { key: "on", label: t("mcp.ro.enabled", "Enabled entries"), value: enabledCount, unit: u.entry, sub: t("mcp.ro.enabledSub", "server × client") },
          {
            key: "sync", testId: "mcp-ro-sync", label: t("mcp.ro.sync", "Config sync"), display: true,
            value: syncStatus
              ? <span data-testid="mcp-sync-value" data-state={syncStatus.ok ? "ok" : "drift"} data-count={syncStatus.drift.length}>{syncStatus.ok ? t("mcp.ro.syncOk", "OK") : t("mcp.ro.syncDrift", "{{count}} drifted", { count: syncStatus.drift.length })}</span>
              : "—",
            tone: syncStatus && !syncStatus.ok ? "wr" : undefined,
            sub: syncStatus?.lastReconciledAt ? t("mcp.ro.syncAt", "Last reconciled {{when}}", { when: formatRelativeTime(syncStatus.lastReconciledAt) }) : t("mcp.ro.syncSub", "No last-reconcile time yet"),
          },
        ]}
      />

      <PiUnsupportedNote
        reasonKey="pi.unsupportedMcp"
        reasonFallback="pi deliberately ships no built-in MCP; capabilities come from TypeScript extensions, so there is no MCP config file to write."
      />

      {message && <div className={`wb-msg ${message.kind}`} role={message.kind === "err" ? "alert" : "status"} data-testid="mcp-message">{message.text}</div>}

      <div className="ins-s2">
        {loading ? (
          <div className="ins-empty">{t("common.loading", "Loading...")}</div>
        ) : servers.length === 0 ? (
          <div className="ins-empty" data-testid="mcp-empty">{t("mcp.empty", "No MCP yet. Click \"Scan & Import\" to pull from agent configs.")}</div>
        ) : (
          <TableWrap>
            <table className="ins-lt" data-testid="mcp-table">
              <thead>
                <tr>
                  <th>{t("mcp.col.name", "Name")}</th>
                  <th>{t("mcp.col.cmd", "Command / URL")}</th>
                  <th>{t("mcp.col.agents", "Enabled for")}</th>
                  <th className="r">{t("mcp.col.actions", "Actions")}</th>
                </tr>
              </thead>
              <tbody>
                {servers.map((srv) => {
                  const envKeys = Object.entries({ ...srv.headers, ...srv.env });
                  return (
                    <tr key={srv.name} data-testid={`mcp-row-${srv.name}`} style={{ height: 56 }}>
                      <td style={{ verticalAlign: "middle" }}>
                        <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
                          <b style={{ fontWeight: 600, maxWidth: 240, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap", display: "inline-block" }} title={srv.name}>{srv.name}</b>
                          <TransportBadge transport={srv.transport} />
                          <PluginOriginBadge plugin={origins[srv.name]} testId={`mcp-plugin-${srv.name}`} />
                        </span>
                        {(srv.description || descByName.get(srv.name)) && <small className="wb-sub" data-testid={`mcp-desc-${srv.name}`} title={srv.description || descByName.get(srv.name)}>{srv.description || descByName.get(srv.name)}</small>}
                      </td>
                      <td style={{ verticalAlign: "middle" }}>
                        <span className="wb-cmd" title={cmdSummary(srv)}>{cmdSummary(srv)}</span>
                        {envKeys.length > 0 && (
                          <span className="wb-lock" title={envKeys.map(([k, v]) => `${k}=${v}`).join("\n")}>
                            <svg width="12" height="12" viewBox="0 0 15 15" fill="none" stroke="currentColor" strokeWidth="1.4" aria-hidden><rect x="3" y="6.5" width="9" height="6.5" rx="1.5" /><path d="M5 6.5V5a2.5 2.5 0 0 1 5 0v1.5" /></svg>
                            {envKeys.map(([k, v]) => `${k} = ${v}`).join(" · ")}
                          </span>
                        )}
                      </td>
                      <td style={{ verticalAlign: "middle" }}>
                        <span className="wb-ag">
                          {AGENTS.map((agent) => {
                            const on = srv.enabledAgents.includes(agent);
                            const supported = agentSupported(srv.transport, agent);
                            return (
                              <AgentChip
                                key={agent}
                                code={AGENT_CODE[agent]}
                                on={on}
                                disabled={!supported}
                                busy={busyKey === `${srv.name}::${agent}`}
                                testId={`mcp-toggle-${srv.name}-${agent}`}
                                title={!supported ? t("mcp.unsupportedTransportTip", { transport: srv.transport, defaultValue: "{{transport}} unsupported" }) : t(`mcp.agent.${agent}`, agent)}
                                onClick={() => d.handleToggle(srv, agent)}
                              />
                            );
                          })}
                                        </span>
                      </td>
                      <td className="r" style={{ verticalAlign: "middle" }}>
                        <span className="wb-act">
                          <button type="button" data-testid={`mcp-share-${srv.name}`} onClick={() => void d.handleShare(srv)}>{t("mcp.share", "Share")}</button>
                          <button type="button" data-testid={`mcp-edit-${srv.name}`} disabled={busyKey?.startsWith(`edit::${srv.name}`) ?? false} onClick={() => d.openEdit(srv)}>{t("mcp.edit", "Edit")}</button>
                          <button type="button" className="dg" data-testid={`mcp-del-${srv.name}`} disabled={busyKey?.startsWith(`del::${srv.name}`) ?? false} onClick={() => d.setDeleteTarget(srv)}>{t("common.delete", "Delete")}</button>
                        </span>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </TableWrap>
        )}
      </div>

      {recs.length > 0 && (
        <div className="ins-s2" data-testid="mcp-recommended">
          <SectionHead title={t("mcp.recTitle", "Recommended")} hint={t("mcp.recHint", "Common MCP servers; install to write them to the chosen clients.")} />
          <TableWrap>
            <table className="ins-lt">
              <tbody>
                {recs.map((e) => (
                  <tr key={e.name} data-recommended={e.name}>
                    <td className="wb-mono" style={{ fontWeight: 600, width: 260 }}>{e.name}</td>
                    <td className="ell" style={{ maxWidth: 520, color: "var(--muted-foreground)" }}>{descFor(e, lang)}</td>
                    <td className="r"><Tag>{e.transport}</Tag></td>
                    <td className="r" style={{ width: 90 }}>
                      <button type="button" className="ins-btn g" style={{ height: 28 }} data-testid={`mcp-install-${e.name}`} onClick={() => { openAdd(); d.pickRecommended(e); }}>{t("mcp.install", "Install")}</button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableWrap>
        </div>
      )}
    </InsightPage>
  );
}
