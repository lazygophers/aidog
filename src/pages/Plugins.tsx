// ─── 扩展 → 插件管理（Claude 插件捆绑包 / Codex）───────────────
// Claude：文件夹 / git / marketplace 安装 → 拆包分发到 agent 自己的位置；
// Codex：经 codex CLI 管理 plugin / marketplace，操作后后端回传新列表。
// 平台插件页见 PlatformPlugins.tsx。tab（claude / codex）写进网址 /plugins/<tab>。
// 版面照 J3 扩展与工作台稿：页头 + 分段 tab + 安装区 + 细线表格（插件 / 启用 / 携带内容 / 分发给 / 操作）。
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Switch } from "../components/ui/switch";
import { InsightPage, PageHead, SectionHead, Seg, TableWrap, Tag } from "../components/stats/insight";
import { AgentChip, Av } from "./Mcp/wb";
import { usePageTab } from "../utils/pageTabs";
import { listen } from "../services/transport";
import {
  pluginsApi,
  type ClaudePluginCandidate,
  type ClaudePluginView,
  type ClaudePluginUpdateInfo,
  type ClaudePluginViewList,
  type CodexPluginsView,
  type PluginNote,
} from "../services/api/plugins";
import "./plugins/pl.css";

const AGENT_LABEL: Record<string, string> = { "claude-code": "Claude Code", codex: "Codex" };
const AGENT_LIST = ["claude-code", "codex"] as const;

export function Plugins() {
  const { tab, setTab } = usePageTab("plugins");
  const { t } = useTranslation();
  const [claude, setClaude] = useState<ClaudePluginView[]>([]);
  const [codex, setCodex] = useState<CodexPluginsView | null>(null);
  const [error, setError] = useState("");
  const [warnings, setWarnings] = useState<PluginNote[]>([]);
  const [busy, setBusy] = useState(false);
  const [newPluginId, setNewPluginId] = useState("");
  const [newMarketplace, setNewMarketplace] = useState("");
  const [source, setSource] = useState("");
  const [candidates, setCandidates] = useState<ClaudePluginCandidate[] | null>(null);
  const [selected, setSelected] = useState<string[]>([]);
  const [installAgents, setInstallAgents] = useState<string[]>(["claude-code", "codex"]);

  const applyClaude = useCallback((res: ClaudePluginViewList) => {
    setClaude(res.plugins);
    setWarnings(res.warnings);
  }, []);

  /** 返回是否成功；失败信息显示在页面。 */
  const run = useCallback(async (fn: () => Promise<void>) => {
    setError("");
    setBusy(true);
    try {
      await fn();
      return true;
    } catch (e) {
      setError(String(e));
      return false;
    } finally {
      setBusy(false);
    }
  }, []);

  // 已装插件的可更新状态（本机比对，不联网）：失败 / 缺失保持空表。
  const [updates, setUpdates] = useState<Record<string, ClaudePluginUpdateInfo>>({});
  const refreshClaude = useCallback(async () => {
    applyClaude(await pluginsApi.claudeList());
    Promise.resolve().then(() => pluginsApi.claudeCheckUpdates())
      .then((l) => setUpdates(Object.fromEntries((l ?? []).filter((u) => u.update_available).map((u) => [u.name, u]))))
      .catch(() => setUpdates({}));
  }, [applyClaude]);

  useEffect(() => {
    let active = true;
    let unlisten: (() => void) | undefined;
    void listen("plugins-updated", () => {
      // plugin_watch 是后台文件监听：隐藏期间不拉，恢复可见补拉（Sessions idiom）。
      if (!active || document.hidden) return;
      void run(refreshClaude);
    }).then((dispose) => {
      if (active) unlisten = dispose;
      else dispose();
    });
    const onVisible = () => {
      if (!document.hidden && active) void run(refreshClaude);
    };
    document.addEventListener("visibilitychange", onVisible);
    void run(async () => {
      await refreshClaude();
      setCodex(await pluginsApi.codexList());
    });
    return () => {
      active = false;
      unlisten?.();
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [run, refreshClaude]);

  const setClaudeEnabled = (p: ClaudePluginView, enabled: boolean) =>
    void run(async () => applyClaude(await pluginsApi.claudeSet(p.name, enabled)));

  const toggleAgent = (p: ClaudePluginView, agent: string, on: boolean) => {
    const agents = on ? [...p.agents.filter((a) => a !== agent), agent] : p.agents.filter((a) => a !== agent);
    void run(async () => applyClaude(await pluginsApi.claudeSetAgents(p.name, agents)));
  };

  const noteText = (n: PluginNote) => t(`plugins.note.${n.code}`, n.args);

  const codexAction = (fn: () => Promise<CodexPluginsView>) =>
    run(async () => setCodex(await fn()));

  const claudeIsTab = tab !== "codex";
  const shown = claudeIsTab ? "claude" : "codex";
  const rowKey = (p: ClaudePluginView) => (p.external
    ? `${p.name}-${p.scope}${p.projectPath ? `-${encodeURIComponent(p.projectPath)}` : ""}`
    : p.name);

  return (
    <InsightPage testId="plugins-page" flat>
      <PageHead title={t("plugins.title")} sub={t("plugins.desc")}>
        <button type="button" className="ins-btn g" data-testid="plugins-refresh" disabled={busy} onClick={() => void run(refreshClaude)}>
          <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" aria-hidden><path d="M13.5 8a5.5 5.5 0 1 1-1.6-3.9" /><path d="M13.5 2.5v3h-3" /></svg>
          {t("plugins.refresh")}
        </button>
      </PageHead>
      {error && <div className="wb-msg err" role="alert" data-testid="plugins-error">{error}</div>}
      {warnings.length > 0 && <div className="wb-box nt" data-testid="plugins-warnings">
        <div>{warnings.map((w, i) => <p key={i}>{noteText(w)}</p>)}</div>
      </div>}
      <div className="ins-fb">
        <Seg
          tabs
          value={shown}
          onChange={(v) => setTab(v)}
          options={[
            { id: "claude", label: <>Claude Code <span className="num">{claude.length}</span></>, testId: "plugins-tab-claude" },
            { id: "codex", label: <>Codex <span className="num">{codex?.installed.length ?? 0}</span></>, testId: "plugins-tab-codex" },
          ]}
        />
      </div>

      {shown === "claude" && <>
        <div className="ins-s2">
          <SectionHead title={t("plugins.addPlugin")} hint={t("plugins.claudeSource")} />
          <div className="pl-src">
            <input
              className="ins-in mono"
              aria-label={t("plugins.claudeSource")}
              data-testid="claude-plugin-source"
              value={source}
              onChange={(e) => { setSource(e.target.value); setCandidates(null); setSelected([]); }}
            />
            <button
              type="button"
              className="ins-btn"
              data-testid="claude-plugin-probe"
              disabled={busy || !source.trim()}
              onClick={() => void run(async () => {
                const c = await pluginsApi.claudeProbe(source.trim());
                setCandidates(c);
                setSelected(c.filter((p) => !p.installed).map((p) => p.name));
              })}
            >
              <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" aria-hidden><circle cx="7" cy="7" r="4.5" /><path d="m10.5 10.5 3 3" /></svg>
              {t("plugins.claudeProbe")}
            </button>
          </div>
          {candidates !== null && (
            <div className="pl-cand" data-testid="claude-plugin-candidates">
              <div className="sr-only" data-testid="claude-plugin-legend-probe">{t("plugins.claudeProbe")}</div>
              {candidates.map((c) => {
                const id = `claude-plugin-candidate-${c.name}`;
                return (
                  <label key={c.name} htmlFor={id} className="pl-cand-row">
                    <input
                      type="checkbox"
                      id={id}
                      data-testid={id}
                      checked={selected.includes(c.name)}
                      onChange={(e) => setSelected(e.target.checked ? [...selected, c.name] : selected.filter((n) => n !== c.name))}
                    />
                    <b className="mono">{c.name}</b>
                    <span className="pl-d">{c.description}</span>
                    {c.installed && <Tag tone="ok">{t("plugins.claudeAlreadyInstalled")}</Tag>}
                  </label>
                );
              })}
              {candidates.length === 0 && <div className="ins-empty">{t("plugins.claudeNoCandidates")}</div>}
              <div className="pl-cand-ft">
                <span className="sr-only" data-testid="claude-plugin-legend-agents">{t("plugins.claudeAgents")}</span>
                <small>{t("plugins.claudeAgents")}</small>
                <span className="wb-ag">
                  {AGENT_LIST.map((a) => (
                    <AgentChip
                      key={a}
                      code={AGENT_LABEL[a]}
                      on={installAgents.includes(a)}
                      testId={`claude-plugin-install-agent-${a}`}
                      onClick={() => setInstallAgents(installAgents.includes(a) ? installAgents.filter((x) => x !== a) : [...installAgents, a])}
                    />
                  ))}
                </span>
                <span className="gap" />
                <button
                  type="button"
                  className="ins-btn"
                  data-testid="claude-plugin-install"
                  disabled={busy || selected.length === 0}
                  onClick={() => void run(async () => {
                    applyClaude(await pluginsApi.claudeInstall(source.trim(), installAgents, selected));
                    setCandidates(null);
                    setSelected([]);
                  })}
                >
                  {t("plugins.installN", { count: selected.length })}
                </button>
              </div>
            </div>
          )}
        </div>

        <div className="ins-s2">
          <SectionHead title={t("plugins.tab.installed")} hint={t("plugins.installedHint", { count: claude.length })} />
          {claude.length === 0 && <div className="ins-empty">{t("plugins.emptyClaude")}</div>}
          {claude.length > 0 && (
            <TableWrap>
              <table className="ins-lt" data-testid="plugins-table">
                <thead>
                  <tr>
                    <th>{t("plugins.col.plugin")}</th>
                    <th>{t("plugins.col.enabled")}</th>
                    <th>{t("plugins.col.carries")}</th>
                    <th>{t("plugins.claudeAgents")}</th>
                    <th className="r">{t("plugins.pkgColActions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {claude.map((p) => {
                    const id = rowKey(p);
                    return (
                      <tr key={id} data-testid={`plugin-row-${id}`} className={p.on ? undefined : "pl-off"} style={{ height: 58 }}>
                        <td style={{ maxWidth: 340 }}>
                          <span className="wb-nm">
                            <Av name={p.name} />
                            <div>
                              <b style={{ display: "flex", alignItems: "center", gap: 6 }}>
                                <span style={{ minWidth: 0, overflow: "hidden", textOverflow: "ellipsis" }}>{p.name}</span>
                                <span style={{ display: "inline-flex", alignItems: "center", gap: 6, flexShrink: 0 }}>
                                <Tag mono testId={`plugin-origin-${id}`}>{t(p.external ? "plugins.originClaude" : "plugins.originAidog")}</Tag>
                                {p.scope && <>{" "}<Tag mono testId={`plugin-scope-${id}`}>{p.scope}</Tag></>}
                                {p.version && <>{" "}<Tag mono testId={`plugin-version-${id}`}>{`v${p.version.replace(/^v/, "")}`}</Tag></>}
                                {!p.external && updates[p.name] && <>{" "}<span data-testid={`plugin-update-tag-${id}`} data-latest={updates[p.name].latest ?? ""}><Tag tone="wr">{updates[p.name].latest ? t("plugins.updateTo", "Update to v{{v}}", { v: updates[p.name].latest!.replace(/^v/, "") }) : t("plugins.updateAvailable", "Update available")}</Tag></span></>}
                                </span>
                              </b>
                              <small className="mono" title={p.projectPath ?? p.source}>{p.projectPath ?? p.source}</small>
                              {p.operationError && <small style={{ color: "var(--err)" }}>{t(p.operationError)}</small>}
                            </div>
                          </span>
                        </td>
                        <td>
                          <Switch
                            aria-label={p.name}
                            data-testid={`plugin-toggle-${id}`}
                            checked={p.on}
                            disabled={busy || !p.canOperate}
                            title={p.operationError ?? undefined}
                            onCheckedChange={(on) => setClaudeEnabled(p, on)}
                          />
                        </td>
                        <td style={{ whiteSpace: "normal", maxWidth: 360 }}>
                          <span className="num">{t("plugins.claudeParts", { skills: p.skills.length, subagents: p.subagents.length, hooks: p.hooks.length, servers: p.servers.length })}</span>
                          {p.left.length > 0 && (
                            <small className="sub2 pl-ell" data-testid={`plugin-left-${id}`} title={p.left.map(noteText).join("\n")}>
                              {t("plugins.claudeLeft")}{p.left.map(noteText).join(" · ")}
                            </small>
                          )}
                        </td>
                        <td>
                          {p.external ? <span className="wb-dim">—</span> : (
                            <span className="wb-ag">
                              {AGENT_LIST.map((a) => (
                                <AgentChip
                                  key={a}
                                  code={AGENT_LABEL[a]}
                                  on={p.agents.includes(a)}
                                  busy={busy}
                                  testId={`plugin-agent-${id}-${a}`}
                                  onClick={() => toggleAgent(p, a, !p.agents.includes(a))}
                                />
                              ))}
                            </span>
                          )}
                        </td>
                        <td className="r">
                          <span className="wb-act">
                            <button type="button" data-testid={`plugin-update-${id}`} disabled={busy || !p.canOperate} onClick={() => void run(async () => applyClaude(await pluginsApi.claudeUpdate(p.name)))}>{t("plugins.claudeUpdate")}</button>
                            <button type="button" className="dg" data-testid={`plugin-remove-${id}`} disabled={busy || p.external} onClick={() => void run(async () => applyClaude(await pluginsApi.claudeRemove(p.name)))}>{t("plugins.remove")}</button>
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
      </>}

      {shown === "codex" && <>
        <div className="ins-s2">
          <SectionHead title={t("plugins.tab.installed")} hint={t("plugins.codexHint")} />
          {codex?.installed.length === 0 && <div className="ins-empty">{t("plugins.emptyCodex")}</div>}
          {(codex?.installed.length ?? 0) > 0 && (
            <TableWrap>
              <table className="ins-lt" data-testid="codex-plugins-table">
                <thead>
                  <tr>
                    <th>{t("plugins.col.plugin")}</th>
                    <th>{t("plugins.pkgColVersion")}</th>
                    <th>{t("plugins.pkgColEnabled")}</th>
                    <th className="r">{t("plugins.pkgColActions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {codex?.installed.map((p) => (
                    <tr key={p.pluginId} data-testid={`codex-plugin-row-${p.pluginId}`} style={{ height: 52 }}>
                      <td><span className="wb-nm"><Av name={p.name || p.pluginId} /><div><b className="mono">{p.pluginId}</b></div></span></td>
                      <td className="mono">{p.version ? `v${p.version}` : "—"}</td>
                      <td><Tag tone={p.enabled ? "ok" : undefined}>{p.enabled ? t("plugins.enabled") : t("plugins.disabled")}</Tag></td>
                      <td className="r">
                        <span className="wb-act">
                          <button type="button" className="dg" disabled={busy} data-testid={`codex-plugin-remove-${p.pluginId}`} onClick={() => void codexAction(() => pluginsApi.codexRemove(p.pluginId))}>{t("plugins.remove")}</button>
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          <div className="pl-src" style={{ marginTop: 12 }}>
            <input
              className="ins-in mono"
              data-testid="codex-plugin-add-input"
              value={newPluginId}
              placeholder={t("plugins.addPluginPlaceholder")}
              aria-label={t("plugins.addPluginPlaceholder")}
              onChange={(e) => setNewPluginId(e.target.value)}
            />
            <button
              type="button"
              className="ins-btn"
              data-testid="codex-plugin-add"
              disabled={busy || !newPluginId.trim()}
              onClick={() => void run(async () => {
                setCodex(await pluginsApi.codexAdd(newPluginId.trim()));
                setNewPluginId("");
              })}
            >{t("plugins.addPlugin")}</button>
          </div>
        </div>

        <div className="ins-s2">
          <SectionHead title={t("plugins.tab.markets")} />
          {codex?.marketplaces.length === 0 && <div className="ins-empty">{t("plugins.emptyMarkets")}</div>}
          {(codex?.marketplaces.length ?? 0) > 0 && (
            <TableWrap>
              <table className="ins-lt" data-testid="codex-markets-table">
                <thead>
                  <tr>
                    <th>{t("plugins.entryColId")}</th>
                    <th>{t("plugins.pkgSource")}</th>
                    <th className="r">{t("plugins.pkgColActions")}</th>
                  </tr>
                </thead>
                <tbody>
                  {codex?.marketplaces.map((m) => (
                    <tr key={m.name} data-testid={`codex-mkt-row-${m.name}`} style={{ height: 46 }}>
                      <td><b className="mono">{m.name}</b></td>
                      <td><span className="wb-cmd mono" style={{ maxWidth: 520 }} title={m.source}>{m.source}</span></td>
                      <td className="r">
                        <span className="wb-act">
                          <button type="button" className="dg" disabled={busy} data-testid={`codex-mkt-remove-${m.name}`} onClick={() => void codexAction(() => pluginsApi.codexMarketplaceRemove(m.name))}>{t("plugins.remove")}</button>
                        </span>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </TableWrap>
          )}
          <div className="pl-src" style={{ marginTop: 12 }}>
            <input
              className="ins-in mono"
              data-testid="codex-mkt-add-input"
              value={newMarketplace}
              placeholder={t("plugins.addMarketplacePlaceholder")}
              aria-label={t("plugins.addMarketplacePlaceholder")}
              onChange={(e) => setNewMarketplace(e.target.value)}
            />
            <button
              type="button"
              className="ins-btn"
              data-testid="codex-mkt-add"
              disabled={busy || !newMarketplace.trim()}
              onClick={() => void run(async () => {
                setCodex(await pluginsApi.codexMarketplaceAdd(newMarketplace.trim()));
                setNewMarketplace("");
              })}
            >{t("plugins.addMarketplace")}</button>
          </div>
        </div>
      </>}
    </InsightPage>
  );
}
export default Plugins;
