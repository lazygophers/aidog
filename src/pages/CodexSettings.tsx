import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { codexApi, settingsPresetApi, type SettingsPreset } from "../services/api";
import { FieldRenderer } from "../components/settings/editors";
import { PresetPickerDialog } from "../components/settings/PresetPickerDialog";
import { planPresetLoad, renderPresetPlaceholders } from "../services/preset-select";
import {
  CODEX_SECTIONS,
  AIDOG_DEFAULT_PORT,
} from "../services/codex-settings-schema";
import { deepMerge } from "../utils/deepMerge";
import { stableStringify, JsonCodeEditor } from "../components/shared";
import { SettingsHeader } from "../components/settings/SettingsHeader";
import { StSec } from "../components/settings/st";

type CodexConfig = Record<string, unknown>;

// 预设里的 {{port}} 用 aidog 默认代理端口渲染（页面无端口设置，同迁移前行为）。
const render = (p: SettingsPreset): CodexConfig =>
  renderPresetPlaceholders(p.config, { port: AIDOG_DEFAULT_PORT });

// ─── Codex Global Settings Page ────────────────────────────

export function CodexSettings() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<"gui" | "json">("gui");
  const [config, setConfig] = useState<CodexConfig>({});
  const [editJson, setEditJson] = useState("");
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState("");
  const [toast, setToast] = useState("");
  const [baseline, setBaseline] = useState("");

  const currentSig = useMemo(() => {
    if (mode === "json") {
      try {
        return stableStringify(JSON.parse(editJson));
      } catch {
        return `__invalid__${editJson}`;
      }
    }
    return stableStringify(config);
  }, [mode, editJson, config]);

  const dirty = baseline !== "" && currentSig !== baseline;

  const [presets, setPresets] = useState<SettingsPreset[]>([]);
  const [pickerOpen, setPickerOpen] = useState(false);
  const recommended = useMemo(() => {
    const d = planPresetLoad(presets).defaultPreset;
    return d ? render(d) : {};
  }, [presets]);

  useEffect(() => {
    const load = async () => {
      try {
        const list = await settingsPresetApi.list("codex").catch((e) => { console.error(e); return [] as SettingsPreset[]; });
        setPresets(list);
        const stored = await codexApi.read();
        // 从未配置过 → 默认填入推荐配置，便于用户一键起步。
        const def = planPresetLoad(list).defaultPreset;
        const data =
          stored && Object.keys(stored).length > 0
            ? stored
            : def ? { ...render(def) } : {};
        setConfig(data);
        setEditJson(JSON.stringify(data, null, 2));
        setBaseline(stableStringify(data));
      } catch (e) {
        console.error("codex_config_read:", e);
      }
    };
    load();
  }, []);

  const updateField = useCallback((field: string, value: unknown) => {
    setConfig((prev) => {
      const next: CodexConfig = {};
      for (const [k, v] of Object.entries(prev)) {
        if (k !== field) next[k] = v;
      }
      if (value !== undefined && value !== null && value !== "") {
        next[field] = value;
      }
      return next;
    });
  }, []);

  const handleSave = useCallback(async (): Promise<boolean> => {
    setSaving(true);
    setSaveError("");
    try {
      const value: CodexConfig = mode === "json" ? JSON.parse(editJson) : { ...config };
      await codexApi.write(value);
      setConfig(value);
      setEditJson(JSON.stringify(value, null, 2));
      setBaseline(stableStringify(value));
      setToast(t("settings.saved", "Settings saved"));
      setTimeout(() => setToast(""), 2000);
      setSaving(false);
      return true;
    } catch (e) {
      setSaveError(String(e));
      setSaving(false);
      return false;
    }
  }, [mode, editJson, config, t]);

  const mergeRecommended = (rec: CodexConfig) => {
    const merged = deepMerge(config, rec);
    setConfig(merged);
    setEditJson(JSON.stringify(merged, null, 2));
    setToast(t("settings.loadedRecommended", "Recommended config loaded"));
    setTimeout(() => setToast(""), 2000);
  };

  const handleLoadRecommended = () => {
    const { needPicker, defaultPreset } = planPresetLoad(presets);
    if (needPicker) setPickerOpen(true);
    else if (defaultPreset) mergeRecommended(render(defaultPreset));
    else {
      setToast(t("settings.preset.empty"));
      setTimeout(() => setToast(""), 2000);
    }
  };

  // 设计稿分区顺序：核心模型 / 审批与沙箱 / 推理与详细度 / 模型提供方 / MCP / 终端 …（schema 内顺序不动，这里只重排展示）。
  const sections = useMemo(() => {
    const order = ["core", "approval", "reasoning", "providers", "mcp", "tui"];
    const rank = (id: string) => { const i = order.indexOf(id); return i < 0 ? order.length : i; };
    return [...CODEX_SECTIONS].sort((a, b) => rank(a.id) - rank(b.id));
  }, []);

  // model_provider 候选 = 内置 openai + 配置里 [model_providers] 的 id（含 aidog），当前值不在列表也保留。
  const providerOptions = useMemo(() => {
    const mp = config.model_providers;
    const ids = mp && typeof mp === "object" ? Object.keys(mp as Record<string, unknown>) : [];
    return Array.from(new Set(["openai", ...ids, ...(typeof config.model_provider === "string" && config.model_provider ? [config.model_provider] : [])]));
  }, [config.model_providers, config.model_provider]);

  const renderSection = (section: (typeof CODEX_SECTIONS)[number]) => (
    <div>
      {section.fields.map((rawField) => {
        const field = rawField.key === "model_provider" ? { ...rawField, options: providerOptions } : rawField;
        const hasDefault = Object.prototype.hasOwnProperty.call(recommended, field.key);
        const defaultValue = hasDefault ? recommended[field.key] : undefined;
        return (
          <FieldRenderer
            keyTitle
            key={field.key}
            field={field}
            value={config[field.key]}
            onChange={(v) => updateField(field.key, v)}
            t={t}
            defaultValue={defaultValue}
            onReset={hasDefault ? () => updateField(field.key, defaultValue) : undefined}
          />
        );
      })}
    </div>
  );

  return (
    <div data-testid="codex-settings">
      <SettingsHeader
        title="Codex"
        sub={t("st.codex.sub", "Edit ~/.codex/config.toml. It is backed up before saving and only the keys you changed are touched.")}
        mode={mode}
        onModeChange={(m) => {
          if (m === "json") setEditJson(JSON.stringify(config, null, 2));
          setMode(m);
        }}
        onLoadRecommended={handleLoadRecommended}
        onSave={handleSave}
        saving={saving}
        toast={toast}
        dirty={dirty}
      />

      {mode === "json" ? (
        <div style={{ display: "flex", flexDirection: "column", height: "calc(100vh - 300px)", minHeight: 320 }}>
          <JsonCodeEditor fill value={editJson} onChange={setEditJson} error={saveError} />
        </div>
      ) : (
        <>
          {sections.map((section, idx) => (
            <StSec key={section.id} id={section.id} first={idx === 0} title={t(section.labelKey)}>
              {renderSection(section)}
            </StSec>
          ))}
          {saveError && (
            <div style={{ fontSize: 14, color: "var(--color-danger)", wordBreak: "break-all" }}>{saveError}</div>
          )}
        </>
      )}
      {pickerOpen && (
        <PresetPickerDialog
          presets={presets}
          onSelect={(p) => { setPickerOpen(false); mergeRecommended(render(p)); }}
          onCancel={() => setPickerOpen(false)}
        />
      )}
    </div>
  );
}
