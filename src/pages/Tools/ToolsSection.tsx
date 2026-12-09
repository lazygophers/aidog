// ─── 「扩展 → 工具」页容器（票 57-03 拆分后）：rail 状态总览 + 未保存拦截 + 三卡装配 ──
// 卡片展示与草稿变换在 SearchCard / FetchCard / InstallCard；草稿 / 快照 / dirty /
// 保存样板在 useMcpToolsCard（hook 挂在容器层，rail 切换不卸载状态，行为与拆分前一致）。
// 设置键 scope=mcp_tools / key=settings。读取走 mcp_tools_settings_get（票 57-01 读时迁移）；
// keys 路径保持 `keys` 结尾（管理接口脱敏按该后缀匹配，secret_fields.rs）；api_key / keys
// 一律密码框（默认隐藏），加载回填的 `***` 提交原样保持原值。保存走 settingsApi
// （settings_set），SECRET_PATHS 脱敏 + RESTORERS 回填；每卡保存前重新 settingsApi.get
// 只覆盖本卡字段（读-改-写，防两卡互相覆盖）。
import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import { mcpApi } from "../../services/api/mcp";
import { mcpToolsApi, searchApi, type SearchSource, type SearchSourceStat, type SearxInstance } from "../../services/api/search";
import { registerNavGuard } from "../../utils/navGuard";
import { Button } from "../../components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../../components/ui/dialog";
import { InsightPage, PageHead, Tag } from "../../components/stats/insight";
import "./tl.css";
import { FetchCard, type FetchDraft } from "./FetchCard";
import { InstallCard } from "./InstallCard";
import { SearchCard, cleanSearch, linesOf, readSearch, type SearchDraft, type SearxController } from "./SearchCard";
import { useMcpToolsCard, type ToolsCardId } from "./useToolsCard";

export type ToolId = "web_search" | "web_fetch";
export type ToolState = "configured" | "unconfigured" | "disabled";

const readFetchView = (f: unknown): FetchDraft => {
  const v = (f ?? {}) as { enabled?: unknown; format?: unknown };
  return {
    enabled: typeof v.enabled === "boolean" ? v.enabled : true,
    format: v.format === "html" || v.format === "text" ? v.format : "markdown",
  };
};

/**
 * 工具状态判定（纯函数，rail 三态）。可用来源 = 免 key 引擎，或 key 服务且
 * `services[id].keys` 至少一个非空（脱敏 `***` 视为非空）。keyedIds = key 服务 id 集，
 * 由 `searchApi.sources()` 的 kind 派生（缺省空集 = 全部按免 key 处理）。
 */
export function toolStatus(
  tool: ToolId,
  settings: unknown,
  keyedIds: ReadonlySet<string> = new Set(),
): ToolState {
  const s = (settings ?? {}) as Record<string, any>;
  if (tool === "web_search") {
    if (s.search?.enabled === false) return "disabled";
    const sources: string[] = Array.isArray(s.search?.sources) ? s.search.sources : [];
    const services = (s.search?.services ?? {}) as Record<string, { keys?: string[] }>;
    const usable = sources.some(
      (id) => !keyedIds.has(id) || (services[id]?.keys ?? []).some((k) => k && k.trim() !== ""),
    );
    return usable ? "configured" : "unconfigured";
  }
  if (tool === "web_fetch") {
    return s.fetch?.enabled === false ? "disabled" : "configured";
  }
  return "unconfigured";
}

/** 状态标签（页头概览）：已配置 / 未配置 / 已停用。 */
function StatusPill({ tool, state }: { tool: ToolId; state: ToolState }) {
  const { t } = useTranslation();
  return (
    <span data-testid={`tools-status-${tool}`} data-state={state}>
      <Tag tone={state === "configured" ? "ok" : state === "disabled" ? "wr" : undefined}>
        {t(tool === "web_search" ? "tools.card.search" : "tools.card.fetch")} · {t(`tools.status.${state}`)}
      </Tag>
    </span>
  );
}

export function ToolsSection() {
  const { t } = useTranslation();
  const [loadError, setLoadError] = useState("");
  const searchCard = useMcpToolsCard<SearchDraft>((v) => readSearch(v?.search), (d) => ({ search: cleanSearch(d) }));
  const fetchCard = useMcpToolsCard<FetchDraft>((v) => readFetchView(v?.fetch), (d) => ({ fetch: d }));
  const [sourceList, setSourceList] = useState<SearchSource[]>([]);
  const [sourceStats, setSourceStats] = useState<Record<string, SearchSourceStat>>({});
  const [pendingNav, setPendingNav] = useState<{ proceed: () => void; cancel?: () => void } | null>(null);
  const [savedCard, setSavedCard] = useState<ToolsCardId | "">("");
  // 最近一次持久化的卡值：rail 状态按已存配置算，草稿改动不影响状态显示
  const [saveError, setSaveError] = useState("");
  const [revealed, setRevealed] = useState<ReadonlySet<string>>(new Set());
  // SearXNG 公共实例（只在点按钮时拉一次）
  const [searxList, setSearxList] = useState<SearxInstance[]>([]);
  const [searxBusy, setSearxBusy] = useState(false);
  const [searxError, setSearxError] = useState("");
  const [searxAdd, setSearxAdd] = useState("");
  // 行集合会话内累积（known）：已启用 URL ∪ 刷新拉到的公共实例 ∪ 手动添加，去重保序；
  // 「全不选」清空启用集后行仍显示（known 不丢），删行才从 known 移除
  const [searxKnown, setSearxKnown] = useState<string[]>([]);
  useEffect(() => {
    setSearxKnown((prev) => {
      const seen = new Set(prev);
      const rows = [...prev];
      for (const u of [...linesOf(searchCard.draft.searxRaw), ...searxList.map((x) => x.url)]) {
        if (!seen.has(u)) {
          seen.add(u);
          rows.push(u);
        }
      }
      return rows.length === prev.length ? prev : rows;
    });
  }, [searchCard.draft.searxRaw, searxList]);
  const enabledUrls = useMemo(() => new Set(linesOf(searchCard.draft.searxRaw)), [searchCard.draft.searxRaw]);
  const [installing, setInstalling] = useState(false);
  const [installMsg, setInstallMsg] = useState("");
  const [installOk, setInstallOk] = useState(false);

  const load = useCallback(async () => {
    try {
      // 票 57-01：读走 mcp_tools_settings_get——后端读时迁移旧形状，返回永远是新形状。
      const v = await mcpToolsApi.settings();
      searchCard.init(v ?? null);
      fetchCard.init(v ?? null);
      setSavedCard("");
      setSaveError("");
      setLoadError("");
    } catch (e) {
      setLoadError(String(e));
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- init 稳定（read 为模块级函数）
  }, []);
  useEffect(() => { void load(); }, [load]);

  // 来源清单（后端唯一真值源 search_sources）
  useEffect(() => {
    let alive = true;
    searchApi.sources().then((l) => { if (alive) setSourceList(l); }).catch(() => {});
    return () => { alive = false; };
  }, []);

  // 近 7 天来源统计（search_source_stats）：失败 / 缺失保持空表，行内显示占位
  useEffect(() => {
    let alive = true;
    Promise.resolve().then(() => searchApi.sourceStats())
      .then((l) => { if (alive) setSourceStats(Object.fromEntries((l ?? []).map((x) => [x.id, x]))); })
      .catch(() => {});
    return () => { alive = false; };
  }, []);

  const keyedIds = useMemo(
    () => new Set(sourceList.filter((s) => s.kind === "keyed").map((s) => s.id)),
    [sourceList],
  );

  const dirty = {
    search: searchCard.dirty,
    fetch: fetchCard.dirty,
  };
  const unsavedCount = Number(dirty.search) + Number(dirty.fetch);

  // 未保存离开拦截：页面级一个 dirty 汇总，挂载期间只此一个 guard（last wins）
  useEffect(() => {
    if (unsavedCount === 0) return;
    return registerNavGuard((proceed, cancel) => setPendingNav({ proceed, cancel }));
  }, [unsavedCount]);

  const discardAndLeave = () => {
    const proceed = pendingNav?.proceed;
    setPendingNav(null);
    void load();
    proceed?.(); // 先放行导航（同步），草稿还原由 load 异步完成
  };

  // 每卡保存：hook 内部保存前重新 get，只覆盖本卡字段（读-改-写）。
  // 生图卡已移除（票 08）：generate_image 走平台分组的生图模型链；存量 `image` 键
  // 不在此清理（后端 serde 忽略未知字段，polish 归票 11）。
  const saveCard = async (card: ToolsCardId) => {
    setSavedCard("");
    setSaveError("");
    try {
      await (card === "search" ? searchCard.save() : fetchCard.save());
      setSavedCard(card);
    } catch (e) {
      setSaveError(String(e));
    }
  };

  // ── SearXNG 行控制器（状态在容器，动作传给搜索卡）──
  const toggleReveal = (keyId: string) =>
    setRevealed((prev) => {
      const next = new Set(prev);
      if (next.has(keyId)) next.delete(keyId);
      else next.add(keyId);
      return next;
    });

  const [searxTest, setSearxTest] = useState<Record<string, { testing: boolean; seconds: number | null; fail: boolean }>>({});

  const testSearx = async (url: string) => {
    setSearxTest((m) => ({ ...m, [url]: { testing: true, seconds: null, fail: false } }));
    try {
      const seconds = await searchApi.searxTest(url);
      setSearxTest((m) => ({ ...m, [url]: { testing: false, seconds, fail: false } }));
    } catch {
      setSearxTest((m) => ({ ...m, [url]: { testing: false, seconds: null, fail: true } }));
    }
  };
  const [searxAllBusy, setSearxAllBusy] = useState(false);
  const testSearxAll = async () => {
    setSearxAllBusy(true);
    try {
      let next = 0;
      await Promise.all(Array.from({ length: Math.min(5, searxKnown.length) }, async () => {
        while (next < searxKnown.length) {
          const url = searxKnown[next++];
          await testSearx(url);
        }
      }));
    } finally {
      setSearxAllBusy(false);
    }
  };
  const searxAddUrl = () => {
    const u = searxAdd.trim();
    if (u === "") return;
    searchCard.setDraft((s) => ({ ...s, searxRaw: [...new Set([...linesOf(s.searxRaw), u])].join("\n") }));
    setSearxAdd("");
  };
  const searxDelRow = (url: string) => {
    searchCard.setDraft((s) => ({ ...s, searxRaw: linesOf(s.searxRaw).filter((l) => l !== url).join("\n") }));
    setSearxList((l) => l.filter((x) => x.url !== url));
    setSearxKnown((k) => k.filter((x) => x !== url));
    setSearxTest((m) => {
      if (!(url in m)) return m;
      const n = { ...m };
      delete n[url];
      return n;
    });
  };

  const refreshSearx = async () => {
    setSearxBusy(true);
    setSearxError("");
    try {
      setSearxList(await searchApi.searxInstances());
    } catch (e) {
      setSearxError(String(e));
    } finally {
      setSearxBusy(false);
    }
  };

  const install = async () => {
    setInstalling(true);
    setInstallMsg("");
    try {
      const r = await mcpApi.selfInstall();
      setInstallOk(true);
      setInstallMsg(
        t("tools.installed", "Written to {{name}} ({{agents}}) config — restart the agent to take effect", {
          name: r.name,
          agents: r.agents.join(", "),
        }),
      );
    } catch (e) {
      setInstallOk(false);
      setInstallMsg(String(e));
    } finally {
      setInstalling(false);
    }
  };

  // ── rail 状态（按已存值）──
  const liveSettings = useMemo(
    () => ({ search: searchCard.saved, fetch: fetchCard.saved }),
    [searchCard.saved, fetchCard.saved],
  );
  const statusOf = (tool: ToolId) => toolStatus(tool, liveSettings, keyedIds);

  const searx: SearxController = {
    list: searxList,
    busy: searxBusy,
    error: searxError,
    add: searxAdd,
    setAdd: setSearxAdd,
    known: searxKnown,
    enabledUrls,
    test: searxTest,
    allBusy: searxAllBusy,
    refresh: () => void refreshSearx(),
    testOne: (url) => void testSearx(url),
    testAll: () => void testSearxAll(),
    batch: (urls) => searchCard.setDraft((s) => ({ ...s, searxRaw: urls.join("\n") })),
    addUrl: searxAddUrl,
    delRow: searxDelRow,
  };

  // ── 渲染块 ──
  const dirtyCards: { id: ToolsCardId; label: string; testId: string }[] = [];
  if (dirty.search) dirtyCards.push({ id: "search", label: t("tools.card.search"), testId: "tools-banner-save-search" });
  if (dirty.fetch) dirtyCards.push({ id: "fetch", label: t("tools.card.fetch"), testId: "tools-banner-save-fetch" });

  return (
    <InsightPage testId="mcp-tools-section" flat>
      <PageHead title={t("tools.title", "Tools")} sub={t("tools.pageDesc")}>
        {/* 设计稿页头无状态标签：保留节点供读屏与测试，不占版面 */}
        <span hidden>
          <StatusPill tool="web_search" state={statusOf("web_search")} />
          <StatusPill tool="web_fetch" state={statusOf("web_fetch")} />
        </span>
      </PageHead>

      {loadError && <div className="wb-msg err" data-testid="mcp-tools-load-error">{loadError}</div>}

      {unsavedCount > 0 && (
        <div className="tl-banner" data-testid="tools-unsaved-banner" role="status">
          <b>{t("tools.unsaved.banner", { count: unsavedCount })}</b>
          <span className="d">{dirtyCards.map((c) => c.label).join(" · ")}</span>
          <span className="sp" />
          {dirtyCards.map((c) => (
            <button key={c.id} type="button" className="ins-btn" data-testid={c.testId} onClick={() => void saveCard(c.id)}>
              {t("tools.saveCard")}{dirtyCards.length > 1 ? ` · ${c.label}` : ""}
            </button>
          ))}
        </div>
      )}

      <SearchCard
        card={searchCard}
        sourceList={sourceList}
        sourceStats={sourceStats}
        keyedIds={keyedIds}
        searx={searx}
        revealed={revealed}
        onToggleReveal={toggleReveal}
        savedCard={savedCard}
        saveError={saveError}
        onSave={saveCard}
      />
      <FetchCard card={fetchCard} savedCard={savedCard} saveError={saveError} onSave={saveCard} />
      <InstallCard installing={installing} installMsg={installMsg} installOk={installOk} onInstall={() => void install()} />

      {/* 取消时通知发起方（blocker reset，票 B），再关弹窗 */}
      <Dialog open={pendingNav !== null} onOpenChange={(o) => { if (!o) { pendingNav?.cancel?.(); setPendingNav(null); } }}>
        <DialogContent data-testid="tools-leave-dialog" className="max-w-sm">
          <DialogHeader>
            <DialogTitle>{t("tools.unsaved.leaveTitle")}</DialogTitle>
            <DialogDescription>{t("tools.unsaved.leaveBody", { count: unsavedCount })}</DialogDescription>
          </DialogHeader>
          <DialogFooter className="gap-2">
            <Button variant="outline" data-testid="tools-leave-cancel" onClick={() => { pendingNav?.cancel?.(); setPendingNav(null); }}>
              {t("tools.unsaved.leaveCancel")}
            </Button>
            <Button data-testid="tools-leave-confirm" onClick={discardAndLeave}>
              {t("tools.unsaved.leaveConfirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </InsightPage>
  );
}
