// Claude Code 设置页「核心」「权限」的业务化控件（J3 设置稿）：努力级别分段、开关带推荐胶囊、数字框带单位、权限模式选择卡。
import { useState } from "react";
import type { TFunction } from "i18next";
import { stableStringify } from "../shared";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { OptionCombobox } from "./editors";
import { StRow, StSeg, StUnit } from "./st";

type Cfg = Record<string, any>;
type Update = (field: string, value: any) => void;

const MODEL_OPTIONS = ["claude-opus-4-5", "claude-sonnet-4-5", "claude-haiku-4-5", "opus", "sonnet", "haiku"];
const EFFORTS = ["low", "medium", "high", "xhigh"] as const;
const PERM_MODES = ["default", "acceptEdits", "plan", "auto", "dontAsk", "bypassPermissions"] as const;

/** 与推荐值不同时，在控件左侧给出琥珀胶囊（点击即套用推荐值）。 */
function Rec({ k, cfg, def, t, update, fmt }: { k: string; cfg: Cfg; def: Cfg; t: TFunction; update: Update; fmt?: (v: any) => string }) {
  if (!Object.prototype.hasOwnProperty.call(def, k) || stableStringify(cfg[k]) === stableStringify(def[k])) return null;
  const v = def[k];
  const text = fmt ? fmt(v) : typeof v === "boolean" ? (v ? t("st.on", "on") : t("st.off", "off")) : String(v);
  return (
    <button type="button" className="st-rec" data-testid={`rec-${k}`} title={t("st.claude.applyRec", "Apply the recommended value")} onClick={() => update(k, v)}>
      {t("st.claude.rec", "Recommended: {{v}}", { v: text })}
    </button>
  );
}

/** 设计稿「核心」七行：模型 / 努力级别 / 始终启用思考 / 自动记忆 / 署名 / 清理周期 / 自动更新通道。 */
export function ClaudeCoreRows({ config, defaultConfig, update, t }: { config: Cfg; defaultConfig: Cfg; update: Update; t: TFunction }) {
  const attr = (config.attribution ?? {}) as Record<string, string>;
  const setAttr = (field: "commit" | "pr", v: string) => update("attribution", { ...attr, [field]: v });
  // 署名三态：缺省（Claude Code 默认署名）/ 隐藏（两项均为空串）/ 自定义（任一项有文本）；自定义态由本地 state 保持，避免清空文本时跳回隐藏。
  const derived: "default" | "hidden" | "custom" = config.attribution === undefined ? "default" : Object.values(attr).some(Boolean) ? "custom" : "hidden";
  const [customPick, setCustomPick] = useState(false);
  const attrMode = customPick ? "custom" : derived;
  const pickAttr = (m: string) => {
    setCustomPick(m === "custom");
    if (m === "default") update("attribution", undefined);
    else if (m === "hidden") update("attribution", { commit: "", pr: "" });
    else update("attribution", { commit: attr.commit ?? "", pr: attr.pr ?? "" });
  };
  const days = config.cleanupPeriodDays;
  const rec = (k: string, fmt?: (v: any) => string) => <Rec k={k} cfg={config} def={defaultConfig} t={t} update={update} fmt={fmt} />;
  const effortOpts = [...EFFORTS, ...(config.effortLevel && !(EFFORTS as readonly string[]).includes(config.effortLevel) ? [config.effortLevel] : [])];
  return (
    <>
      <StRow testId="claude-row-model" title={t("settings.f_model", "Model")} desc={t("st.claude.d_model", "Default model for new sessions; mapped to a real platform by the AiDog group.")}>
        <div style={{ width: 240 }}>
          <OptionCombobox id="claude-model" value={config.model} onChange={(v) => update("model", v)} options={MODEL_OPTIONS} placeholder="claude-sonnet-4-5" />
        </div>
      </StRow>
      <StRow testId="claude-row-effort" title={t("settings.f_effortLevel", "Effort level")}>
        {rec("effortLevel", (v) => t(`st.effort.${v}`, String(v)))}
        <StSeg
          value={config.effortLevel ?? ""}
          onChange={(v) => update("effortLevel", v)}
          label={t("settings.f_effortLevel", "Effort level")}
          options={effortOpts.map((e) => ({ id: e, label: String(t(`st.effort.${e}`, e)), testId: `claude-effort-${e}` }))}
        />
      </StRow>
      <StRow testId="claude-row-thinking" title={t("settings.f_alwaysThinkingEnabled", "Always thinking")}>
        {rec("alwaysThinkingEnabled")}
        <Switch checked={!!config.alwaysThinkingEnabled} onCheckedChange={(v) => update("alwaysThinkingEnabled", v || undefined)} aria-label={t("settings.f_alwaysThinkingEnabled", "Always thinking")} data-testid="claude-thinking" />
      </StRow>
      <StRow testId="claude-row-memory" title={t("settings.f_autoMemoryEnabled", "Auto memory")} desc={t("st.claude.d_autoMemory", "Let Claude write cross-session preferences to the memory directory.")}>
        {rec("autoMemoryEnabled")}
        <Switch checked={!!config.autoMemoryEnabled} onCheckedChange={(v) => update("autoMemoryEnabled", v || undefined)} aria-label={t("settings.f_autoMemoryEnabled", "Auto memory")} data-testid="claude-memory" />
      </StRow>
      <StRow testId="claude-row-attribution" title={t("settings.f_attribution", "Attribution")} desc={t("st.claude.d_attribution", "How commits and PR descriptions are attributed.")}>
        <Select value={attrMode} onValueChange={pickAttr}>
          <SelectTrigger style={{ width: 170 }} aria-label={t("settings.f_attribution", "Attribution")} data-testid="claude-attribution-mode"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="default">{t("st.claude.attr.default", "Default attribution")}</SelectItem>
            <SelectItem value="hidden">{t("st.claude.attr.hidden", "No attribution")}</SelectItem>
            <SelectItem value="custom">{t("st.claude.attr.custom", "Custom")}</SelectItem>
          </SelectContent>
        </Select>
      </StRow>
      {attrMode === "custom" && (
        <StRow testId="claude-row-attribution-custom" title={t("st.claude.attr.fields", "Custom attribution")}>
          <Input style={{ width: 168 }} aria-label={t("settings.attribution.commit", "Commit Author")} placeholder={t("settings.attribution.commit", "Commit Author")} value={attr.commit ?? ""} onChange={(e) => setAttr("commit", e.target.value)} />
          <Input style={{ width: 168 }} aria-label={t("settings.attribution.pr", "PR Author")} placeholder={t("settings.attribution.pr", "PR Author")} value={attr.pr ?? ""} onChange={(e) => setAttr("pr", e.target.value)} />
        </StRow>
      )}
      <StRow testId="claude-row-cleanup" title={t("settings.f_cleanupPeriodDays", "Cleanup period")} desc={t("st.claude.d_cleanup", "Session records older than this many days are cleaned up automatically.")}>
        {rec("cleanupPeriodDays")}
        <Input
          type="number"
          min={0}
          className="st-num"
          aria-label={t("settings.f_cleanupPeriodDays", "Cleanup period")}
          data-testid="claude-cleanup"
          placeholder="30"
          value={days ?? ""}
          onChange={(e) => update("cleanupPeriodDays", e.target.value === "" ? undefined : Math.max(0, Math.floor(Number(e.target.value) || 0)))}
        />
        <StUnit>{t("st.claude.days", "days")}</StUnit>
      </StRow>
      <StRow testId="claude-row-channel" title={t("settings.f_autoUpdatesChannel", "Auto updates channel")}>
        <Select value={config.autoUpdatesChannel ?? "__none__"} onValueChange={(v) => update("autoUpdatesChannel", v === "__none__" ? undefined : v)}>
          <SelectTrigger style={{ width: 130 }} aria-label={t("settings.f_autoUpdatesChannel", "Auto updates channel")}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="__none__">—</SelectItem>
            <SelectItem value="stable">stable</SelectItem>
            <SelectItem value="latest">latest</SelectItem>
          </SelectContent>
        </Select>
      </StRow>
    </>
  );
}

/** 权限默认模式：六张选择卡（radio），当前模式描边；未设置时按「标准模式」高亮。 */
export function PermissionModeCards({ perms, update, t }: { perms: Cfg; update: Update; t: TFunction }) {
  const cur = perms.defaultMode ?? "default";
  const pick = (m: string) => update("permissions", { ...perms, defaultMode: m });
  return (
    <div className="st-cards c3" role="radiogroup" aria-label={t("settings.permissionsDefaultMode", "Default permission mode")} data-testid="perm-mode-cards">
      {PERM_MODES.map((m) => (
        <button key={m} type="button" role="radio" aria-checked={cur === m} className={`st-opt${cur === m ? " on" : ""}`} data-state={cur === m ? "on" : "off"} data-testid={`perm-mode-${m}`} onClick={() => pick(m)}>
          <b>{t(`settings.perm.mode_${m}`, m)}<span className="rd0" /></b>
          <small>{t(`settings.perm.mode_${m}_desc`, "")}</small>
        </button>
      ))}
    </div>
  );
}
