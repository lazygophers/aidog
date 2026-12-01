import { useState, useEffect, useCallback, useRef, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { settingsApi, claudeSettingsImportApi, configApi, settingsPresetApi, type SettingsPreset } from "../services/api";
import { planPresetLoad } from "../services/preset-select";
import { PresetPickerDialog } from "../components/settings/PresetPickerDialog";
import { registerNavGuard } from "../utils/navGuard";
import { deepMerge } from "../utils/deepMerge";
import { UnsavedChangesModal } from "../components/settings/UnsavedChangesModal";
import { SECTIONS } from "../services/claude-settings-schema";
import { updateConfigField } from "../services/settings-env-pairs";
import {
  F,
  S,
  SectionIcon,
  FieldRenderer,
  EnvEditor,
  PermissionsSectionInline,
  SandboxSectionInline,
  PluginsSectionInline,
  HooksSectionInline,
  StatusLineSection,
  ImportDiffModal,
  buildImportDiffTree,
  buildRecommendedDiffTree,
  pickAidogKeys,
  readManagedPaths,
  type DiffNode,
  type HooksConfig,
} from "../components/settings/editors";
import { applySelectedPaths } from "../components/settings/applySelectedPaths";
import { SettingsHeader } from "../components/settings/SettingsHeader";
import { SectionAnchorNav } from "../components/settings/SectionAnchorNav";
import { stableStringify, JsonCodeEditor } from "../components/shared";
import { useReveal } from "../utils/motion";
import { Input } from "@/components/ui/input";

const CONFIG_KEY = "claude_code";

// Header + anchor-nav heights drive sticky offsets & scroll-spy margins.
const HEADER_H = 58;
const NAV_H = 50;

// ─── Main Settings Page ────────────────────────────────────

// ponytail: 单卡片包装 — 每实例独立 useReveal (React 规则禁 map 内条件 hook),
// 替代在 visibleSections.map 里直接调 hook。保留 data-section-id + ref 回调
// (scroll-spy 依赖), 加 hover-lift + reveal 萤火虫入场 (stagger index*60)。
function SettingsSectionCard({
  sectionId,
  scrollMarginTop,
  staggerMs,
  sectionRef,
  children,
}: {
  sectionId: string;
  scrollMarginTop: number;
  staggerMs: number;
  sectionRef: (el: HTMLDivElement | null) => void;
  children: React.ReactNode;
}) {
  const { ref: revealRef, shown } = useReveal<HTMLDivElement>(staggerMs);
  return (
    <div
      data-section-id={sectionId}
      ref={(el) => {
        revealRef.current = el;
        sectionRef(el);
      }}
      className={`glass-surface glass-highlight hover-lift settings-section-card reveal${shown ? " in" : ""}`}
      style={{ padding: S.pad, borderRadius: "var(--radius-lg)", scrollMarginTop }}
    >
      {children}
    </div>
  );
}

export function Settings() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<"json" | "gui">("gui");
  const [config, setConfig] = useState<Record<string, any>>({});
  const [editJson, setEditJson] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [toast, setToast] = useState("");
  const [searchQuery, setSearchQuery] = useState("");
  const [activeSection, setActiveSection] = useState(SECTIONS[0]?.id ?? "core");
  const [presets, setPresets] = useState<SettingsPreset[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [importDiff, setImportDiff] = useState<{
    source: Record<string, any>;
    diff: DiffNode[];
    kind: "claudeCode" | "recommended";
  } | null>(null);

  // Last-saved baseline signature for dirty tracking.
  const [baseline, setBaseline] = useState<string>("");
  // Pending navigation awaiting unsaved-changes confirmation.
  const [pendingNav, setPendingNav] = useState<{ proceed: () => void; cancel?: () => void } | null>(null);

  const scrollRef = useRef<HTMLDivElement>(null);
  const sectionRefs = useRef<Record<string, HTMLDivElement | null>>({});
  // 粘性顶栏 / 锚点栏的实际渲染高度（chip 可能换行成 2 行）。用 ResizeObserver 量测，
  // 替代写死的 HEADER_H/NAV_H，驱动 scroll-spy rootMargin + section scrollMarginTop + nav top。
  const headerElRef = useRef<HTMLDivElement | null>(null);
  const navElRef = useRef<HTMLDivElement | null>(null);
  const [headerH, setHeaderH] = useState(HEADER_H);
  const [navH, setNavH] = useState(NAV_H);
  const setHeaderEl = useCallback((el: HTMLDivElement | null) => { headerElRef.current = el; }, []);
  const setNavEl = useCallback((el: HTMLDivElement | null) => { navElRef.current = el; }, []);

  // Current draft signature: in JSON mode use the textarea (best-effort parse),
  // otherwise the structured config object.
  const currentSig = useMemo(() => {
    if (mode === "json") {
      try {
        return stableStringify(JSON.parse(editJson));
      } catch {
        // Invalid JSON while typing → treat as dirty.
        return `__invalid__${editJson}`;
      }
    }
    return stableStringify(config);
  }, [mode, editJson, config]);

  const dirty = baseline !== "" && currentSig !== baseline;

  // outputStyle 下拉 = 内置 ∪ ~/.claude/output-styles/ 自定义（目录读失败当空，手输照常保存）
  const [customStyles, setCustomStyles] = useState<string[]>([]);
  useEffect(() => {
    claudeSettingsImportApi.outputStyles().then(setCustomStyles).catch(() => setCustomStyles([]));
  }, []);

  // 默认预设（oss 优先）config：首次填充 / 「与推荐值不同」指示 / 重置默认共用
  const defaultConfig = useMemo(() => planPresetLoad(presets).defaultPreset?.config ?? {}, [presets]);

  useEffect(() => {
    const load = async () => {
      try {
        const list = await settingsPresetApi.list("claude").catch((e) => { console.error(e); return [] as SettingsPreset[]; });
        setPresets(list);
        const result = await settingsApi.get("global", CONFIG_KEY);
        const stored = result as Record<string, any> | null | undefined;
        // 若从未存储过，默认填入推荐配置
        const data = stored && Object.keys(stored).length > 0 ? stored : { ...(planPresetLoad(list).defaultPreset?.config ?? {}) };
        setConfig(data);
        setEditJson(JSON.stringify(data, null, 2));
        // Establish the saved baseline so initial state is non-dirty.
        setBaseline(stableStringify(data));
      } catch (e) {
        console.error(e);
      }
    };
    load();
  }, []);

  // 写字段本身 + 把有配对关系的另一侧（settings 键 ↔ 环境变量）同步成等价值。
  // 详见 services/settings-env-pairs.ts：谁后改谁为准，删一边另一边一起删。
  const updateField = useCallback((field: string, value: any) => {
    setConfig((prev) => updateConfigField(prev, field, value));
  }, []);

  const handleModeChange = (nextMode: "json" | "gui") => {
    if (nextMode === mode) return;
    if (nextMode === "json") {
      setEditJson(JSON.stringify(config, null, 2));
      setSaveError("");
      setMode(nextMode);
      return;
    }
    try {
      const value = JSON.parse(editJson);
      if (!value || typeof value !== "object" || Array.isArray(value)) return;
      setConfig(value);
      setSaveError("");
      setMode(nextMode);
    } catch {
      // Keep invalid JSON draft visible and dirty until it is fixed.
      return;
    }
  };

  const handleSave = useCallback(async (): Promise<boolean> => {
    setSaving(true);
    setSaveError("");
    try {
      // statusLine / subagentStatusLine are NOT materialized here: Rust's
      // do_sync_group_settings derives both native fields (and rewrites the .py
      // scripts) from the persisted `_aidog_*` drafts on every sync.
      const value = mode === "json" ? JSON.parse(editJson) : { ...config };
      await settingsApi.set("global", CONFIG_KEY, value);
      setConfig(value);
      setEditJson(JSON.stringify(value, null, 2));
      // Refresh the baseline → draft becomes non-dirty.
      setBaseline(stableStringify(value));
      // Re-sync per-group `settings.{group}.json` so changes that live in the
      // effective files (statusLine, etc.) actually take effect. Best-effort:
      // never block the save if syncing fails.
      try {
        await configApi.syncGroupSettings();
      } catch (e) {
        console.error("sync_group_settings:", e);
      }
      setToast(t("settings.saved"));
      setTimeout(() => setToast(""), 2000);
      setSaving(false);
      return true;
    } catch (e: any) {
      setSaveError(e.toString());
      setSaving(false);
      return false;
    }
  }, [mode, editJson, config, t]);

  // 与「从 Claude Code 导入」同一套逐项选择弹窗：先出 diff，用户勾选后才写入。
  const previewPreset = (preset: SettingsPreset) => {
    setPickerOpen(false);
    const diff = buildRecommendedDiffTree(config, preset.config);
    if (diff.length === 0) {
      setToast(t("settings.noRecommendedDiff", "Current settings already include every recommended item"));
      setTimeout(() => setToast(""), 2000);
      return;
    }
    setImportDiff({ source: preset.config, diff, kind: "recommended" });
  };

  const handleLoadRecommended = () => {
    const { needPicker, defaultPreset } = planPresetLoad(presets);
    if (needPicker) setPickerOpen(true);
    else if (defaultPreset) previewPreset(defaultPreset);
    else {
      setToast(t("settings.preset.empty"));
      setTimeout(() => setToast(""), 2000);
    }
  };

  const handleImportFromClaudeCode = async () => {
    try {
      const source = await claudeSettingsImportApi.readDefault();
      // Fetch managed paths once (DB-backed), pass into the sync diff builder.
      const managed = await readManagedPaths();
      // Build nested diff tree: top-level objects expand one level into children.
      const diff = buildImportDiffTree(config, source, managed);
      if (diff.length === 0) {
        setToast(t("settings.noDiff", "No differences to import"));
        setTimeout(() => setToast(""), 2000);
        return;
      }
      setImportDiff({ source, diff, kind: "claudeCode" });
    } catch (e: any) {
      setToast(t("settings.importFailed", "Import failed: {{error}}", { error: e?.message ?? e ?? t("common.unknownError", "Unknown error") }));
      setTimeout(() => setToast(""), 5000);
    }
  };

  const applyImport = (selectedPaths: Set<string>) => {
    if (!importDiff) return;
    const recommended = importDiff.kind === "recommended";
    // `_aidog_*` 是内部键，diff 树按约定跳过它们，所以推荐配置里的这部分（statusline /
    // hooks 开关）随勾选结果一起深合并进去，保持旧版「加载推荐配置」的行为。
    // `_aidog_claude_json` 例外：已进 diff 树，随勾选走 applySelectedPaths。
    const base = recommended
      ? deepMerge(config, pickAidogKeys(importDiff.source))
      : config;
    const next = applySelectedPaths(base, importDiff.source, selectedPaths);
    setConfig(next);
    setEditJson(JSON.stringify(next, null, 2));
    setImportDiff(null);
    setToast(recommended ? t("settings.loadedRecommended") : t("settings.imported", "Imported"));
    setTimeout(() => setToast(""), 2000);
  };

  // Permissions helpers for the special permissions sub-editor
  const perms = (config.permissions ?? {}) as Record<string, any>;

  // ── R8: Global search — filter sections & highlight matching fields ──
  // A field matches when its translated label, raw key, or description contains
  // the query. A section is shown when its own label matches (→ all fields shown)
  // or at least one of its fields matches (→ only matched fields shown).
  const search = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    if (!q) return null; // No active filter.
    const matched = new Map<string, "section" | Set<string>>();
    for (const section of SECTIONS) {
      const sectionLabel = t(section.labelKey).toLowerCase();
      if (sectionLabel.includes(q)) {
        matched.set(section.id, "section"); // Whole section matches → show all fields.
        continue;
      }
      const hits = new Set<string>();
      for (const f of section.fields) {
        const label = t(`settings.f_${f.key}`, f.label).toLowerCase();
        const desc = (f.description ? t(`settings.d_${f.key}`, f.description) : "").toLowerCase();
        if (label.includes(q) || f.key.toLowerCase().includes(q) || desc.includes(q)) {
          hits.add(f.key);
        }
      }
      if (hits.size > 0) matched.set(section.id, hits);
    }
    return { q, matched };
  }, [searchQuery, t]);

  const visibleSections = useMemo(
    () => (search ? SECTIONS.filter((s) => search.matched.has(s.id)) : SECTIONS),
    [search],
  );

  // ── 量测粘性顶栏 + 锚点栏实际高度（换行时 > 单行常量），驱动偏移 ──
  useEffect(() => {
    if (mode !== "gui") return;
    const hEl = headerElRef.current;
    const nEl = navElRef.current;
    const ro = new ResizeObserver(() => {
      if (hEl) setHeaderH(Math.round(hEl.getBoundingClientRect().height));
      if (nEl) setNavH(Math.round(nEl.getBoundingClientRect().height));
    });
    if (hEl) ro.observe(hEl);
    if (nEl) ro.observe(nEl);
    // 首帧立即量一次（observe 回调虽会触发，但确保初值准确）
    if (hEl) setHeaderH(Math.round(hEl.getBoundingClientRect().height));
    if (nEl) setNavH(Math.round(nEl.getBoundingClientRect().height));
    return () => ro.disconnect();
  }, [mode]);

  // ── Scroll-spy: highlight the section currently in view ──
  useEffect(() => {
    if (mode !== "gui") return;
    const root = scrollRef.current;
    if (!root) return;
    const observer = new IntersectionObserver(
      (entries) => {
        const visible = entries
          .filter((e) => e.isIntersecting)
          .sort((a, b) => b.intersectionRatio - a.intersectionRatio);
        if (visible.length > 0) {
          const id = (visible[0].target as HTMLElement).dataset.sectionId;
          if (id) setActiveSection(id);
        }
      },
      { root, rootMargin: `-${headerH + navH}px 0px -55% 0px`, threshold: [0, 0.25, 0.5, 1] },
    );
    visibleSections.forEach((s) => {
      const el = sectionRefs.current[s.id];
      if (el) observer.observe(el);
    });
    return () => observer.disconnect();
  }, [mode, visibleSections, headerH, navH]);

  // ── R8: on search, scroll the first matching section into view ──
  useEffect(() => {
    if (mode !== "gui") return;
    if (!search) return; // Cleared → keep current position.
    const first = visibleSections[0];
    if (!first) return;
    const el = sectionRefs.current[first.id];
    el?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, [searchQuery, mode]); // Re-run when the query text changes.

  // ── Smooth-scroll to a section on chip click ──
  const jumpToSection = useCallback((id: string) => {
    setActiveSection(id);
    const el = sectionRefs.current[id];
    el?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, []);

  // ── Cmd/Ctrl+S → save (only when dirty) ──
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      const isSaveCombo = (e.metaKey || e.ctrlKey) && (e.key === "s" || e.key === "S");
      if (!isSaveCombo) return;
      // Always swallow the browser "save page" shortcut on this screen.
      e.preventDefault();
      if (dirty && !saving) void handleSave();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [dirty, saving, handleSave]);

  // ── Navigation guard: intercept page/tab switches while dirty ──
  useEffect(() => {
    if (!dirty) return; // No guard when clean → navigation flows freely.
    const unregister = registerNavGuard((proceed, cancel) => {
      setPendingNav({ proceed, cancel });
    });
    return unregister;
  }, [dirty]);

  // 关窗未保存拦截：App.tsx 的 `useCloseGuard` 把关窗请求交给上面注册的 navGuard，
  // 主窗口关闭 = 销毁，「丢弃 / 保存并离开」放行后才真正销毁，取消则窗口与草稿保留。

  // ── Resolve a pending navigation from the unsaved-changes modal ──
  const handleSaveAndLeave = useCallback(async () => {
    const ok = await handleSave();
    if (!ok) return; // Save failed → stay; error shown inline.
    const proceed = pendingNav?.proceed;
    setPendingNav(null);
    proceed?.();
  }, [handleSave, pendingNav]);

  const handleDiscardAndLeave = useCallback(() => {
    const proceed = pendingNav?.proceed;
    setPendingNav(null);
    proceed?.();
  }, [pendingNav]);

  // 弹窗「取消」：除关弹窗外，还要通知发起方（react-router blocker 需 reset，
  // 否则 blocked 态挂着，后续导航全被吞——票 B）。
  const handleCancelLeave = useCallback(() => {
    pendingNav?.cancel?.();
    setPendingNav(null);
  }, [pendingNav]);

  // Render a single section's inner content (inside its Liquid Glass card).
  const renderSectionContent = (section: typeof SECTIONS[number]) => {
    if (section.id === "permissions") {
      return <PermissionsSectionInline perms={perms} updateField={updateField} t={t} />;
    }
    if (section.id === "env") {
      return (
        <EnvEditor
          env={(config.env ?? {}) as Record<string, string>}
          onChange={(newEnv) =>
            updateField("env", Object.keys(newEnv).length > 0 ? newEnv : undefined)
          }
          t={t}
        />
      );
    }
    if (section.id === "sandbox") {
      return (
        <SandboxSectionInline
          sandboxValue={config.sandbox as Record<string, any> | undefined}
          updateField={updateField}
        />
      );
    }
    if (section.id === "plugins") {
      return <PluginsSectionInline config={config} updateField={updateField} />;
    }
    if (section.id === "hooks") {
      return (
        <HooksSectionInline
          hooksValue={config.hooks as HooksConfig | undefined}
          updateField={updateField}
          t={t}
        />
      );
    }
    if (section.id === "status") {
      return <StatusLineSection config={config} updateField={updateField} t={t} />;
    }

    // R8: when searching, narrow to matched fields unless the section label matched.
    const fieldFilter = search?.matched.get(section.id);
    const visibleFields = section.fields.filter((f) => {
      if (f.skipGui) return false;
      if (fieldFilter instanceof Set) return fieldFilter.has(f.key);
      return true;
    });
    return (
      <div style={{ display: "flex", flexDirection: "column", gap: S.gap }}>
        {visibleFields.map((field) => {
          const hasDefault = Object.prototype.hasOwnProperty.call(defaultConfig, field.key);
          const defaultValue = hasDefault ? defaultConfig[field.key] : undefined;
          return (
            <FieldRenderer
              key={field.key}
              field={field.key === "outputStyle" ? { ...field, options: [...new Set([...(field.options ?? []), ...customStyles])] } : field}
              value={config[field.key]}
              onChange={(v) => updateField(field.key, v)}
              t={t}
              defaultValue={defaultValue}
              onReset={hasDefault ? () => updateField(field.key, defaultValue) : undefined}
              highlight={search?.q}
            />
          );
        })}
        {/* Attribution fixed editor (commit + pr only) — hidden when search narrows to specific fields */}
        {section.id === "advanced" && !(fieldFilter instanceof Set) && (() => {
          const attr = (config.attribution ?? {}) as Record<string, string>;
          const rowStyle: React.CSSProperties = { display: "flex", alignItems: "center", gap: 12 };
          return (
            <div style={{ display: "flex", flexDirection: "column", gap: S.row, borderTop: "1px solid var(--border)", paddingTop: S.gap }}>
              <div style={{ fontSize: F.label, fontWeight: 600, color: "var(--text-secondary)" }}>
                {t("settings.f_attribution", "Attribution")}
              </div>
              {(["commit", "pr"] as const).map((field) => (
                <div key={field} style={rowStyle}>
                  <label style={{ flexShrink: 0, width: S.labelW, fontSize: F.label, fontWeight: 500, color: "var(--text-primary)", paddingTop: 10 }}>
                    {field === "commit" ? t("settings.attribution.commit", "Commit Author") : t("settings.attribution.pr", "PR Author")}
                    <span style={{ display: "block", fontSize: F.hint, color: "var(--text-tertiary)", fontWeight: 400, marginTop: 2 }}>{field}</span>
                  </label>
                  <Input  style={{ flex: 1, fontSize: F.body, padding: S.inputPad }}
                    placeholder="e.g. Your Name <you@example.com>"
                    value={attr[field] ?? ""}
                    onChange={(e) => {
                      const next = { ...attr, [field]: e.target.value };
                      updateField("attribution", Object.values(next).some(Boolean) ? next : undefined);
                    }} />
                </div>
              ))}
            </div>
          );
        })()}
      </div>
    );
  };

  return (
    <div style={{ display: "flex", flexDirection: "column", height: "calc(100vh - 48px)", width: "100%" }}>
      {mode === "json" ? (
        <>
          <SettingsHeader
            mode={mode}
            onModeChange={handleModeChange}
            search={searchQuery}
            onSearchChange={setSearchQuery}
            onLoadRecommended={handleLoadRecommended}
            onImport={handleImportFromClaudeCode}
            onSave={handleSave}
            saving={saving}
            toast={toast}
            dirty={dirty}
          />
          <div
            className="glass-surface"
            style={{ flex: 1, display: "flex", flexDirection: "column", padding: S.pad, borderRadius: "var(--radius-lg)", overflow: "hidden", marginTop: 12 }}
          >
            <JsonCodeEditor fill value={editJson} onChange={setEditJson} error={saveError} />
          </div>
        </>
      ) : (
        <div ref={scrollRef} style={{ flex: 1, minHeight: 0, overflowY: "auto" }}>
          <SettingsHeader
            mode={mode}
            onModeChange={handleModeChange}
            search={searchQuery}
            onSearchChange={setSearchQuery}
            onLoadRecommended={handleLoadRecommended}
            onImport={handleImportFromClaudeCode}
            onSave={handleSave}
            saving={saving}
            toast={toast}
            dirty={dirty}
            rootRef={setHeaderEl}
          />
          <SectionAnchorNav activeId={activeSection} onJump={jumpToSection} top={headerH} rootRef={setNavEl} />

          <div style={{ display: "flex", flexDirection: "column", gap: S.sectionGap, padding: "20px 4px 80px" }}>
            {visibleSections.length === 0 && (
              <div
                className="glass-surface"
                style={{ padding: S.pad, borderRadius: "var(--radius-lg)", textAlign: "center", color: "var(--text-tertiary)", fontSize: F.body }}
              >
                {t("settings.searchNoMatch")}
              </div>
            )}
            {visibleSections.map((section, idx) => (
              <SettingsSectionCard
                key={section.id}
                sectionId={section.id}
                scrollMarginTop={headerH + navH + 12}
                staggerMs={idx * 60}
                sectionRef={(el) => { sectionRefs.current[section.id] = el; }}
              >
                <div style={{ marginBottom: S.gap + 4 }}>
                  <div style={{ fontSize: F.title, fontWeight: 600, color: "var(--text-primary)", letterSpacing: "-0.01em", display: "flex", alignItems: "center", gap: 8 }}>
                    <SectionIcon name={section.id} size={20} />
                    {t(section.labelKey)}
                  </div>
                </div>
                {renderSectionContent(section)}
              </SettingsSectionCard>
            ))}
          </div>
        </div>
      )}

      {pickerOpen && (
        <PresetPickerDialog presets={presets} onSelect={previewPreset} onCancel={() => setPickerOpen(false)} />
      )}

      {/* Import diff modal */}
      {importDiff && (
        <ImportDiffModal
          diff={importDiff.diff}
          onApply={applyImport}
          onClose={() => setImportDiff(null)}
          title={
            importDiff.kind === "recommended"
              ? t("settings.editor.recommendTitle", "Load Recommended Settings")
              : undefined
          }
          applyLabel={
            importDiff.kind === "recommended"
              ? t("settings.editor.applySelected", "Apply Selected")
              : undefined
          }
          incomingLabel={
            importDiff.kind === "recommended"
              ? t("settings.editor.diffRecommended", "Recommended")
              : undefined
          }
        />
      )}

      {/* Unsaved-changes confirm (page/tab switch or window close) */}
      {pendingNav && (
        <UnsavedChangesModal
          saving={saving}
          onSave={handleSaveAndLeave}
          onDiscard={handleDiscardAndLeave}
          onCancel={handleCancelLeave}
        />
      )}
    </div>
  );
}
