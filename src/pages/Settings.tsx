import { useState, useEffect, useCallback, useMemo } from "react";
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
import { StNote, StSec } from "../components/settings/st";
import { ClaudeCoreRows, PermissionModeCards } from "../components/settings/ClaudeCore";
import { ProfilesSection } from "../components/settings/ProfilesSection";
import { stableStringify, JsonCodeEditor } from "../components/shared";
import { Input } from "@/components/ui/input";
import { Button } from "@/components/ui/button";

const CONFIG_KEY = "claude_code";

/** 设计稿「核心」已用业务控件承载的字段；其余核心字段与界面 / MCP / 远程 / 插件 / Worktree / 高级各节收进「⋯ 更多设置项」。 */
const CURATED_CORE = new Set(["model", "effortLevel", "alwaysThinkingEnabled", "autoMemoryEnabled", "cleanupPeriodDays"]);
const CURATED_ADVANCED = new Set(["attribution", "autoUpdatesChannel"]);
const MAIN_SECTION_IDS = new Set(["core", "permissions", "env", "hooks", "sandbox", "status"]);

// ─── Main Settings Page ────────────────────────────────────

export function Settings() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<"json" | "gui">("gui");
  const [config, setConfig] = useState<Record<string, any>>({});
  const [editJson, setEditJson] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [toast, setToast] = useState("");
  const [searchQuery, setSearchQuery] = useState("");
  const [presets, setPresets] = useState<SettingsPreset[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);
  const [importDiff, setImportDiff] = useState<{
    source: Record<string, any>;
    diff: DiffNode[];
    kind: "claudeCode" | "recommended";
  } | null>(null);

  // Last-saved baseline signature for dirty tracking.
  const [baseline, setBaseline] = useState<string>("");
  const [baselineObj, setBaselineObj] = useState<Record<string, any>>({});
  // Pending navigation awaiting unsaved-changes confirmation.
  const [pendingNav, setPendingNav] = useState<{ proceed: () => void; cancel?: () => void } | null>(null);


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
        setBaselineObj(data);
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
      // statusLine / subagentStatusLine are NOT materialized here: the
      // backend group settings sync derives both native fields (and rewrites the .py
      // scripts) from the persisted `_aidog_*` drafts on every sync.
      const value = mode === "json" ? JSON.parse(editJson) : { ...config };
      await settingsApi.set("global", CONFIG_KEY, value);
      setConfig(value);
      setEditJson(JSON.stringify(value, null, 2));
      // Refresh the baseline → draft becomes non-dirty.
      setBaseline(stableStringify(value));
      setBaselineObj(value);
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

  const moreSections = useMemo(
    () => SECTIONS.filter((s) => !MAIN_SECTION_IDS.has(s.id) || s.id === "core").filter((s) => (search ? search.matched.has(s.id) : true)),
    [search],
  );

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
      if (section.id === "core" && CURATED_CORE.has(f.key)) return false;
      if (section.id === "advanced" && CURATED_ADVANCED.has(f.key)) return false;
      if (fieldFilter instanceof Set) return fieldFilter.has(f.key);
      return true;
    });
    return (
      <div>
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
      </div>
    );
  };

  // 与推荐值不同的项（顶层键，内部 _aidog_* 不计）：提示条 + 「查看差异」走与「加载推荐配置」同一套逐项勾选。
  const recDiffKeys = useMemo(
    () => Object.keys(defaultConfig).filter((k) => !k.startsWith("_aidog") && stableStringify(config[k]) !== stableStringify(defaultConfig[k])),
    [config, defaultConfig],
  );

  // 与基线（上次保存）不同的顶层键数：状态位「未保存更改 N」。
  const unsavedCount = useMemo(() => {
    let cur: Record<string, any> = config;
    if (mode === "json") {
      try { cur = JSON.parse(editJson); } catch { return Object.keys(baselineObj).length > 0 || editJson.trim() ? 1 : 0; }
    }
    const keys = new Set([...Object.keys(cur ?? {}), ...Object.keys(baselineObj)]);
    let n = 0;
    keys.forEach((k) => { if (stableStringify(cur?.[k]) !== stableStringify(baselineObj[k])) n++; });
    return n;
  }, [mode, config, editJson, baselineObj]);

  const perms = (config.permissions ?? {}) as Record<string, any>;
  const sectionBody = (id: string) => { const s = SECTIONS.find((x) => x.id === id); return s ? renderSectionContent(s) : null; };

  const moreContent = (
    <div data-testid="claude-more">
      <Input
        autoFocus
        data-testid="settings-search-input"
        style={{ maxWidth: 360, marginBottom: 8 }}
        placeholder={t("settings.search", "Search settings…")}
        value={searchQuery}
        onChange={(e) => setSearchQuery(e.target.value)}
      />
      {moreSections.length === 0 && <div className="st-empty">{t("settings.searchNoMatch")}</div>}
      {moreSections.map((section) => (
        <div key={section.id} data-testid={`claude-more-${section.id}`}>
          <h3 style={{ margin: "14px 0 4px", fontSize: 16, fontWeight: 700 }}>{section.id === "core" ? t("st.claude.moreCore", "Core (other)") : t(section.labelKey)}</h3>
          {renderSectionContent(section)}
        </div>
      ))}
    </div>
  );

  return (
    <div data-testid="claude-settings">
      <SettingsHeader
        title="Claude Code"
        sub={t("st.claude.sub", "Edit ~/.claude/settings.json. It is backed up before saving and only the keys you changed are touched.")}
        mode={mode}
        onModeChange={handleModeChange}
        onLoadRecommended={handleLoadRecommended}
        onImport={handleImportFromClaudeCode}
        onSave={handleSave}
        saving={saving}
        toast={toast}
        dirty={dirty}
        unsavedCount={unsavedCount}
        moreItems={[{ key: "more", label: t("st.claude.moreMenu", "More settings…"), title: t("st.claude.moreTitle", "More settings"), content: moreContent }]}
      />
      {mode === "json" ? (
        <div style={{ display: "flex", flexDirection: "column", height: "calc(100vh - 300px)", minHeight: 320 }}>
          <JsonCodeEditor fill value={editJson} onChange={setEditJson} error={saveError} />
        </div>
      ) : (
        <>
          {recDiffKeys.length > 0 && (
            <StNote kind="i" testId="settings-rec-diff">
              <span>
                {t("st.claude.recDiff", "{{n}} items differ from the recommended values: {{names}}.", {
                  n: recDiffKeys.length,
                  names: recDiffKeys.slice(0, 3).map((k) => t(`settings.f_${k}`, k)).join(t("st.listSep", ", ")),
                })}
              </span>{" "}
              <Button type="button" size="sm" variant="outline" onClick={handleLoadRecommended}>{t("st.claude.viewDiff", "View differences")}</Button>
            </StNote>
          )}
          <StSec id="core" first title={t("settings.sectionCore")}>
            <ClaudeCoreRows config={config} defaultConfig={defaultConfig} update={updateField} t={t} />
          </StSec>
          <StSec id="permissions" title={t("st.claude.perm", "Permissions")} sub={t("st.claude.permSub", "The default mode decides when tool calls prompt; the rules below are matched by allow / ask / deny priority.")}>
            <PermissionModeCards perms={perms} update={updateField} t={t} />
            <PermissionsSectionInline perms={perms} updateField={updateField} t={t} hideDefaultMode />
          </StSec>
          <StSec id="env" title={t("settings.sectionEnv")}>
            {sectionBody("env")}
          </StSec>
          <StSec id="hooks" title={t("st.claude.hooks", "Hooks")}>
            {sectionBody("hooks")}
          </StSec>
          <StSec id="sandbox" title={t("settings.sectionSandbox")}>
            {sectionBody("sandbox")}
          </StSec>
          <StSec id="status" title={t("settings.sectionStatus")}>
            {sectionBody("status")}
          </StSec>
          <StSec id="profiles" title={t("st.claude.profiles", "Profiles")}>
            <ProfilesSection />
          </StSec>
        </>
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
