// PlatformEditForm — Platforms 编辑/新建表单（全屏视图，showForm=true 时渲染）。
// ponytail: 从 Platforms 主组件抽出的纯展示组件。所有 state 经 props 从 usePlatformsState 传入，
//   不持有自己的 state；表单分区（endpoints/models/budgets/breaker/group/expires）
//   均为 props 驱动的 JSX，无跨组件 setState。
// 票 14（issue #58）：控件对草稿只经 s.form 的 draft + patch 一个口（兼容 setter 层已删）。
import { useEffect, useState } from "react";
import { ProtocolLogo } from "../../domains/platforms/ProtocolLogo";
import { MODEL_SLOTS } from "../../domains/platforms/constants";
import { slotList } from "../../domains/platforms/slotValue";
import { AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle } from "@/components/ui/alert-dialog";
import { getClientVocab, serializePlatformTimeWindows, parsePlatformHolidayCalendar, serializePlatformHolidayCalendar, parseSubscriptionStartDate, serializeSubscriptionStartDate, validSubscriptionStartDate, beijingToday, type ClientVocabCategory } from "../../services/api";
import { useTranslation } from "react-i18next";
import { SmartPasteModal } from "../../components/platforms/SmartPasteModal";
import {
  SearchableProtocolSelect, MockConfigEditor, allConfiguredModelValues,
  type ProtocolOption,
} from "../../domains/platforms";
import { buildProtocolsFromPresets, getProtocolUsageWarning, getDefaultHolidayCalendar } from "../../domains/platforms/defaults";
import { HolidayCalendarSelect } from "./HolidayCalendarSelect";
import { useThemeMode } from "../../themes/useThemeMode";
import type { PlatformsState } from "./usePlatformsState";
import type { PlatformDraft } from "../../domains/platforms/platformDraft";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Alert } from "@/components/ui/alert";
// 表单分区组件（9 个 section + FormSection / ApiKeyField / toDatetimeLocal）从此导入。
// ponytail: 抽到 formSections.tsx 以控制本文件行数；主组件仅消费 props 派发。
import {
  FormSection, ApiKeyField,
  DevinConfigSection, PassThroughSection, EndpointsSection,
  BreakerSection, PeakSection, RateLimitsSection, GroupAssignSection,
  ExpirySection, QuotaSection, DirectModelsSection, AppbuilderKeySection, ClientWhitelistSection,
  ProxyEnabledSection,
} from "./formSections";
import { ModelsMatrixSection } from "./ModelsMatrixSection";
import { MultiKeyPreview } from "./MultiKeyPreview";
import { makeRipple } from "../../components/shared";
import { EditNav, EditSectionBlock, useResetScrollOnMount, type EditSection } from "./EditNav";
import "./pe.css";

export function PlatformEditForm({ s }: { s: PlatformsState }) {
  const { t, i18n } = useTranslation();
  const themeMode = useThemeMode();

  // ponytail: slice 化后 form 字段全部从 s.form 读，list/quota slice 本视图不直接消费。
  // 票 14：草稿 = s.form.draft（PlatformDraft），写经 s.form.patch（UI 瞬时态仍是独立 setter）。
  const {
    draft, patch,
    editing, showPaste, pasteInitialText, setShowPaste, setPasteInitialText,
    isMock, isPassThrough, keyOptional, apiKeyMissing,
    showKey, setShowKey,
    batchPreviewKeys, handleApiKeyChange, previewNames,
    quotaVariants, handleQuotaVariantChange, setQuotaSourceExplicit,
    breakerDefaults, windowsTz, setWindowsTz,
    expiryEnabled, setExpiryEnabled,
    customSlotDefs,
    activeDropdown, setActiveDropdown,
    fetching, fetchError, fetchInfo, handleFetchModels, handleFillAll,
    saveError,
    handleSave, resetForm, applyPaste, handleModelsChange, handleProtocolChange,
  } = s.form;

  const {
    name, protocol, codingPlan, apiKey, models, availableModels, endpoints, extra,
    appbuilderKey, customSlotValues, disabledSlots,
    proxyEnabled,
  } = draft;
  // 草稿单字段 SetStateAction setter（ModelsMatrixSection props 适配；其余 section 直接收 draft + patch）。
  const patchOf = <K extends keyof PlatformDraft>(k: K) => (v: React.SetStateAction<PlatformDraft[K]>) =>
    patch({ [k]: typeof v === "function" ? (v as (prev: PlatformDraft[K]) => PlatformDraft[K])(draft[k]) : v });
  // groupDetails 在 list slice（list 态字段，经 listDeps 注入 form hook 但 owner 是 list）。
  const { groupDetails } = s.list;
  const { getPrimaryBaseUrl } = s;

  // ── 分区（设计稿 J2c 平台编辑）：左侧菜单每项独立切换右侧视图；字段与保存逻辑不变，只改布局 ──
  const showQuota = !isMock && !isPassThrough;
  const showPeak = !isMock && !isPassThrough;
  const showModels = !isMock && !isPassThrough;
  const showRateLimits = !isPassThrough;
  // 导航项右侧计数（额度窗口条数 / 高峰窗口数 / 模型槽位 已填/总数 / 所属分组数）
  const quotaN = (draft.rateLimits?.quota_windows?.length ?? 0) + (draft.manualBudgets ?? []).filter((b) => b.enabled).length;
  const slotDefs = MODEL_SLOTS.filter((sl) => (sl.key !== "fable" && sl.key !== "jev") || slotList((models as Record<string, never>)[sl.key]).length > 0);
  const slotFilled = slotDefs.filter((sl) => slotList((models as Record<string, never>)[sl.key]).length > 0).length;
  const peakN = draft.peak?.length ?? 0;
  const groupN = draft.joinGroupIds?.length ?? 0;
  const sections: EditSection[] = [
    { id: "common", label: t("platform.edit.secCommon", "Essentials"), count: showModels && slotDefs.length > 0 ? `${slotFilled}/${slotDefs.length}` : undefined },
    ...(showQuota ? [{ id: "quota", label: t("platform.edit.secQuota", "Quota windows"), desc: t("platform.edit.descQuota", "Balance and plan quota queries, manual budgets and quota windows."), count: quotaN > 0 ? t("platform.edit.countItems", "{{n}} items", { n: quotaN }) : undefined }] : []),
    ...(showRateLimits ? [{ id: "ratelimits", label: t("platform.edit.secRateLimits", "Rate limits"), desc: t("platform.edit.descRateLimits", "Concurrency, RPM, TPM and per-model rules; scheduling excludes the platform when exceeded.") }] : []),
    ...(showPeak ? [{ id: "peak", label: t("platform.edit.secPeak", "Peak hours"), desc: t("platform.edit.descPeak", "Peak windows with price multipliers and the disable-during-peak switch."), count: peakN > 0 ? t("platform.edit.countWindows", "{{n}} windows", { n: peakN }) : undefined }] : []),
    { id: "groups", label: t("platform.edit.secGroups", "Groups & order"), desc: t("platform.edit.descGroups", "Tick the groups this platform joins; adjust order and tier L."), count: groupN > 0 ? t("platform.edit.countGroups", "{{n}} groups", { n: groupN }) : undefined },
  ];
  useResetScrollOnMount();
  const [deleteOpen, setDeleteOpen] = useState(false);
  // 高级（使用代理 / 过期时间 / 客户端白名单）默认折叠；已配置过任一项时默认展开，用户点击后以用户为准。
  const [advUser, setAdvUser] = useState<boolean | null>(null);
  const advDefault = proxyEnabled || (draft.expiresAt ?? 0) > 0 || (draft.allowedClients?.length ?? 0) > 0 || (draft.uaRules?.length ?? 0) > 0;
  const advOpen = advUser ?? advDefault;
  // 左右主从切换：active 指当前显示的分区（菜单每项独立视图，非滚动锚定）；
  // 协议切换（mock/透传）裁掉分区时回落到第一项。
  const [activeRaw, setActiveRaw] = useState("common");
  const active = sections.some((x) => x.id === activeRaw) ? activeRaw : sections[0].id;
  // 客户端词表（只读 command）：白名单区块渲染时拉一次。
  const [clientVocab, setClientVocab] = useState<ClientVocabCategory[]>([]);
  useEffect(() => {
    if (isMock) return;
    let cancelled = false;
    getClientVocab().then(v => { if (!cancelled) setClientVocab(v); });
    return () => { cancelled = true; };
  }, [isMock]);
  // 额度窗口编辑块挂进「额度窗口」区块的插槽（RateLimitsSection 内部状态不拆，只经 portal 搬位置）。
  const [windowsSlot, setWindowsSlot] = useState<HTMLElement | null>(null);

  // 协议本地化 label 映射（共享 hook 全表）。fallback: PROTOCOL_LABELS 硬编码 → key；
  // 切语言重拉。全表覆盖原「仅 2 key」最小拉取（docPromise 单例缓存，无额外 RPC）。
  // 品牌色（async 派生自 registry platform.json 的 color）；首帧 fallback var(--accent)。
  // SmartPasteModal presets（ProtocolOption[]，hosts 内联派生）；首帧空数组（弹窗未开时不渲染）。
  const [presets, setPresets] = useState<ProtocolOption[]>([]);
  useEffect(() => {
    let cancelled = false;
    buildProtocolsFromPresets(i18n.language).then(list => { if (!cancelled) setPresets(list); });
    return () => { cancelled = true; };
  }, [i18n.language]);
  // 平台使用风险提示（数据驱动：registry platform.json `usage_warning`，如腾讯 Coding Plan 条款）。
  const [usageWarning, setUsageWarning] = useState("");
  const [defaultHolidayCalendar, setDefaultHolidayCalendar] = useState<string>();
  useEffect(() => {
    let cancelled = false;
    setDefaultHolidayCalendar(undefined);
    getDefaultHolidayCalendar(protocol).then(code => { if (!cancelled) setDefaultHolidayCalendar(code); }).catch(() => {});
    return () => { cancelled = true; };
  }, [protocol]);
  const platformCalendar = parsePlatformHolidayCalendar(extra) ?? defaultHolidayCalendar;
  useEffect(() => {
    let cancelled = false;
    getProtocolUsageWarning(protocol, i18n.language).then(w => { if (!cancelled) setUsageWarning(w); });
    return () => { cancelled = true; };
  }, [protocol, i18n.language]);
  return (
    <div className="pe" data-testid="platform-edit-page">
      {/* 粘顶标题栏：在页面滚动容器内 sticky */}
      <div className="pe-h" data-testid="pe-header">
        <Button variant="ghost" className="pe-back" onClick={resetForm}>
          ‹ {t("nav.platforms", "Groups & platforms")}
        </Button>
        <div className="pe-title">
          {editing && <ProtocolLogo protocol={editing.platform_type} size={30} />}
          <h2>{editing ? t("platform.edit.title", "Edit platform · {{name}}", { name: editing.name }) : t("platform.add")}</h2>
          {editing && (
            <span className="pe-status" data-testid="pe-status" title={getPrimaryBaseUrl(editing.platform_type, editing.endpoints ?? []) || editing.base_url}
              data-state={editing.status === "enabled" ? "ok" : editing.status === "auto_disabled" ? "warn" : "off"}>
              {editing.status === "enabled" ? t("platform.edit.statusOk", "Normal") : editing.status === "auto_disabled" ? t("platform.statusAutoDisabled", "Tripped") : t("platform.statusDisabled", "Disabled")}
            </span>
          )}
        </div>
        <div className="pe-actions">
          {!editing && (
            <Button variant="outline" onClick={() => setShowPaste(true)}>
              {t("platform.paste.title", "Smart Detect")}
            </Button>
          )}
          {editing && (
            <Button variant="outline" className="pe-del" data-testid="pe-delete" onClick={() => setDeleteOpen(true)}>
              {t("platform.deleteTitle", "Delete platform")}
            </Button>
          )}
          <Button variant="outline" onClick={resetForm}>{t("action.cancel")}</Button>
          <Button className="ripple" style={{ background: "var(--foreground)", color: "var(--background)" }} onClick={(e) => { makeRipple(e); handleSave(); }}
            disabled={!name || protocol === "unknown" || (protocol === "qianfan_coding" && !validSubscriptionStartDate(parseSubscriptionStartDate(extra)))
              // passthrough（自定义透传）：base_url 与 api_key 都必填（共识稿 §2）
              || (isPassThrough ? (endpoints.length === 0 || !apiKey)
              : (!isMock && !keyOptional && (endpoints.length === 0 || !apiKey)))}>
            {editing
              ? t("action.save")
              : batchPreviewKeys && batchPreviewKeys.length > 1
                ? t("platform.batch.createN", "Batch Create ({{n}})", { n: batchPreviewKeys.length })
                : t("action.create")}
          </Button>
        </div>
      </div>

      {showPaste && (
        <SmartPasteModal
          presets={presets}
          onApply={applyPaste}
          initialText={pasteInitialText}
          onClose={() => { setShowPaste(false); setPasteInitialText(undefined); }}
        />
      )}

      <div className="pe-grid">
        <EditNav sections={sections} active={active} onSelect={setActiveRaw} label={t("platform.edit.navLabel", "Sections")} />
        <div className="pe-main animate-fade-in">
          {active === "common" && (
          <EditSectionBlock id="common" section={sections[0]}>
            <div className="pe-sub" data-testid="pe-sub-basic">
              <h4>{t("platform.edit.secBasic", "Basic info")}</h4>
              <p className="pe-sec-desc">{t("platform.edit.descBasic", "Name, protocol, proxy, expiry and client allowlist.")}</p>
            <div className="pe-fields">
              <Input className="input" placeholder={t("platform.name")} value={name}
                onChange={(e) => patch({ name: e.target.value })} />
              {/* 协议可改（2026-10-27 用户拍板）：编辑态与创建态同款选择器；unknown 修复/正常切换共用 handleProtocolChange */}
              <SearchableProtocolSelect
                value={protocol}
                codingPlan={codingPlan}
                onChange={handleProtocolChange}
              />
              <HolidayCalendarSelect
                value={parsePlatformHolidayCalendar(extra)}
                inheritedValue={defaultHolidayCalendar}
                onChange={calendar => patch({ extra: serializePlatformHolidayCalendar(extra, calendar) })}
                t={t}
              />
              {protocol === "qianfan_coding" && (
                <label>
                  {t("platform.subscriptionStartDate", "Subscription start date (Beijing time)")}
                  <Input type="date" max={beijingToday()} data-testid="subscription-start-date" value={parseSubscriptionStartDate(extra)}
                    onChange={e => {
                      const date = e.target.value;
                      patch({ extra: serializeSubscriptionStartDate(extra, date) });
                    }} />
                  {!parseSubscriptionStartDate(extra) && <span>{t("platform.subscriptionDateMissing", "Set a start date to estimate the monthly quota.")}</span>}
                  {!validSubscriptionStartDate(parseSubscriptionStartDate(extra)) && <span role="alert">{t("platform.subscriptionDateInvalid", "Enter a valid date no later than today in Beijing.")} <button type="button" data-testid="subscription-date-clear" onClick={() => patch({ extra: serializeSubscriptionStartDate(extra, "") })}>{t("action.clear", "Clear")}</button></span>}
                </label>
              )}
              {usageWarning && (
                <Alert variant="destructive" data-testid="platform-usage-warning">{usageWarning}</Alert>
              )}
              {protocol === "unknown" && (
                <p role="alert">{t("platform.unknownProtocolSave", "Select a valid protocol before saving")}</p>
              )}
            </div>

            {/* Mock 平台配置编辑器（仅 mock 平台显示，替代 endpoints / API Key / 模型） */}
            {isMock && (
              <FormSection title={t("platform.sectionSpecial", "Special Config")}>
                <MockConfigEditor config={draft.mockConfig} onChange={(c) => patch({ mockConfig: c })} />
              </FormSection>
            )}

            {/* Devin 平台配置（可选 timeout/mode，仅 devin 协议显示；org_id 走上方 requires 表单） */}
            {protocol === "devin" && (
              <DevinConfigSection config={draft.devinConfig} onChange={patchOf("devinConfig")} t={t} />
            )}

            {/* 高级：使用代理 / 过期时间 / 客户端白名单（旧功能全量保留，默认折叠） */}
            <div className="pe-subsec" data-testid="pe-advanced" data-state={advOpen ? "open" : "closed"}>
              <button type="button" className="pe-adv-t" data-testid="pe-advanced-toggle" aria-expanded={advOpen} onClick={() => setAdvUser(!advOpen)}>
                <svg width="12" height="12" viewBox="0 0 12 12" fill="none" style={{ transform: advOpen ? "rotate(90deg)" : undefined, transition: "transform .18s" }}><path d="M4 2.5L8 6l-4 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
                <span style={{ whiteSpace: "nowrap" }}>{t("platform.edit.advanced", "Advanced")}</span>
                <span className="pe-nav-c" style={{ fontWeight: 500 }}>{t("platform.edit.advancedHint", "Proxy, expiry, client allowlist")}</span>
              </button>
              <div style={{ display: advOpen ? "flex" : "none", flexDirection: "column", gap: 22 }}>
                {/* 使用代理（issue #64 T03）：写 extra.proxy_enabled；mock 无出站不渲染 */}
                {!isMock && (
                  <ProxyEnabledSection
                    enabled={proxyEnabled}
                    onChange={(v) => patch({ proxyEnabled: v })}
                    t={t}
                  />
                )}

                {/* 过期时间（可选） */}
                <ExpirySection
                  draft={draft} patch={patch}
                  expiryEnabled={expiryEnabled} setExpiryEnabled={setExpiryEnabled}
                  themeMode={themeMode}
                  t={t}
                />

                {/* 客户端白名单：extra.allowed_clients；空 = 全放行（路由拦截见票 04） */}
                {!isMock && (
                  <ClientWhitelistSection
                    vocab={clientVocab}
                    draft={draft} patch={patch}
                    t={t}
                  />
                )}
              </div>
            </div>
            </div>
            <div className="pe-sub" data-testid="pe-sub-api">
              <h4>{t("platform.edit.secApi", "Endpoints & keys")}</h4>
              <p className="pe-sec-desc">{t("platform.edit.descApi", "Upstream endpoints, API keys and circuit breaker.")}</p>
            {/* 自定义透传（passthrough）配置：base_url + apikey + 认证 header 预设（共识稿 §2） */}
            {isPassThrough && (
              <PassThroughSection
                draft={draft} patch={patch}
                showKey={showKey} setShowKey={setShowKey}
                t={t}
              />
            )}

            {/* Protocol Endpoints（mock / 透传平台隐藏，无可编辑上游） */}
            {!isMock && !isPassThrough && (
              <>
                <EndpointsSection draft={draft} patch={patch} protocol={protocol} t={t} />

                {/* Token（创建态多行 = 每行一个，批量创建；编辑态单行单平台） */}
                <FormSection title={t("platform.sectionAuth", "Authentication")}>
                  <ApiKeyField
                    value={apiKey} onChange={handleApiKeyChange} show={showKey} onToggleShow={() => setShowKey(!showKey)}
                    editing={!!editing} multiline={!editing}
                    placeholder={editing
                      ? t("platform.tokenPlaceholderEdit", "Token")
                      : t("platform.tokenPlaceholder", "Token (one per line; multiple lines create multiple platforms)")}
                  />
                </FormSection>

                {/* 多 key 批量创建实时预览（创建态 + 非 keyOptional + 多 key 时触发，D1/D2/D3）。
                    只读确认：name 自动生成 `{base}-{key尾4位}` 撞名追号，确认后复用 runBatchCreateFromPaste。 */}
                {batchPreviewKeys && batchPreviewKeys.length > 1 && !keyOptional && (
                  <MultiKeyPreview
                    keys={batchPreviewKeys}
                    previewNames={previewNames}
                    protocol={protocol}
                    baseUrl={getPrimaryBaseUrl(protocol, endpoints)}
                    t={t}
                  />
                )}
              </>
            )}

            {/* qianfan AppBuilder 凭据（独立搜索转发，票 20）：extra.appbuilder_key，仅 qianfan 平台展示 */}
            {protocol === "qianfan" && (
              <AppbuilderKeySection
                value={appbuilderKey} onChange={(v) => patch({ appbuilderKey: v })}
                t={t}
              />
            )}

            {/* 熔断（Circuit Breaker 覆盖；空 = 继承全局默认） */}
            {!isPassThrough && (
              <BreakerSection
                defaults={breakerDefaults}
                draft={draft} patch={patch}
                t={t}
              />
            )}
            </div>
            {showModels && (
            <div className="pe-sub" data-testid="pe-sub-models">
              <h4>{t("platform.edit.secModels", "Model slots")}</h4>
              <p className="pe-sec-desc">{t("platform.edit.descModels", "Pick the upstream model per request category; time-based switching and direct models.")}</p>
              {/* Models Matrix — 默认列 + 时段档列合并 card（PRD 07-09） */}
              <ModelsMatrixSection
                models={models} onModelsChange={handleModelsChange}
                activeDropdown={activeDropdown} setActiveDropdown={setActiveDropdown}
                availableModels={availableModels} protocol={protocol}
                fetchError={fetchError} fetchInfo={fetchInfo} fetching={fetching}
                onFillAll={handleFillAll} onFetchModels={handleFetchModels}
                apiKeyMissing={apiKeyMissing} endpointsCount={endpoints.length} endpoints={endpoints}
                rules={draft.timeModels} setRules={patchOf("timeModels")} peak={draft.peak}
                tzMode={windowsTz} setTzMode={setWindowsTz}
                customSlotDefs={customSlotDefs ?? []} customSlotValues={customSlotValues}
                onCustomSlotChange={(slotName, chain) => patch({ customSlotValues: { ...customSlotValues, [slotName]: chain } })}
                disabledSlots={disabledSlots}
                onSlotEnabledChange={(slot, enabled) => patch({ disabledSlots: enabled ? disabledSlots.filter((x) => x !== slot) : [...new Set([...disabledSlots, slot])] })}
                t={t}
              />
              {/* 时段档（时段模型切换） */}
              <ModelsMatrixSection
                columns="time"
                titleOverride={t("platform.time_windows_section_title", "Time-based models")}
                models={models} onModelsChange={handleModelsChange}
                activeDropdown={activeDropdown} setActiveDropdown={setActiveDropdown}
                availableModels={availableModels} protocol={protocol}
                fetchError={fetchError} fetchInfo={fetchInfo} fetching={fetching}
                onFillAll={handleFillAll} onFetchModels={handleFetchModels}
                apiKeyMissing={apiKeyMissing} endpointsCount={endpoints.length}
                rules={draft.timeModels} setRules={patchOf("timeModels")} peak={draft.peak}
                tzMode={windowsTz} setTzMode={setWindowsTz}
                disabledSlots={disabledSlots}
                platformCalendar={platformCalendar}
                t={t}
              />
              {/* 直通模型（直接模型转发）：extra.direct_models */}
              <DirectModelsSection
                draft={draft} patch={patch}
                availableModels={availableModels} protocol={protocol}
                t={t}
              />
            </div>
            )}
          </EditSectionBlock>
          )}

          {showQuota && active === "quota" && (
            <EditSectionBlock id="quota" section={sections.find((x) => x.id === "quota")!}>
              {/* 配额查询（quota-ia 票 03）：Tab「自动脚本 / 手动预算」互斥；表单内切换只弹确认 + 记忆目标，清空在保存时由后端执行。 */}
              <QuotaSection
                onSourceChange={setQuotaSourceExplicit}
                protocol={protocol}
                variants={quotaVariants}
                onVariantChange={handleQuotaVariantChange}
                baseUrl={getPrimaryBaseUrl(protocol, endpoints)}
                apiKey={apiKey}
                platformId={editing?.id ?? null}
                draft={draft} patch={patch}
                editing={!!editing}
                t={t}
              />
              <div ref={setWindowsSlot} data-testid="pe-windows-slot" />
            </EditSectionBlock>
          )}

          {showRateLimits && active === "ratelimits" && (
            <EditSectionBlock id="ratelimits" section={sections.find((x) => x.id === "ratelimits")!}>
              {/* 限频（rate-limit-aware 票 04：extra.rate_limits / extra.quota_windows；额度窗口编辑块经 portal 显示在上一区块） */}
              <RateLimitsSection draft={draft} patch={patch} protocol={protocol} modelOptions={allConfiguredModelValues({ models, extra: serializePlatformTimeWindows("", draft.timeModels) })} platformCalendar={platformCalendar} windowsTarget={showQuota ? windowsSlot : null} t={t} />
            </EditSectionBlock>
          )}

          {showPeak && active === "peak" && (
            <EditSectionBlock id="peak" section={sections.find((x) => x.id === "peak")!}>
              {/* 高峰时段倍率（空数组 = 用 preset 默认 / 1.0） */}
              <PeakSection
                draft={draft} patch={patch}
                tzMode={windowsTz} setTzMode={setWindowsTz}
                protocol={protocol}
                platformCalendar={platformCalendar}
                themeMode={themeMode}
                t={t}
              />
            </EditSectionBlock>
          )}

          {active === "groups" && (
          <EditSectionBlock id="groups" section={sections[sections.length - 1]}>
            <GroupAssignSection
              editing={editing} groupDetails={groupDetails}
              draft={draft} patch={patch}
              t={t}
            />
          </EditSectionBlock>
          )}

          {saveError && (
            <div className="toast" style={{ fontSize: 14, wordBreak: "break-all" }}>
              {saveError}
            </div>
          )}
        </div>
      </div>
      {editing && (
        <AlertDialog open={deleteOpen} onOpenChange={(next) => { if (!next) setDeleteOpen(false); }}>
          <AlertDialogContent className="glass-elevated" style={{ maxWidth: 420, padding: "20px 22px" }}>
            <AlertDialogHeader>
              <AlertDialogTitle>{t("platform.deleteTitle", "Delete platform")}</AlertDialogTitle>
              <AlertDialogDescription>
                {t("platform.deleteConfirm", "“{{name}}” will be permanently deleted — its config, keys and all group links go with it. This cannot be undone. Delete it?").replace("{{name}}", editing.name)}
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>{t("action.cancel", "Cancel")}</AlertDialogCancel>
              <AlertDialogAction data-testid="pe-delete-confirm" onClick={() => { const id = editing.id; setDeleteOpen(false); resetForm(); void s.list.handleDelete(id); }}>
                {t("action.delete", "Delete")}
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      )}
    </div>
  );
}
