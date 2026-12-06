// ─── 扩展 → 插件管理（Claude 插件捆绑包 / Codex）───────────────
// Claude：文件夹 / git / marketplace 安装 → 拆包分发到 agent 自己的位置；
// Codex：经 codex CLI 管理 plugin / marketplace，操作后后端回传新列表。
// scope="platform"：侧栏一级「平台插件」页，只含官方目录 / 已安装包 / 侧载三个 tab。
import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "../components/ui/badge";
import { Button } from "../components/ui/button";
import { Checkbox } from "../components/ui/checkbox";
import { Input } from "../components/ui/input";
import { Switch } from "../components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "../components/ui/tabs";
import { listen } from "../services/transport";
import { OfficialCatalog } from "./OfficialCatalog";
import { PluginPackages } from "./PluginPackages";
import { pickLocalized } from "../utils/localizedText";
import {
  pluginsApi,
  type ClaudePluginCandidate,
  type ClaudePluginView,
  type ClaudePluginViewList,
  type CodexPluginsView,
  type PluginNote,
} from "../services/api/plugins";
import {
  sideloadApi,
  protocolLabels,
  type PluginInstallReport,
  type PluginSideloadPreview,
  type TrustedAuthorInfo,
} from "../services/api/sideload";

export function Plugins({ scope = "agent" }: { scope?: "agent" | "platform" } = {}) {
  const isPlatform = scope === "platform";
  const { t, i18n } = useTranslation();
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

  const refreshClaude = useCallback(async () => {
    applyClaude(await pluginsApi.claudeList());
  }, [applyClaude]);

  useEffect(() => {
    if (isPlatform) return;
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
  }, [run, refreshClaude, isPlatform]);

  const setClaudeEnabled = (p: ClaudePluginView, enabled: boolean) =>
    void run(async () => applyClaude(await pluginsApi.claudeSet(p.name, enabled)));

  const toggleAgent = (p: ClaudePluginView, agent: string, on: boolean) => {
    const agents = on ? [...p.agents.filter((a) => a !== agent), agent] : p.agents.filter((a) => a !== agent);
    void run(async () => applyClaude(await pluginsApi.claudeSetAgents(p.name, agents)));
  };

  const noteText = (n: PluginNote) => t(`plugins.note.${n.code}`, n.args);

  // ── 侧载安装（#273）：本地目录 / URL → 检查 → 信任作者 → 安装 ──
  const [sideSource, setSideSource] = useState("");
  const [sidePreview, setSidePreview] = useState<PluginSideloadPreview | null>(null);
  const [sideReport, setSideReport] = useState<PluginInstallReport | null>(null);
  const [authors, setAuthors] = useState<TrustedAuthorInfo[]>([]);
  const [authorKey, setAuthorKey] = useState("");
  const [authorAlias, setAuthorAlias] = useState("");
  const [authorFp, setAuthorFp] = useState("");

  const refreshAuthors = useCallback(
    () => sideloadApi.listAuthors().then(setAuthors),
    [],
  );
  useEffect(() => {
    if (isPlatform) void run(refreshAuthors);
  }, [run, refreshAuthors, isPlatform]);

  const reinspect = useCallback(
    (src: string) => sideloadApi.inspect(src).then((p) => { setSidePreview(p); setSideReport(null); }),
    [],
  );

  const isUrlSource = sideSource.trim().startsWith("https://");
  const canInstall = sidePreview !== null && (sidePreview.official || sidePreview.trusted);

  const sideInstall = () =>
    void run(async () => {
      if (!sidePreview) return;
      // 摘要绑定：安装时回传检查页展示的 SHA-256，后端复验（检查后被替换即拒绝）。
      const report = isUrlSource
        ? await sideloadApi.installUrl(sideSource.trim(), sidePreview.sha256)
        : await sideloadApi.installPath(sideSource.trim(), sidePreview.sha256);
      setSideReport(report);
    });

  const addAuthor = () =>
    void run(async () => {
      const info = await sideloadApi.addAuthor(authorAlias.trim(), authorKey.trim());
      setAuthorFp(info.fingerprint);
      setAuthorKey("");
      setAuthorAlias("");
      await refreshAuthors();
      if (sideSource.trim()) await reinspect(sideSource.trim());
    });

  const sigBadge = (p: PluginSideloadPreview) => {
    const key = `plugins.sideload.sig.${p.sig_state}`;
    const tone = p.official || p.trusted ? "default" : "outline";
    return <Badge variant={tone} data-testid="sideload-sig-state">{t(key)}</Badge>;
  };


  const codexAction = (fn: () => Promise<CodexPluginsView>) =>
    run(async () => setCodex(await fn()));

  return (
    <div className="flex flex-1 flex-col gap-4 p-5" data-testid="plugins-page">
      <div className="flex items-center justify-between gap-3">
        <div>
          <h2 className="text-lg font-semibold">{t(isPlatform ? "nav.platformPlugins" : "plugins.title")}</h2>
          {!isPlatform && <p className="text-sm text-muted-foreground">{t("plugins.desc")}</p>}
        </div>
        {!isPlatform && <Button
          type="button"
          variant="outline"
          data-testid="plugins-refresh"
          disabled={busy}
          onClick={() => void run(refreshClaude)}
        >
          {t("plugins.refresh")}
        </Button>}
      </div>
      {error && <p className="text-sm text-destructive" data-testid="plugins-error">{error}</p>}
      {warnings.length > 0 && <div className="text-sm text-muted-foreground" data-testid="plugins-warnings">
        {warnings.map((w, i) => <p key={i}>{noteText(w)}</p>)}
      </div>}
      <Tabs defaultValue={isPlatform ? "official" : "claude"}>
        <TabsList>
          {isPlatform ? <>
            <TabsTrigger value="official" data-testid="plugins-tab-official">{t("plugins.catalog")}</TabsTrigger>
            <TabsTrigger value="packages" data-testid="plugins-tab-packages">{t("plugins.packagesTab")}</TabsTrigger>
            <TabsTrigger value="sideload" data-testid="plugins-tab-sideload">{t("plugins.sideload.tab")}</TabsTrigger>
          </> : <>
            <TabsTrigger value="claude" data-testid="plugins-tab-claude">Claude Code</TabsTrigger>
            <TabsTrigger value="codex" data-testid="plugins-tab-codex">Codex</TabsTrigger>
          </>}
        </TabsList>
        <TabsContent value="official"><OfficialCatalog /></TabsContent>
        <TabsContent value="packages"><PluginPackages /></TabsContent>
        <TabsContent value="claude" className="flex flex-col gap-4">
          <div className="flex flex-col gap-2 rounded-md border p-3">
            <div className="flex items-end gap-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm" htmlFor="claude-plugin-source">
                {t("plugins.claudeSource")}
                <Input
                  id="claude-plugin-source"
                  data-testid="claude-plugin-source"
                  value={source}
                  onChange={(e) => { setSource(e.target.value); setCandidates(null); setSelected([]); }}
                />
              </label>
              <Button
                type="button"
                variant="outline"
                data-testid="claude-plugin-probe"
                disabled={busy || !source.trim()}
                onClick={() => void run(async () => {
                  const c = await pluginsApi.claudeProbe(source.trim());
                  setCandidates(c);
                  setSelected(c.filter((p) => !p.installed).map((p) => p.name));
                })}
              >
                {t("plugins.claudeProbe")}
              </Button>
            </div>
            {/* Radix Tabs renders dir="ltr" (no DirectionProvider); legends take the UI direction themselves. */}
            {candidates !== null && <>
              <fieldset className="flex flex-col gap-1">
                <legend dir={i18n.dir()} className="w-full text-start text-sm font-medium" data-testid="claude-plugin-legend-probe">{t("plugins.claudeProbe")}</legend>
                {candidates.map((c) => {
                  const id = `claude-plugin-candidate-${c.name}`;
                  return <div key={c.name} className="flex min-h-11 items-center gap-2 text-sm">
                    <Checkbox
                      id={id}
                      data-testid={id}
                      checked={selected.includes(c.name)}
                      onCheckedChange={(on) => setSelected(on ? [...selected, c.name] : selected.filter((n) => n !== c.name))}
                    />
                    <label htmlFor={id} className="flex min-h-11 min-w-0 items-center gap-2">
                      <span className="font-mono">{c.name}</span>
                      {c.description && <span className="truncate text-muted-foreground">{c.description}</span>}
                      {c.version && <Badge variant="outline">v{c.version}</Badge>}
                      {c.installed && <Badge variant="outline">{t("plugins.claudeAlreadyInstalled")}</Badge>}
                    </label>
                  </div>;
                })}
                {candidates.length === 0 && <p className="text-sm text-muted-foreground">{t("plugins.claudeNoCandidates")}</p>}
              </fieldset>
              <fieldset className="flex flex-wrap items-center gap-4 text-sm">
                <legend dir={i18n.dir()} className="w-full text-start text-sm font-medium" data-testid="claude-plugin-legend-agents">{t("plugins.claudeAgents")}</legend>
                {["claude-code", "codex"].map((a) => {
                  const id = `claude-plugin-install-agent-${a}`;
                  return <div key={a} className="flex min-h-11 items-center gap-2">
                    <Checkbox
                      id={id}
                      data-testid={id}
                      checked={installAgents.includes(a)}
                      onCheckedChange={(on) => setInstallAgents(on ? [...installAgents, a] : installAgents.filter((x) => x !== a))}
                    />
                    <label htmlFor={id}>{a === "claude-code" ? "Claude Code" : "Codex"}</label>
                  </div>;
                })}
              </fieldset>
              <Button
                type="button"
                data-testid="claude-plugin-install"
                disabled={busy || selected.length === 0}
                onClick={() => void run(async () => {
                  applyClaude(await pluginsApi.claudeInstall(source.trim(), installAgents, selected));
                  setCandidates(null);
                  setSelected([]);
                })}
              >
                {t("plugins.addPlugin")}
              </Button>
            </>}
          </div>
          {claude.length === 0 && <p className="text-sm text-muted-foreground">{t("plugins.emptyClaude")}</p>}
          {claude.map((p) => {
            const rowId = p.external
              ? `${p.name}-${p.scope}${p.projectPath ? `-${encodeURIComponent(p.projectPath)}` : ""}`
              : p.name;
            return (
            <div key={rowId} data-testid={`plugin-row-${rowId}`} className="flex flex-col gap-2 rounded-md border p-3">
              <div className="flex items-center gap-4">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="font-mono text-sm font-medium">{p.name}</span>
                    <Badge variant="outline">{p.on ? t("plugins.enabled") : t("plugins.disabled")}</Badge>
                    <Badge variant="outline" data-testid={`plugin-origin-${rowId}`}>{t(p.external ? "plugins.originClaude" : "plugins.originAidog")}</Badge>
                    {p.scope && <Badge variant="outline" data-testid={`plugin-scope-${rowId}`}>{p.scope}</Badge>}
                  </div>
                  <div className="truncate text-sm text-muted-foreground">{p.source}</div>
                  {p.projectPath && <div className="truncate text-sm text-muted-foreground">{p.projectPath}</div>}
                  {p.operationError && <div className="text-sm text-destructive">{t(p.operationError)}</div>}
                </div>
                <Switch
                  aria-label={p.name}
                  data-testid={`plugin-toggle-${rowId}`}
                  checked={p.on}
                  disabled={busy || !p.canOperate}
                  title={p.operationError ?? undefined}
                  onCheckedChange={(on) => setClaudeEnabled(p, on)}
                />
                <Button size="sm" variant="outline" data-testid={`plugin-update-${rowId}`} disabled={busy || !p.canOperate} onClick={() => void run(async () => applyClaude(await pluginsApi.claudeUpdate(p.name)))}>{t("plugins.claudeUpdate")}</Button>
                {!p.external && <Button size="sm" variant="ghost" data-testid={`plugin-remove-${rowId}`} disabled={busy} onClick={() => void run(async () => applyClaude(await pluginsApi.claudeRemove(p.name)))}>{t("plugins.remove")}</Button>}
                {p.external && <Button size="sm" variant="ghost" data-testid={`plugin-remove-${rowId}`} disabled>{t("plugins.remove")}</Button>}
              </div>
              {!p.external && <div className="flex items-center gap-4 text-sm">
                {t("plugins.claudeAgents")}
                {["claude-code", "codex"].map((a) => <label key={a} className="flex items-center gap-2">
                  <Checkbox
                    data-testid={`plugin-agent-${rowId}-${a}`}
                    checked={p.agents.includes(a)}
                    disabled={busy}
                    onCheckedChange={(on) => toggleAgent(p, a, !!on)}
                  />
                  {a === "claude-code" ? "Claude Code" : "Codex"}
                </label>)}
              </div>}
              <div className="flex flex-wrap gap-2 text-sm text-muted-foreground">
                <span>{t("plugins.claudeParts", { skills: p.skills.length, subagents: p.subagents.length, hooks: p.hooks.length, servers: p.servers.length })}</span>
              </div>
              {p.left.length > 0 && <div dir={i18n.dir()} className="text-sm text-muted-foreground" data-testid={`plugin-left-${rowId}`}>
                <span>{t("plugins.claudeLeft")}</span>
                {p.left.map((l, i) => <p key={i}>{noteText(l)}</p>)}
              </div>}
            </div>
            );
          })}
        </TabsContent>
        <TabsContent value="codex" className="flex flex-col gap-4">
          <p className="text-sm text-muted-foreground">{t("plugins.codexHint")}</p>
          <div className="flex flex-col gap-2">
            {codex?.installed.length === 0 && <p className="text-sm text-muted-foreground">{t("plugins.emptyCodex")}</p>}
            {codex?.installed.map((p) => (
              <div key={p.pluginId} data-testid={`codex-plugin-row-${p.pluginId}`} className="flex items-center gap-4 rounded-md border p-3">
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="font-mono text-sm font-medium">{p.pluginId}</span>
                    {p.version && <Badge variant="outline">v{p.version}</Badge>}
                    <Badge variant="outline">{p.enabled ? t("plugins.enabled") : t("plugins.disabled")}</Badge>
                  </div>
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  data-testid={`codex-plugin-remove-${p.pluginId}`}
                  onClick={() => void codexAction(() => pluginsApi.codexRemove(p.pluginId))}
                >
                  {t("plugins.remove")}
                </Button>
              </div>
            ))}
          </div>
          <div className="flex gap-2">
            <Input
              data-testid="codex-plugin-add-input"
              value={newPluginId}
              placeholder={t("plugins.addPluginPlaceholder")}
              onChange={(e) => setNewPluginId(e.target.value)}
            />
            <Button
              data-testid="codex-plugin-add"
              disabled={busy || !newPluginId.trim()}
              onClick={() =>
                void run(async () => {
                  setCodex(await pluginsApi.codexAdd(newPluginId.trim()));
                  setNewPluginId("");
                })
              }
            >
              {t("plugins.addPlugin")}
            </Button>
          </div>
          <div className="flex flex-col gap-2">
            {codex?.marketplaces.length === 0 && (
              <p className="text-sm text-muted-foreground">{t("plugins.emptyMarkets")}</p>
            )}
            {codex?.marketplaces.map((m) => (
              <div key={m.name} data-testid={`codex-mkt-row-${m.name}`} className="flex items-center gap-4 rounded-md border p-3">
                <div className="min-w-0 flex-1">
                  <div className="font-mono text-sm font-medium">{m.name}</div>
                  <div className="truncate text-sm text-muted-foreground">{m.source}</div>
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  data-testid={`codex-mkt-remove-${m.name}`}
                  onClick={() => void codexAction(() => pluginsApi.codexMarketplaceRemove(m.name))}
                >
                  {t("plugins.remove")}
                </Button>
              </div>
            ))}
          </div>
          <div className="flex gap-2">
            <Input
              data-testid="codex-mkt-add-input"
              value={newMarketplace}
              placeholder={t("plugins.addMarketplacePlaceholder")}
              onChange={(e) => setNewMarketplace(e.target.value)}
            />
            <Button
              data-testid="codex-mkt-add"
              disabled={busy || !newMarketplace.trim()}
              onClick={() =>
                void run(async () => {
                  setCodex(await pluginsApi.codexMarketplaceAdd(newMarketplace.trim()));
                  setNewMarketplace("");
                })
              }
            >
              {t("plugins.addMarketplace")}
            </Button>
          </div>
        </TabsContent>
        <TabsContent value="sideload" className="flex flex-col gap-4">
          <p className="text-sm text-muted-foreground" data-testid="sideload-desc">{t("plugins.sideload.desc")}</p>
          <div className="flex items-end gap-2">
            <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm" htmlFor="sideload-source">
              {t("plugins.sideload.sourceLabel")}
              <Input
                id="sideload-source"
                data-testid="sideload-source"
                value={sideSource}
                placeholder={t("plugins.sideload.sourcePlaceholder")}
                onChange={(e) => { setSideSource(e.target.value); setSidePreview(null); setSideReport(null); setAuthorFp(""); }}
              />
            </label>
            <Button
              type="button"
              variant="outline"
              data-testid="sideload-inspect"
              disabled={busy || !sideSource.trim()}
              onClick={() => void run(() => reinspect(sideSource.trim()))}
            >
              {t("plugins.sideload.inspect")}
            </Button>
          </div>

          {sideReport && (
            <p className="text-sm" data-testid="sideload-report">
              {t("plugins.sideload.installDone", { id: sideReport.package_id, version: sideReport.version })}
            </p>
          )}

          {sidePreview && (
            <div className="flex flex-col gap-2 rounded-md border p-3" data-testid="sideload-preview">
              <div className="flex items-center gap-2">
                <span className="font-mono text-sm font-medium">{pickLocalized(sidePreview.name, i18n.language)}</span>
                <Badge variant="outline">v{sidePreview.version}</Badge>
                {sigBadge(sidePreview)}
              </div>
              <div className="text-sm text-muted-foreground">{pickLocalized(sidePreview.description, i18n.language)}</div>
              <div className="text-sm">{t("plugins.sideload.authorLabel")}: {pickLocalized(sidePreview.author, i18n.language)}</div>
              {protocolLabels(sidePreview.protocols ?? [], t("plugins.pluginProtocol"), sidePreview.known_protocols).length > 0 && (
                <div className="text-sm" data-testid="sideload-protocols">
                  {t("plugins.entryColProtocol")}: {protocolLabels(sidePreview.protocols, t("plugins.pluginProtocol"), sidePreview.known_protocols).join(", ")}
                </div>
              )}
              <div className="text-sm font-mono break-all" data-testid="sideload-sha256">
                {t("plugins.sideload.sha256")}: {sidePreview.sha256}
              </div>
              {sidePreview.trusted && (
                <div className="text-sm font-mono" data-testid="sideload-author-fp">
                  {t("plugins.sideload.fingerprint")}: {sidePreview.author_fingerprint}
                </div>
              )}
              {sidePreview.permissions.length > 0 && (
                <div className="text-sm" data-testid="sideload-permissions">
                  {t("plugins.sideload.permissions")}: {sidePreview.permissions.join(", ")}
                </div>
              )}
              {(sidePreview.official || sidePreview.trusted) ? (
                <p className="text-sm text-muted-foreground">{t("plugins.sideload.trustedNote")}</p>
              ) : (
                <p className="text-sm text-destructive" data-testid="sideload-untrusted-note">
                  {t("plugins.sideload.untrustedNote")}
                </p>
              )}
              <Button
                type="button"
                data-testid="sideload-install"
                disabled={busy || !canInstall}
                onClick={sideInstall}
              >
                {t("plugins.sideload.install")}
              </Button>
            </div>
          )}

          <fieldset className="flex flex-col gap-2 rounded-md border p-3">
            <legend dir={i18n.dir()} className="w-full text-start text-sm font-medium" data-testid="sideload-author-title">
              {t("plugins.sideload.authorTitle")}
            </legend>
            <p className="text-sm text-muted-foreground">{t("plugins.sideload.authorNote")}</p>
            {authorFp && (
              <p className="text-sm font-mono" data-testid="sideload-imported-fp">
                {t("plugins.sideload.authorImported", { fp: authorFp })}
              </p>
            )}
            <textarea
              className="min-h-20 w-full rounded-md border bg-transparent p-2 font-mono text-sm"
              data-testid="sideload-author-key"
              placeholder={t("plugins.sideload.authorKeyPlaceholder")}
              value={authorKey}
              onChange={(e) => setAuthorKey(e.target.value)}
            />
            <div className="flex items-end gap-2">
              <label className="flex min-w-0 flex-1 flex-col gap-1 text-sm" htmlFor="sideload-author-alias">
                {t("plugins.sideload.authorAliasLabel")}
                <Input
                  id="sideload-author-alias"
                  data-testid="sideload-author-alias"
                  value={authorAlias}
                  placeholder={t("plugins.sideload.authorAliasPlaceholder")}
                  onChange={(e) => setAuthorAlias(e.target.value)}
                />
              </label>
              <Button type="button" variant="outline" data-testid="sideload-author-add" disabled={busy || !authorKey.trim()} onClick={addAuthor}>
                {t("plugins.sideload.authorAdd")}
              </Button>
            </div>
          </fieldset>

          <div className="flex flex-col gap-2">
            <p className="text-sm font-medium" data-testid="sideload-authors-title">{t("plugins.sideload.authorsTitle")}</p>
            {authors.length === 0 && <p className="text-sm text-muted-foreground">{t("plugins.sideload.noAuthors")}</p>}
            {authors.map((a) => (
              <div key={a.fingerprint} className="flex items-center gap-4 rounded-md border p-3" data-testid={`sideload-author-${a.fingerprint}`}>
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium">{a.alias || t("plugins.sideload.authorUnnamed")}</div>
                  <div className="font-mono text-sm text-muted-foreground">{a.fingerprint}</div>
                </div>
                <Button
                  size="sm"
                  variant="ghost"
                  disabled={busy}
                  data-testid={`sideload-author-remove-${a.fingerprint}`}
                  onClick={() => void run(async () => { await sideloadApi.removeAuthor(a.fingerprint); await refreshAuthors(); })}
                >
                  {t("plugins.remove")}
                </Button>
              </div>
            ))}
          </div>
        </TabsContent>
      </Tabs>
    </div>
  );
}
export default Plugins;
