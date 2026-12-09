import { useState, useEffect, useCallback, useMemo } from "react";
import { useTranslation } from "react-i18next";
import { piApi, settingsPresetApi, type SettingsPreset } from "../services/api";
import { FieldRenderer } from "../components/settings/editors";
import { PresetPickerDialog } from "../components/settings/PresetPickerDialog";
import { planPresetLoad } from "../services/preset-select";
import { PI_SECTIONS } from "../services/pi-settings-schema";
import { deepMerge } from "../utils/deepMerge";
import { stableStringify, JsonCodeEditor } from "../components/shared";
import { SettingsHeader } from "../components/settings/SettingsHeader";
import { StSec } from "../components/settings/st";

type PiConfig = Record<string, unknown>;

// ─── pi Global Settings Page ───────────────────────────────
// 结构照搬 CodexSettings：整份读 → GUI/JSON 双模式编辑 → 整份写回，
// 因此 schema 未覆盖的键往返后原样保留。pi 存的是 JSON，比 Codex 少一层 TOML 转换。

export function PiSettings() {
  const { t } = useTranslation();
  const [mode, setMode] = useState<"gui" | "json">("gui");
  const [config, setConfig] = useState<PiConfig>({});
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
  const recommended: PiConfig = useMemo(() => planPresetLoad(presets).defaultPreset?.config ?? {}, [presets]);

  useEffect(() => {
    const load = async () => {
      try {
        const list = await settingsPresetApi.list("pi").catch((e) => { console.error(e); return [] as SettingsPreset[]; });
        setPresets(list);
        const stored = await piApi.read();
        // 从未配置过 → 默认填入推荐配置，便于用户一键起步。
        const data =
          stored && Object.keys(stored).length > 0
            ? stored
            : { ...(planPresetLoad(list).defaultPreset?.config ?? {}) };
        setConfig(data);
        setEditJson(JSON.stringify(data, null, 2));
        setBaseline(stableStringify(data));
      } catch (e) {
        console.error("pi_settings_read:", e);
      }
    };
    load();
  }, []);

  const updateField = useCallback((field: string, value: unknown) => {
    setConfig((prev) => {
      const next: PiConfig = {};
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
      const value: PiConfig = mode === "json" ? JSON.parse(editJson) : { ...config };
      await piApi.write(value);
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

  const mergeRecommended = (rec: PiConfig) => {
    const merged = deepMerge(config, rec);
    setConfig(merged);
    setEditJson(JSON.stringify(merged, null, 2));
    setToast(t("settings.loadedRecommended", "Recommended config loaded"));
    setTimeout(() => setToast(""), 2000);
  };

  const handleLoadRecommended = () => {
    const { needPicker, defaultPreset } = planPresetLoad(presets);
    if (needPicker) setPickerOpen(true);
    else if (defaultPreset) mergeRecommended(defaultPreset.config);
    else {
      setToast(t("settings.preset.empty"));
      setTimeout(() => setToast(""), 2000);
    }
  };

  // 设计稿分区顺序：默认 provider 与模型 / 思考 / 网络 / 隐私 / 界面（schema 内顺序不动，这里只重排展示）。
  const sections = useMemo(() => {
    const order = ["core", "behavior", "network", "advanced", "ui"];
    const rank = (id: string) => { const i = order.indexOf(id); return i < 0 ? order.length : i; };
    return [...PI_SECTIONS].sort((a, b) => rank(a.id) - rank(b.id));
  }, []);

  const renderSection = (section: (typeof PI_SECTIONS)[number]) => (
    <div>
      {section.fields.map((field) => {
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
    <div data-testid="pi-settings">
      <SettingsHeader
        title="Pi"
        sub={t("st.pi.sub", "Edit ~/.pi/agent/settings.json. It is backed up before saving and only the keys you changed are touched.")}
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
          onSelect={(p) => { setPickerOpen(false); mergeRecommended(p.config); }}
          onCancel={() => setPickerOpen(false)}
        />
      )}
    </div>
  );
}
