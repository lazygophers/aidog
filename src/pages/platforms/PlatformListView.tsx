// PlatformListView — Platforms 列表态视图（showForm=false 时渲染）。
// ponytail: 从 Platforms 主组件抽出的纯展示组件。所有 state/handlers 经 props 从 usePlatformsState 传入。
//   渲染：页头（搜索 + 添加分组 + 添加平台 + 清理失效）+ GroupsEmbedded（分组段）+ 未分组平台列表 +
//   ModelTestPanel overlay + groupDrag portal + ShareModal + toast portal。
import React, { useEffect, useState } from "react";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { platformApi, proxyApi, type Platform, type PurgeCandidate } from "../../services/api";
import { IconClose, IconCheck } from "../../components/icons";
import { ModelTestPanel } from "../ModelTestPanel";
import { GroupsEmbedded } from "../Groups";
import type { PlatformCardService } from "../../components/platforms/usePlatformCards";
import { PlatformRow, PlatformRowCols } from "./PlatformRow";
import { MissingPluginsNotice } from "./MissingPluginsNotice";
import { ShareModal } from "../../components/platforms/ShareModal";
import { useProtocolColorMap, useProtocolLabelMap } from "../../domains/platforms/useProtocolMeta";
import type { PlatformsState } from "./usePlatformsState";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } from "@/components/ui/dropdown-menu";

export function PlatformListView({ s, cardService, openCreateGroupRef }: {
  s: PlatformsState;
  cardService: PlatformCardService;
  openCreateGroupRef: React.MutableRefObject<(() => void) | null>;
}) {
  const { t, i18n } = useTranslation();
  const [searchOpen, setSearchOpen] = useState(false);
  // 页头分段（按分组看 / 按平台看）由本视图持有，列表读同一份 localStorage 值。
  const [viewMode, setViewMode] = useState<"group" | "platform">(() => {
    try { return localStorage.getItem("aidog.platforms.view") === "platform" ? "platform" : "group"; } catch { return "group"; }
  });
  const switchView = (m: "group" | "platform") => {
    setViewMode(m);
    try { localStorage.setItem("aidog.platforms.view", m); } catch { /* ignore */ }
  };
  const [proxyPort, setProxyPort] = useState(9890);
  useEffect(() => {
    proxyApi.getSettings().then((st) => { if (st?.port) setProxyPort(st.port); }).catch(() => { /* 保持缺省端口 */ });
  }, []);
  const proxyBaseUrl = `http://127.0.0.1:${proxyPort}/proxy`;
  // ponytail: 清理失效平台确认走 AlertDialog（禁原生 confirm，CLAUDE.md 硬规）
  const [purgeConfirmOpen, setPurgeConfirmOpen] = useState(false);
  const [purging, setPurging] = useState(false);
  // ponytail: 弹窗打开时拉一次 preview（非常驻轮询），列清单代替泛化确认文案。
  const [previewList, setPreviewList] = useState<PurgeCandidate[] | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  useEffect(() => {
    if (!purgeConfirmOpen) { setPreviewList(null); return; }
    let cancelled = false;
    setPreviewLoading(true);
    platformApi.purgeDisabledPreview().then((r) => { if (!cancelled) setPreviewList(r); })
      .catch(() => { if (!cancelled) setPreviewList([]); })
      .finally(() => { if (!cancelled) setPreviewLoading(false); });
    return () => { cancelled = true; };
  }, [purgeConfirmOpen]);
  // colorMap / labelMap：共享 hook（async 派生自 registry platform.json）；首帧空 map（fallback platform_type key）。
  const colorMap = useProtocolColorMap();
  const labelMap = useProtocolLabelMap(i18n.language);
  // ponytail: slice 化后字段拆在 list / form / drag / quota 四片，按消费就近解构。
  const {
    platforms, loading,
    searchQuery, setSearchQuery,
    handleGroupsChanged, removePlatformsByIds,
    standalonePlatforms,
    expandedIds, testResults, testingId, toggleExpanded,
    lastTestMap, usageMap,
    setProgressiveCount,
    toast, setToast,
    handlePurgeDisabled,
  } = s.list;
  const {
    openCreatePlatform, handleEdit, handleDuplicate,
    resetForm, setShowForm,
    setGroupFullscreen, groupFullscreen,
    testingPlatform, setTestingPlatform,
    shareData, setShareData,
  } = s.form;
  const {
    platDrag, platListRef, groupDrag,
    onStandaloneGroupPointerDown, onStandaloneGroupPointerMove, onStandaloneGroupPointerUp,
  } = s.drag;
  const { quota, onNavigate } = s;
  // ponytail: ModelTestPanel onResult 写 list.testResults（form 经 listDeps 注入拿到同源 setter），
  //   本视图直接读 list.testResults 渲染，二者闭环；为可读性别名 setTestResults = list.setTestResults。
  const { setTestResults } = s.list;
  // 删单个平台也要先确认（2026-09-22 用户在 ask-ui 定）。
  //
  // 此前这里点了直接删，而同页其它破坏性操作（清理失效、批量删除）都有确认 ——
  // 单平台删除是唯一的例外，看着是当初漏了。删掉就得重填 base_url / key / 模型映射，
  // 一次手滑的代价远大于多点一下。Flutter 侧本来就有确认（`platforms.dart:347-354`）。
  const [deleteId, setDeleteId] = useState<number | null>(null);
  const deleteTarget = platforms.find((p) => p.id === deleteId) ?? null;

  // ponytail: purge 确认在 AlertDialog Action 触发（busy 期间禁按钮防双击）
  const onPurgeConfirm = async () => {
    setPurging(true);
    try { await handlePurgeDisabled(); } finally { setPurging(false); setPurgeConfirmOpen(false); }
  };

  return (
    <>
    <div style={{ display: "flex", flexDirection: "column", gap: 12, width: "100%" }}>
      {/* Header（J3：标题 + 副标题 | 分段 + 添加平台 + 新建分组 + 更多）——只在列表态显示，分组全屏视图（创建/编辑/详情）独立成页不带页头 */}
      {!groupFullscreen && (<header data-testid="platforms-header" className="aidog-anim-rise" style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 16, flexWrap: "wrap" }}>
        <div style={{ display: "flex", alignItems: "baseline", gap: 16, flexWrap: "wrap", minWidth: 0, flex: "1 1 420px" }}>
          <h1 style={{ fontSize: 30, fontWeight: 650, letterSpacing: "-0.015em", margin: 0, fontFamily: "var(--font-display)", whiteSpace: "nowrap" }}>{t("nav.platforms")}</h1>
          <span data-testid="platforms-subtitle" style={{ fontSize: 14, color: "var(--text-secondary)", minWidth: 0 }}>
            {t("group.pageHint", "Groups decide routing; platforms are the candidates inside a group. Drag to reorder, click L to edit the tier.")}
          </span>
        </div>
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span role="tablist" style={{ display: "inline-flex", border: "1px solid var(--border)", borderRadius: 10, padding: 2, background: "var(--card)" }}>
            {(["group", "platform"] as const).map((m) => (
              <button key={m} type="button" role="tab" aria-selected={viewMode === m} data-testid={"view-" + m} data-state={viewMode === m ? "on" : "off"}
                onClick={() => switchView(m)}
                style={{
                  border: "none", borderRadius: 8, padding: "4px 14px", fontSize: 14, cursor: "pointer", fontWeight: viewMode === m ? 650 : 500,
                  background: viewMode === m ? "var(--accent-subtle)" : "transparent", color: viewMode === m ? "var(--primary)" : "var(--text-secondary)",
                }}>
                {m === "group" ? t("group.view.byGroup", "By group") : t("group.view.byPlatform", "By platform")}
              </button>
            ))}
          </span>
          {/* 页头只留一个主按钮：添加平台（分组内的成员来源）；添加分组降为次 */}
          <Button data-testid="platforms-add-platform" data-variant="primary" onClick={() => { resetForm(); setShowForm(true); }} style={{ borderRadius: 10, height: 34 }}>
            + {t("platform.add")}
          </Button>
          <Button variant="outline" data-testid="platforms-add-group" data-variant="secondary" onClick={() => openCreateGroupRef.current?.()} style={{ borderRadius: 10, height: 34 }}>
            + {t("group.add", "Add Group")}
          </Button>
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <button type="button" data-testid="platforms-more" title={t("platform.more", "More")}
                style={{ width: 34, height: 34, borderRadius: 10, border: "1px solid var(--border)", background: "var(--card)", color: "var(--text-secondary)", cursor: "pointer", display: "inline-flex", alignItems: "center", justifyContent: "center", padding: 0 }}>
                <svg width="14" height="14" viewBox="0 0 14 14" fill="currentColor"><circle cx="3" cy="7" r="1.3" /><circle cx="7" cy="7" r="1.3" /><circle cx="11" cy="7" r="1.3" /></svg>
              </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" style={{ minWidth: 190 }}>
              <DropdownMenuItem data-testid="platforms-more-search" onSelect={() => setSearchOpen(true)}>{t("platform.searchPlaceholder", "Search platforms...")}</DropdownMenuItem>
              <DropdownMenuItem data-testid="platforms-more-purge" onSelect={() => setPurgeConfirmOpen(true)}>{t("platform.purgeDisabled", "Purge disabled platforms")}</DropdownMenuItem>
              <DropdownMenuItem data-testid="platforms-more-copy" onSelect={() => { void navigator.clipboard?.writeText(proxyBaseUrl); }}>
                {t("group.copyBaseUrl", "Copy proxy URL")}
                <span style={{ marginLeft: 10, fontFamily: "var(--font-mono, monospace)", color: "var(--text-tertiary)" }}>{proxyBaseUrl}</span>
              </DropdownMenuItem>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </header>)}
      {!groupFullscreen && (searchOpen || searchQuery !== "") && (
        <label className="aidog-search" data-testid="platforms-search" style={{
          display: "flex", alignItems: "center", gap: 8, width: 300, maxWidth: "100%", height: 34, padding: "0 10px",
          background: "var(--card)", border: "1px solid var(--border)", borderRadius: 10, cursor: "text",
        }}>
          <svg width="13" height="13" viewBox="0 0 16 16" fill="none" style={{ flexShrink: 0, opacity: 0.55 }}><circle cx="7" cy="7" r="5" stroke="currentColor" strokeWidth="1.6" /><path d="M11 11l3.2 3.2" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" /></svg>
          <Input
            autoFocus
            placeholder={t("platform.searchPlaceholder", "Search platforms...")}
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            onBlur={() => { if (searchQuery === "") setSearchOpen(false); }}
            style={{ flex: 1, minWidth: 0, height: "auto", border: "none", background: "transparent", padding: 0, fontSize: 14, boxShadow: "none" }}
          />
        </label>
      )}

      {!groupFullscreen && <MissingPluginsNotice onNavigate={onNavigate} />}

      {/* 分组段（内嵌） */}
      <GroupsEmbedded onNavigate={onNavigate} onGroupsChanged={handleGroupsChanged} onPlatformDeleted={(ids: number[]) => removePlatformsByIds(ids)} onCreatePlatform={openCreatePlatform} onEditPlatform={handleEdit} onDuplicatePlatform={handleDuplicate} onToast={setToast} onViewModeChange={setGroupFullscreen} openCreateGroupRef={openCreateGroupRef} onCountChange={setProgressiveCount} searchQuery={searchQuery} viewMode={viewMode} />

      {/* 全屏视图态（创建/编辑分组）时隐藏分隔线 + 未分组平台列表，避免与全屏视图并列 */}
      {/* 未分组段（稿 5：分隔标题 + 列头 + 行式列表；全屏视图态隐藏） */}
      {!groupFullscreen && (<>
        <div data-testid="ungrouped-divider" className="aidog-anim-rise" style={{ display: "flex", alignItems: "center", gap: 12, margin: "34px 0 4px", color: "var(--text-tertiary)", fontSize: 14, animationDelay: "480ms" }}>
          <span style={{ flex: 1, height: 1, background: "var(--border)" }} />
          {t("platform.ungrouped", "Ungrouped platforms")} · {standalonePlatforms.length} {t("group.platforms", "Platforms")}
          <span style={{ flex: 1, height: 1, background: "var(--border)" }} />
        </div>
        {loading ? (
          <div className="text-secondary" style={{ padding: 20 }}>{t("status.loading")}</div>
        ) : (
          <div style={{ overflow: "hidden" }}>
            {standalonePlatforms.length === 0 && (
              <div className="text-tertiary" style={{ padding: 40, textAlign: "center", fontSize: 14, maxWidth: "60ch", marginInline: "auto", lineHeight: 1.6 }}>{t("platform.empty")}</div>
            )}
            {standalonePlatforms.length > 0 && <PlatformRowCols t={t} riseDelay={500} />}
            <div ref={platListRef} style={{ display: "flex", flexDirection: "column" }}>
              {standalonePlatforms.map((p, i) => {
                const isDragging = platDrag?.from === i;
                return (
                  <React.Fragment key={p.id}>
                    {platDrag && platDrag.to === i && standalonePlatforms[platDrag.from] && (
                      <div style={{
                        display: "flex", alignItems: "center", gap: 14,
                        padding: "10px 16px", margin: "2px 0", borderRadius: 12,
                        background: "var(--bg-glass)",
                        border: "1.5px dashed var(--accent)",
                        opacity: 0.5, filter: "grayscale(0.8)",
                        pointerEvents: "none", transition: "all 150ms ease",
                      }}>
                        <div style={{ width: 10, height: 10, borderRadius: "50%", background: colorMap[standalonePlatforms[platDrag.from].platform_type] || "var(--accent)", flexShrink: 0 }} />
                        <span style={{ fontSize: 14, fontWeight: 600 }}>{standalonePlatforms[platDrag.from].name}</span>
                        <Badge variant="secondary" className="badge-muted" style={{ fontSize: 14 }}>{labelMap[standalonePlatforms[platDrag.from].platform_type] || standalonePlatforms[platDrag.from].platform_type}</Badge>
                      </div>
                    )}
                    {/* 未分组平台 pointer 拖拽加入分组（HTML5 DnD 在 WKWebView 失效故用 pointer events） */}
                    <div
                      onPointerDown={(e) => onStandaloneGroupPointerDown(e, p)}
                      onPointerMove={onStandaloneGroupPointerMove}
                      onPointerUp={onStandaloneGroupPointerUp}
                      style={{ cursor: groupDrag?.pid === p.id ? "grabbing" : undefined, opacity: isDragging ? 0.5 : undefined }}
                    >
                      <PlatformRow
                        platform={p}
                        riseDelay={540 + 60 * i}
                        usage={usageMap[p.id]}
                        quotaRaw={quota.quotaMap[p.id]}
                        quotaPreferReal={!!quota.quotaRealIds[p.id]}
                        refreshing={!!quota.quotaRefreshing[p.id]}
                        onRefreshQuota={(pp) => quota.refreshQuota(pp, { onError: (msg) => { setToast({ text: msg, ok: false }); setTimeout(() => setToast(null), 3000); } })}
                        lastTest={lastTestMap[p.id]}
                        manualResult={testResults[p.id]}
                        testing={testingId === p.id}
                        expanded={expandedIds.has(p.id)}
                        t={t}
                        lang={i18n.language}
                        onToggleExpanded={(next) => toggleExpanded(p.id, next)}
                        onToggle={(pp) => cardService.onToggleEnabled(pp)}
                        onEdit={(pp) => cardService.onEdit(pp)}
                        onDetail={(pp) => cardService.onDetail(pp)}
                        onShare={(pp) => cardService.onShare(pp)}
                        onDuplicate={(pp) => cardService.onDuplicate(pp)}
                        onViewLogs={(pp) => cardService.onViewLogs(pp)}
                        onQuickTest={(pp) => cardService.onQuickTest(pp)}
                        onCustomTest={(pp) => cardService.onCustomTest(pp)}
                        onDelete={(id) => setDeleteId(id)}
                        lead={
                          <span className="drag-handle drag-handle-inline aidog-dragfade" style={{ cursor: "grab", display: "inline-flex", alignItems: "center", touchAction: "none" }}
                            title={t("group.dragPlatform", "Drag to reorder / move to another group")}>
                            <svg width="10" height="16" viewBox="0 0 10 16" fill="currentColor"><circle cx="3" cy="3" r="1.4" /><circle cx="7" cy="3" r="1.4" /><circle cx="3" cy="8" r="1.4" /><circle cx="7" cy="8" r="1.4" /><circle cx="3" cy="13" r="1.4" /><circle cx="7" cy="13" r="1.4" /></svg>
                          </span>
                        }
                      />
                    </div>
                  </React.Fragment>
                );
              })}
              {platDrag && (() => {
                if (platDrag.to !== standalonePlatforms.length) return null;
                const dp = standalonePlatforms[platDrag.from];
                const dc = colorMap[dp.platform_type] || "var(--accent)";
                return (
                  <div style={{
                    display: "flex", alignItems: "center", gap: 14,
                    padding: "10px 16px", margin: "2px 0", borderRadius: 12,
                    background: "var(--bg-glass)",
                    border: "1.5px dashed var(--accent)",
                    opacity: 0.5, filter: "grayscale(0.8)",
                    pointerEvents: "none", transition: "all 150ms ease",
                  }}>
                    <div style={{ width: 10, height: 10, borderRadius: "50%", background: dc, flexShrink: 0 }} />
                    <span style={{ fontSize: 14, fontWeight: 600 }}>{dp.name}</span>
                    <Badge variant="secondary" className="badge-muted" style={{ fontSize: 14 }}>{labelMap[dp.platform_type] || dp.platform_type}</Badge>
                  </div>
                );
              })()}
            </div>
          </div>
        )}
      </>)}
    </div>

      {/* Custom test overlay — ModelTestPanel 自带 overlay 且经 createPortal 挂 body, 此处不再包外层遮罩。 */}
      {testingPlatform !== null && (
        <ModelTestPanel
          platform={testingPlatform as Platform}
          onClose={() => setTestingPlatform(null)}
          onResult={(success) => { if (testingPlatform) setTestResults(prev => ({ ...prev, [testingPlatform.id]: success ? "ok" : "fail" })); }}
        />
      )}

      {/* Test result toast — Portal 到 body, 脱离页面 transform 祖先(animate-fade-in 等)确保 fixed 相对窗口顶部 */}
      {groupDrag && createPortal(
        <div style={{
          position: "fixed", left: groupDrag.x + 14, top: groupDrag.y + 14,
          pointerEvents: "none", zIndex: 3000,
          padding: "6px 12px", borderRadius: 8,
          background: "var(--primary)", color: "var(--primary-foreground)", border: "1px solid var(--accent-edge)",
          fontSize: 14, fontWeight: 600,
          boxShadow: "0 4px 12px rgba(var(--shadow-rgb), 0.35)", opacity: 0.92,
        }}>
          {groupDrag.pname}
        </div>,
        document.body,
      )}
      {shareData && (
        <ShareModal
          share={shareData.share}
          title={shareData.name}
          urlScheme="aidog://platform/import"
          onToast={(text, ok) => { setToast({ text, ok }); setTimeout(() => setToast(null), 3000); }}
          onClose={() => setShareData(null)}
        />
      )}
      {toast && createPortal(
        <div style={{
          position: "fixed", top: 24, left: "50%", transform: "translateX(-50%)",
          zIndex: 2000, pointerEvents: toast.undo ? "auto" : "none",
          padding: "10px 20px", borderRadius: 10,
          background: toast.ok ? "var(--color-success)" : "var(--color-danger)",
          color: "var(--primary-foreground)", fontSize: 14, fontWeight: 600,
          boxShadow: "0 4px 20px rgba(var(--shadow-rgb), 0.25)",
          opacity: 0.95,
          transition: "opacity 0.3s",
        }}>
          <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>{toast.ok ? <IconCheck size={14} color="var(--primary-foreground)" /> : <IconClose size={14} color="var(--primary-foreground)" />} {toast.text}</span>
          {toast.undo && (
            <button type="button" data-testid="platform-toast-undo" onClick={toast.undo}
              style={{ marginInlineStart: 14, padding: "2px 10px", borderRadius: 6, border: "1px solid currentColor", background: "transparent", color: "inherit", fontSize: 14, fontWeight: 600, cursor: "pointer" }}>
              {t("platform.undo", "Undo")}
            </button>
          )}
        </div>,
        document.body,
      )}
      {purgeConfirmOpen && (
        <AlertDialog open={purgeConfirmOpen} onOpenChange={(next) => { if (!next && !purging) setPurgeConfirmOpen(false); }}>
          <AlertDialogContent className="glass-elevated" style={{ maxWidth: 440, padding: "20px 22px" }}
            onEscapeKeyDown={(e) => { if (purging) e.preventDefault(); }}>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("platform.purgeDisabled", "Purge disabled platforms")}</AlertDialogTitle>
              <AlertDialogDescription>
                {t("platform.purgeDisabledConfirm", "This will permanently delete all disabled (auto-disabled) platforms across the library. This cannot be undone. Continue?")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <div style={{ maxHeight: 240, overflow: "auto", display: "flex", flexDirection: "column", gap: 6, margin: "4px 0" }}>
              {previewLoading ? (
                <div className="text-secondary" style={{ fontSize: 14, padding: "8px 0" }}>{t("status.loading", "Loading...")}</div>
              ) : !previewList || previewList.length === 0 ? (
                <div className="text-secondary" style={{ fontSize: 14, padding: "8px 0" }}>{t("platform.purgeDisabledNone", "No disabled platforms")}</div>
              ) : (
                <>
                  <div className="text-tertiary" style={{ fontSize: 14, fontWeight: 600 }}>{t("platform.purgeDisabledListTitle", "Platforms to clean up")}</div>
                  {previewList.map((c) => (
                    <div key={c.id} style={{ display: "flex", alignItems: "center", gap: 8, fontSize: 14 }}>
                      <span style={{ flex: 1, minWidth: 0, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{c.name}</span>
                      <Badge variant="secondary" style={{ fontSize: 14, flexShrink: 0 }}>
                        {c.reason === "auth_failed" ? t("platform.purgeDisabledReasonAuthFailed", "Auth failed (401/403)") : t("platform.purgeDisabledReasonExpired", "Expired")}
                      </Badge>
                    </div>
                  ))}
                </>
              )}
            </div>
            <AlertDialogFooter>
              <AlertDialogCancel disabled={purging}>{t("action.cancel", "Cancel")}</AlertDialogCancel>
              <AlertDialogAction disabled={purging || previewLoading || !previewList || previewList.length === 0} onClick={onPurgeConfirm}>
                {purging ? t("status.loading", "Loading...") : t("platform.purgeConfirmAction", "Permanently delete platforms")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
      {/* 删单个平台的二次确认（2026-09-22 起两侧都有）。
          用 AlertDialog 不用 Dialog：点遮罩不许关，破坏性操作不接受误触。 */}
      {createPortal(
        <AlertDialog open={deleteId !== null} onOpenChange={(next) => { if (!next) setDeleteId(null); }}>
          <AlertDialogContent className="glass-elevated" style={{ maxWidth: 420, padding: "20px 22px" }}>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("platform.deleteTitle", "Delete platform")}</AlertDialogTitle>
              <AlertDialogDescription>
                {t("platform.deleteConfirm", "“{{name}}” will be permanently deleted — its config, keys and all group links go with it. This cannot be undone. Delete it?")
                  .replace("{{name}}", deleteTarget?.name ?? "")}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("action.cancel", "Cancel")}</AlertDialogCancel>
              <AlertDialogAction
                onClick={() => {
                  const id = deleteId;
                  setDeleteId(null);
                  if (id !== null) void s.list.handleDelete(id);
                }}
              >
                {t("action.delete", "Delete")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>,
        document.body,
      )}
    </>
  );
}
