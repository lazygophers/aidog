// ─── Skills 搜索安装子视图 ──────────────────────────────────
// Skills 页内子视图（本地 state 切换，非顶层 nav）。搜索驱动（skills.sh HTTP 端点 404，
// 仅 `npx skills find <kw>` 可用）。每条 catalog 条目可多选 agent 一次安装。
//
// CatalogEntry.id = `owner/repo@skill`，安装命令 `npx skills add <id> -a <slug> [-g] -y`
//（@skill 已选定子 skill，无需 -s）。

import { useState, useEffect, useCallback, useRef } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import {
  skillsApi,
  type SkillAgent,
  type SkillScope,
  type CatalogEntry,
} from "../services/api";
import "./Mcp/wb.css";
import "./skillViews.css";

const AGENTS: SkillAgent[] = ["claude", "codex"];

interface Props {
  scope: SkillScope;
  /** 已装 skill name 集合（用于标记「已装」并禁重复安装）。 */
  installedNames: Set<string>;
  writeReady: boolean;
  onBack: () => void;
  onInstalled: () => void;
}

export function SkillInstallView({
  scope,
  installedNames,
  writeReady,
  onBack,
  onInstalled,
}: Props) {
  const { t } = useTranslation();

  const [keyword, setKeyword] = useState("");
  const [results, setResults] = useState<CatalogEntry[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // 每条 catalog 的 agent 选择（id → 选中 agents），默认全选。
  const [selected, setSelected] = useState<Map<string, Set<SkillAgent>>>(new Map());
  // 批量安装勾选集合（catalog id）。
  const [checked, setChecked] = useState<Set<string>>(new Set());
  // 正在安装的条目 id（非 null 时禁并发）。
  const [busyId, setBusyId] = useState<string | null>(null);
  const [message, setMessage] = useState<string | null>(null);

  // debounce 搜索（350ms）。
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const doSearch = useCallback(
    async (kw: string) => {
      const k = kw.trim();
      if (k === "") {
        setResults([]);
        setError(null);
        setLoading(false);
        return;
      }
      setLoading(true);
      setError(null);
      try {
        const list = await skillsApi.search(k);
        setResults(list);
        // 初始化每条默认全选 agent。
        setSelected((prev) => {
          const next = new Map(prev);
          for (const e of list) {
            if (!next.has(e.id)) next.set(e.id, new Set(AGENTS));
          }
          return next;
        });
      } catch (e: any) {
        setError(e?.toString?.() ?? String(e));
        setResults([]);
      } finally {
        setLoading(false);
      }
    },
    []
  );

  useEffect(() => {
    if (debounceRef.current) clearTimeout(debounceRef.current);
    debounceRef.current = setTimeout(() => doSearch(keyword), 350);
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
    };
  }, [keyword, doSearch]);

  const toggleAgent = (id: string, agent: SkillAgent) => {
    setSelected((prev) => {
      const next = new Map(prev);
      const set = new Set(next.get(id) ?? []);
      if (set.has(agent)) set.delete(agent);
      else set.add(agent);
      next.set(id, set);
      return next;
    });
  };

  const handleInstall = async (entry: CatalogEntry) => {
    const agents = selected.get(entry.id);
    if (!agents || agents.size === 0) return;
    setBusyId(entry.id);
    setMessage(null);
    try {
      const res = await skillsApi.install(
        entry.id,
        Array.from(agents),
        scope
      );
      if (res.success) {
        setMessage(
          t("skills.install.installSuccess", {
            name: entry.name,
            defaultValue: "Installed {{name}}",
          })
        );
        onInstalled();
      } else {
        setMessage(
          res.stderr?.trim() ||
            res.stdout?.trim() ||
            t("skills.install.installFailed", {
              defaultValue: "Installation failed",
            })
        );
      }
    } catch (e: any) {
      setMessage(e?.toString?.() ?? String(e));
    } finally {
      setBusyId(null);
    }
  };

  const toggleChecked = (id: string) => {
    setChecked((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  // 批量安装勾选项：按各条 agent 选择分组（同组 agents 相同 → 一次 installBatch，
  // 后端再把同仓库合并成单次 npx 调用）。结果按组聚合 ok/fail。
  const handleInstallBatch = async () => {
    const entries = effectiveResults.filter((e) => checked.has(e.id));
    if (entries.length === 0) return;
    setBusyId("__batch__");
    setMessage(null);
    const groups = new Map<string, { ids: string[]; agents: SkillAgent[] }>();
    for (const e of entries) {
      const agents = Array.from(selected.get(e.id) ?? []);
      if (agents.length === 0) continue;
      const key = [...agents].sort().join(",");
      const g = groups.get(key) ?? { ids: [], agents };
      g.ids.push(e.id);
      groups.set(key, g);
    }
    let ok = 0;
    let fail = 0;
    for (const g of groups.values()) {
      try {
        const res = await skillsApi.installBatch(g.ids, g.agents, scope);
        if (res.success) ok += g.ids.length;
        else {
          fail += g.ids.length;
          setMessage(res.stderr?.trim() || res.stdout?.trim() || t("skills.install.installFailed", { defaultValue: "Installation failed" }));
        }
      } catch (e: any) {
        fail += g.ids.length;
        setMessage(e?.toString?.() ?? String(e));
      }
    }
    setBusyId(null);
    if (ok > 0 && fail === 0) {
      setMessage(t("skills.importOk", { defaultValue: "Imported {{count}} skill(s)", count: ok }));
    } else if (fail > 0 && ok > 0) {
      setMessage(t("skills.importPartial", { defaultValue: "Success {{ok}}, failed {{fail}}", ok, fail }));
    }
    if (ok > 0) {
      setChecked(new Set());
      onInstalled();
    }
  };

  const effectiveResults = results;
  const hasKeyword = keyword.trim() !== "";

  return (
    <div className="sk-ins" data-testid="skill-install-view">
      {/* 批量安装全页 loading（portal 到 document.body，fixed 全屏遮罩） */}
      {busyId === "__batch__" && createPortal(
        <div className="sk-busy"><div><i />{t("skills.install.installing", { defaultValue: "Installing…" })}</div></div>,
        document.body,
      )}
      <div className="ins-sh" style={{ marginTop: 18 }}>
        <h3 style={{ fontFamily: "var(--font-display)", fontSize: 20, fontWeight: 700 }}>{t("skills.install.title", { defaultValue: "Add Skills" })}</h3>
        {loading && <small>{t("skills.install.searching", { defaultValue: "Searching…" })}</small>}
      </div>

      <div className="bar">
        <button
          type="button"
          className="ins-btn g"
          onClick={onBack}
          disabled={busyId !== null}
          title={t("skills.install.back", { defaultValue: "← Back" })}
        >
          {t("skills.install.back", { defaultValue: "← Back" })}
        </button>
        <input
          className="ins-in"
          value={keyword}
          onChange={(e) => setKeyword(e.target.value)}
          placeholder={t("skills.install.searchPlaceholder", {
            defaultValue: "Search skills by keyword (e.g. git, docs, deploy)",
          })}
          autoFocus
        />
        {/* 批量安装（勾选 ≥1 时可用） */}
        <button
          type="button"
          className="ins-btn"
          disabled={busyId !== null || !writeReady || checked.size === 0}
          onClick={() => { void handleInstallBatch(); }}
        >
          {busyId === "__batch__"
            ? t("skills.install.installing", { defaultValue: "Installing…" })
            : t("skills.install.installSelected", { defaultValue: "Install selected ({{count}})", count: checked.size })}
        </button>
      </div>

      {message && <div className="wb-msg ok" role="status">{message}</div>}
      {error && (
        <div className="wb-msg err" role="alert">
          {t("skills.install.loadFailed", { defaultValue: "Failed to load" })}: {error}
        </div>
      )}
      {!loading && !error && !hasKeyword && (
        <div className="ins-empty">
          {t("skills.install.emptyHint", { defaultValue: "Type a keyword to search for installable skills" })}
        </div>
      )}
      {!loading && !error && hasKeyword && effectiveResults.length === 0 && (
        <div className="ins-empty">{t("skills.install.noResults", { defaultValue: "No results" })}</div>
      )}

      {/* 结果列表（loading 时隐藏旧数据，避免与新"搜索中"提示并列误导） */}
      {!loading && effectiveResults.length > 0 && (
        <div style={{ borderTop: "1px solid var(--border)", marginTop: 12 }}>
          {effectiveResults.map((entry) => (
            <CatalogRow
              key={entry.id}
              entry={entry}
              agents={selected.get(entry.id) ?? new Set<SkillAgent>()}
              already={installedNames.has(entry.name)}
              checked={checked.has(entry.id)}
              busyId={busyId}
              writeReady={writeReady}
              onToggle={toggleAgent}
              onCheck={toggleChecked}
              onInstall={handleInstall}
            />
          ))}
        </div>
      )}
    </div>
  );
}

// ─── 单行 Catalog ───

interface CatalogRowProps {
  entry: CatalogEntry;
  agents: Set<SkillAgent>;
  already: boolean;
  checked: boolean;
  busyId: string | null;
  writeReady: boolean;
  onToggle: (id: string, agent: SkillAgent) => void;
  onCheck: (id: string) => void;
  onInstall: (entry: CatalogEntry) => void;
}

function CatalogRow({ entry, agents, already, checked, busyId, writeReady, onToggle, onCheck, onInstall }: CatalogRowProps) {
  const { t } = useTranslation();
  const noAgent = agents.size === 0;
  const installing = busyId === entry.id;
  const otherBusy = busyId !== null && !installing;
  const disabled = installing || otherBusy || !writeReady || already || noAgent;
  return (
    <div className="sk-row" data-testid="skill-catalog-row">
      {/* 批量安装勾选 */}
      <input
        type="checkbox"
        aria-label={t("skills.install.installSelected", { defaultValue: "Install selected ({{count}})", count: 1 })}
        checked={checked}
        disabled={busyId !== null}
        onChange={() => onCheck(entry.id)}
      />
      <div className="nm">
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <b>{entry.name}</b>
          {already && <span className="ins-tag">{t("skills.install.installed", { defaultValue: "Installed" })}</span>}
        </div>
        <span className="id" dir="ltr">{entry.id}</span>
        {entry.description && <span className="ds">{entry.description}</span>}
        {entry.repo_url && <a href={entry.repo_url} target="_blank" rel="noreferrer">{entry.repo_url}</a>}
      </div>
      {/* agent 选择 */}
      <div className="ag">
        <span className="st">{t("skills.install.selectAgent", { defaultValue: "Install to" })}:</span>
        {AGENTS.map((a) => (
          <button
            key={a}
            type="button"
            className={`wb-chip ${agents.has(a) ? "on" : "off"}`}
            aria-pressed={agents.has(a)}
            onClick={() => onToggle(entry.id, a)}
            title={t(`skills.agent.${a}`, a)}
          ><i />{t(`skills.agent.${a}`, a)}</button>
        ))}
      </div>
      <button
        type="button"
        className="ins-btn"
        disabled={disabled}
        onClick={() => onInstall(entry)}
        title={otherBusy ? t("skills.install.busyOther", { defaultValue: "Waiting for current installation to finish" }) : undefined}
      >
        {installing
          ? t("skills.install.installing", { defaultValue: "Installing…" })
          : already
            ? t("skills.install.installed", { defaultValue: "Installed" })
            : t("skills.install.install", { defaultValue: "Install" })}
      </button>
    </div>
  );
}
