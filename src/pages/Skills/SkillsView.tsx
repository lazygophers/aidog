import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { SkillInstallView } from "../SkillInstallView";
import { formatRelativeTime } from "../../utils/formatters";
import { AGENTS } from "./constants";
import { skillCatalogId } from "./share";
import type { SkillsData } from "./useSkillsData";
import type { SkillInfo, SkillAgent } from "../../services/api";
import { Plus, RefreshCw, Share2 } from "lucide-react";
import { AgentChip, Av, HBtn, MoreMenu, SearchInput, useUnits } from "../Mcp/wb";
import { FloatNotice, InsightPage, PageHead, Readouts, Seg, TableWrap } from "@/components/stats/insight";
import { PluginOriginBadge, usePluginOrigins } from "@/components/PluginOrigin";

const AGENT_CODE: Record<string, string> = { claude: "CC", "claude-code": "CC", codex: "CX", "gemini-cli": "GM", opencode: "OC" };

/**
 * 主列表视图（J3 扩展与工作台稿）：页头 + 读数条 + 范围/启用态/搜索筛选条 + 细线表格 + install 子视图。
 * 设计稿没有的「全部启用到某客户端」收进页头「…」菜单；批量卸载所选在勾选后出现在筛选条。
 */
export function SkillsView({ s }: { s: SkillsData }) {
  const {
    t, env, scopeKind, setScopeKind, projectPath, setProjectPath, writeReady, scopeInvalid, pickProjectDir,
    scope, subView, setSubView, installed, installedLoading, refreshing, refreshInstalled, filteredInstalled,
    searchQuery, setSearchQuery, enabledFilter, setEnabledFilter, total, agentCounts, busyKey, message, setMessage,
    handleToggle, handleUpdate, handleEnableAll, setConfirmUninstall, setAlignOpen,
    setUninstallTarget, setPasteOpen, setPasteText, setDetailTarget, handleShare,
    selectedNames, toggleSelected, setConfirmUninstallBatch, updateCheck,
  } = s;
  const origins = usePluginOrigins("skills");
  const u = useUnits();
  const disabledAll = !writeReady || scopeInvalid || busyKey !== null;
  const sources = new Set(installed.map((k) => k.source).filter(Boolean));
  const typeCounts = new Map<string, number>();
  for (const k of installed) if (k.source_type) typeCounts.set(k.source_type, (typeCounts.get(k.source_type) ?? 0) + 1);
  const enabledEntries = installed.reduce((n, k) => n + k.enabled_agents.length, 0);

  return (
    <InsightPage testId="skills-page" flat>
      {/* 批量卸载全页 loading（portal 到 document.body，fixed 全屏遮罩） */}
      {busyKey === "__uninstall_batch__" && createPortal(
        <div style={{ position: "fixed", inset: 0, zIndex: 400, display: "flex", alignItems: "center", justifyContent: "center", background: "rgba(0, 0, 0, 0.25)" }}>
          <div className="glass-elevated" style={{ padding: "24px 32px", fontSize: 14, display: "flex", alignItems: "center", gap: 12 }}>
            <span style={{ width: 16, height: 16, borderRadius: "50%", border: "2px solid var(--border)", borderTopColor: "var(--accent)", animation: "spin 0.8s linear infinite", flexShrink: 0 }} />
            {t("skills.uninstalling", "Uninstalling…")}
          </div>
        </div>,
        document.body,
      )}

      <PageHead title={t("skills.title", "Skills")} sub={t("skills.pageDesc", "Manage skills for every AI client in one place and write them to each skills directory by toggle.")}>
        {subView === "list" && (<>
        <HBtn icon={RefreshCw} disabled={scopeInvalid || busyKey !== null || refreshing} onClick={() => refreshInstalled()} data-testid="skills-refresh">
          {refreshing ? t("skills.refreshing", "Refreshing…") : t("skills.refresh", "Refresh")}
        </HBtn>
        <HBtn icon={Share2} disabled={busyKey !== null} onClick={() => { setPasteText(""); setMessage(null); setPasteOpen(true); }} data-testid="skills-import-share">{t("skills.importFromShare", "Import from share")}</HBtn>
        <HBtn disabled={disabledAll} onClick={() => handleUpdate()} data-testid="skills-update-all">
          {busyKey === "__update__" ? t("skills.updating", "Updating…") : t("skills.updateAll", "Update All")}
        </HBtn>
        <HBtn icon={Plus} primary disabled={disabledAll} onClick={() => setSubView("install")} data-testid="skills-add">{t("skills.install.addLabel", "Add")}</HBtn>
        <MoreMenu
          testId="skills-more"
          items={[
            ...AGENTS.map((a) => ({
              key: `enableall-${a}`,
              label: t("skills.enableAllFor", "Enable all for {{agent}}", { agent: t(`skills.agent.${a}`, a) }),
              disabled: disabledAll || installed.length === 0 || agentCounts[a] === installed.length,
              onSelect: () => handleEnableAll(a),
            })),
            {
              key: "align",
              separatorBefore: true,
              label: busyKey === "__align__" ? t("skills.aligning", "Aligning…") : t("skills.alignTitle", "Align Config"),
              disabled: disabledAll || installed.length === 0,
              onSelect: () => setAlignOpen(true),
            },
            {
              key: "uninstall-all",
              danger: true,
              label: busyKey === "__uninstall__" ? t("skills.uninstalling", "Uninstalling…") : t("skills.uninstallAll", "Uninstall All"),
              disabled: disabledAll || installed.length === 0,
              onSelect: () => setConfirmUninstall(true),
            },
          ]}
        />
        </>)}
      </PageHead>

      {subView === "list" && (
        <>
          <Readouts
            testId="skills-readouts"
            items={[
              { key: "total", label: t("skills.total", "Total installed"), value: total, unit: u.item, sub: scopeKind === "global" ? t("skills.ro.scopeGlobalSub", "User scope (global)") : t("skills.ro.scopeProjectSub", "Project scope") },
              { key: "on", label: t("skills.ro.enabledEntries", "Enabled entries"), value: enabledEntries, unit: u.entry, sub: t("skills.ro.enabledSub", "by skill × client") },
              { key: "src", label: t("skills.ro.sourcesTitle", "Sources"), value: sources.size, unit: u.kind, sub: [...typeCounts].map(([k, n]) => `${k} ${n}`).join(" · ") || "—" },
              {
                key: "upd", testId: "skills-ro-updatable", label: t("skills.ro.updatable", "Updatable"),
                value: updateCheck?.ok ? updateCheck.updates.length : "—", unit: updateCheck?.ok ? u.item : undefined,
                sub: updateCheck?.ok
                  ? (updateCheck.new_available.length ? t("skills.ro.newAvailable", "{{count}} new in sources", { count: updateCheck.new_available.length }) : "—")
                  : (updateCheck?.error?.trim() || "—"),
              },
            ]}
          />

          {env && !env.npx_available && (
            <div className="wb-box nt" data-testid="skills-env-missing">{t("skills.envMissing", "npx / Node.js not detected. Install and update are unavailable. Please install Node.js first.")}</div>
          )}

          <div className="ins-fb" data-testid="skills-filters">
            <Seg
              label={t("skills.scope", "Scope")}
              value={scopeKind}
              onChange={(v) => setScopeKind(v)}
              options={[
                { id: "global", label: t("skills.scopeGlobal", "User (global)"), testId: "skills-scope-global" },
                { id: "project", label: t("skills.scopeProject", "Project"), testId: "skills-scope-project" },
              ]}
            />
            <Seg
              label={t("skills.filterAll", "All")}
              value={enabledFilter}
              onChange={(v) => setEnabledFilter(v)}
              options={[
                { id: "all", label: t("skills.filterAll", "All"), testId: "skills-filter-all" },
                { id: "enabled", label: t("skills.filterEnabled", "Enabled"), testId: "skills-filter-enabled" },
                { id: "disabled", label: t("skills.filterDisabled", "Disabled"), testId: "skills-filter-disabled" },
              ]}
            />
            {installed.length > 0 && (
              <SearchInput placeholder={t("skills.searchPlaceholder", "Search skills...")} value={searchQuery} onChange={(e) => setSearchQuery(e.target.value)} data-testid="skills-search" />
            )}
            <span className="gap" />
            {selectedNames.size > 0 && (
              <button type="button" className="ins-btn dg" disabled={disabledAll} onClick={() => setConfirmUninstallBatch(true)} data-testid="skills-uninstall-selected">
                {busyKey === "__uninstall_batch__" ? t("skills.uninstalling", "Uninstalling…") : t("skills.uninstallSelected", "Uninstall selected ({{count}})", { count: selectedNames.size })}
              </button>
            )}
          </div>
          {scopeKind === "project" && (
            <div className="ins-fb" style={{ marginTop: 8 }}>
              <input className="ins-in" style={{ flex: 1, maxWidth: 560 }} aria-label={t("skills.projectPathLabel", "Project directory")} placeholder={t("skills.projectPathPlaceholder", "Absolute project directory path")} value={projectPath} onChange={(e) => setProjectPath(e.target.value)} data-testid="skills-project-path" />
              <button type="button" className="ins-btn g" onClick={pickProjectDir}>{t("skills.browse", "Browse…")}</button>
            </div>
          )}

          <div className="ins-s2" style={{ marginTop: 12 }}>
            {installedLoading ? (
              <div className="ins-empty">{t("status.loading", "Loading...")}</div>
            ) : installed.length === 0 ? (
              <div className="ins-empty">{t("skills.installedEmpty", "No skills installed in this scope")}</div>
            ) : filteredInstalled.length === 0 ? (
              <div className="ins-empty">{t("skills.searchEmpty", "No matching skills")}</div>
            ) : (
              <TableWrap>
                <table className="ins-lt" data-testid="skills-table">
                  <thead>
                    <tr>
                      <th style={{ width: 30 }} />
                      <th>{t("skills.col.name", "Name")}</th>
                      <th>{t("skills.col.source", "Source")}</th>
                      <th>{t("skills.col.agents", "Enabled for")}</th>
                      <th className="r">{t("skills.col.actions", "Actions")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {filteredInstalled.map((skill) => (
                      <SkillRow
                        key={skill.name}
                        skill={skill}
                        busyKey={busyKey}
                        origin={origins[skill.name]}
                        writeReady={writeReady}
                        selected={selectedNames.has(skill.name)}
                        onSelect={toggleSelected}
                        onToggle={handleToggle}
                        onDetail={setDetailTarget}
                        onShare={handleShare}
                        onUninstall={setUninstallTarget}
                      />
                    ))}
                  </tbody>
                </table>
              </TableWrap>
            )}
          </div>
        </>
      )}

      {subView === "install" && (
        <SkillInstallView
          scope={scope}
          installedNames={new Set(installed.map((k) => k.name))}
          writeReady={writeReady}
          onBack={() => setSubView("list")}
          onInstalled={refreshInstalled}
        />
      )}

      <FloatNotice message={message ?? ""} tone="ok" onClose={() => setMessage(null)} testId="skills-message" />
    </InsightPage>
  );
}

// ─── 单行 Skill ───

interface SkillRowProps {
  skill: SkillInfo;
  busyKey: string | null;
  /** 所属插件（由 Claude 插件捆绑包分发时）。 */
  origin?: string;
  writeReady: boolean;
  selected: boolean;
  onSelect: (name: string) => void;
  onToggle: (skill: SkillInfo, agent: SkillAgent) => void;
  onDetail: (skill: SkillInfo) => void;
  onShare: (skill: SkillInfo) => void;
  onUninstall: (skill: SkillInfo) => void;
}

function SkillRow({ skill, busyKey, origin, writeReady, selected, onSelect, onToggle, onDetail, onShare, onUninstall }: SkillRowProps) {
  const { t } = useTranslation();
  const srcUrl = skill.source_url ?? (skill.source ? `https://github.com/${skill.source}` : "");
  return (
    <tr data-testid={`skill-row-${skill.name}`} style={{ height: 54 }}>
      <td>
        <input
          type="checkbox"
          aria-label={t("skills.uninstallSelected", "Uninstall selected ({{count}})", { count: 1 })}
          checked={selected}
          disabled={busyKey !== null}
          onChange={() => onSelect(skill.name)}
          style={{ width: 15, height: 15, cursor: "pointer", accentColor: "var(--accent)" }}
        />
      </td>
      <td style={{ maxWidth: 420 }}>
        <span className="wb-nm">
          <Av name={skill.name} />
          <div>
            <b>
              <button type="button" className="wb-lnk" style={{ color: "var(--foreground)", fontSize: 14 }} title={t("skills.detail.view", "View Details")} onClick={() => onDetail(skill)}>{skill.name}</button>
              {" "}<PluginOriginBadge plugin={origin} testId={`skill-plugin-${skill.name}`} />
            </b>
            {skill.description?.trim() && <small title={skill.description}>{skill.description}</small>}
          </div>
        </span>
      </td>
      <td style={{ maxWidth: 260 }}>
        {skill.source ? (
          <a
            href={srcUrl}
            target="_blank"
            rel="noreferrer"
            className="wb-mono"
            title={skill.source_url ?? skill.source}
            style={{ color: "var(--foreground)", textDecoration: "none", display: "block", overflow: "hidden", textOverflow: "ellipsis" }}
            onClick={(e) => { e.preventDefault(); window.open(srcUrl, "_blank"); }}
          >{skill.source}</a>
        ) : <span className="wb-mono">—</span>}
        <small style={{ display: "block", fontSize: 14, color: "var(--muted-foreground)" }}>
          {skill.plugin_name ? `plugin: ${skill.plugin_name} · ` : ""}
          {skill.source_type ? t("skills.sourceKind", "{{type}} · updated {{when}}", { type: ["catalog", "git", "github"].includes(skill.source_type) ? t("skills.srcGit", "git repo") : skill.source_type, when: skill.updated_at ? formatRelativeTime(skill.updated_at) : "—" }) : (skill.updated_at ? formatRelativeTime(skill.updated_at) : "—")}
        </small>
      </td>
      <td>
        <span className="wb-ag">
          {AGENTS.map((a) => {
            const enabled = skill.enabled_agents.includes(a);
            const label = t(`skills.agent.${a}`, a);
            const aria = enabled ? t("skills.disableAgent", "Disable {{agent}}", { agent: label }) : t("skills.enableAgent", "Enable {{agent}}", { agent: label });
            return <AgentChip key={a} code={AGENT_CODE[a]} on={enabled} title={aria} busy={!writeReady || busyKey !== null} onClick={() => onToggle(skill, a)} testId={`skill-toggle-${skill.name}-${a}`} />;
          })}
          {/* pi 是静态徽标不是开关：pi 原生扫公共 skill 目录，没有 per-skill 启停概念 */}
          <span className="wb-chip sq" style={{ cursor: "default" }} title={t("skills.piAlwaysOnHint", "pi scans the shared skill directory; no per-skill enabling needed")}>{t("skills.piOn", "pi always on")}</span>
        </span>
      </td>
      <td className="r">
        <span className="wb-act">
          <button type="button" onClick={() => onDetail(skill)} title={t("skills.detail.view", "View Details")}>{t("skills.act.detail", "Details")}</button>
          {skillCatalogId(skill) && <button type="button" onClick={() => onShare(skill)} title={t("skills.share", "Share")}>{t("skills.share", "Share")}</button>}
          <button type="button" className="dg" disabled={!writeReady || busyKey !== null} onClick={() => onUninstall(skill)} title={t("skills.uninstall", "Uninstall")}>
            {busyKey === `__uninstall_single_${skill.name}__` ? t("skills.uninstalling", "Uninstalling…") : t("skills.uninstall", "Uninstall")}
          </button>
        </span>
      </td>
    </tr>
  );
}
