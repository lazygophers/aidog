import type { TFunction } from "i18next";
import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import claudeIcon from "../../assets/platforms/claude_code.svg";
import codexIcon from "../../assets/platforms/openai.svg";
import piIcon from "../../assets/platforms/pi.svg";
import type { Platform, RoutingMode } from "../../services/api";
import type { EditState, EditAction } from "../../domains/groups";
import { allConfiguredModelValues } from "../../domains/platforms";
import { useProtocolLabelMap } from "../../domains/platforms/useProtocolMeta";
import { platformSelectable, useInstalledPluginPlatformIds } from "../../domains/groups/useInstalledPluginPlatformIds";
import { F, S } from "../../domains/shared/tokens";
import { ROUTING_MODES, routingModeLabel, routingModeDesc, buildClaudeCommand, buildCodexCommand, buildPiCommand, PlatformPicker,
  PI_APIS, type PiApi, piApiLabel, parseGroupPiApi, setGroupPiApi } from "../../domains/groups";
import { CopyButton, SectionTabs, ModelPriceTag } from "../../components/shared";
import { useAllModelPrices } from "../../domains/platforms/modelPrices";
import { IconClose } from "../../components/icons";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";

export interface GroupEditPanelProps {
  edit: EditState;
  dispatchEdit: (a: EditAction) => void;
  platforms: Platform[];
  t: TFunction;
  onCancel: () => void;
  onSave: () => void;
}

/** 分组编辑全屏视图：基本信息 + 关联平台 + 模型映射 + 环境变量 + 中间件规则。 */
export function GroupEditPanel({ edit, dispatchEdit, platforms, t, onCancel, onSave }: GroupEditPanelProps) {
  const { target: editTarget, name: editName, mode: editMode, platformIds: editPlatformIds,
    mappings: editMappings, reqTimeout: editReqTimeout,
    connTimeout: editConnTimeout, maxRetries: editMaxRetries, purpose: editPurpose } = edit;
  // raw 平台过滤（issue #282 棒 B，#258 未安装不可选）：包已卸载/停用但平台行残留的
  // 插件平台不进可选列表。
  const installedIds = useInstalledPluginPlatformIds();
  const editPlatformOptions = platforms.filter(p => p.enabled && platformSelectable(p, installedIds));
  const { i18n } = useTranslation();
  // 协议 label 全表（共享 hook：首帧 {}，i18n.language 变化重取；PlatformPicker 下拉 option 共享）
  const labelMap = useProtocolLabelMap(i18n.language);
  // pi 线路协议存 group.extra，不在 UpdateGroup 字段集里 → 本地态 + 选中即写。
  const [piApi, setPiApi] = useState<PiApi>(() => parseGroupPiApi(editTarget?.group.extra ?? ""));
  const priceModels: Record<string, string[]> = {};
  for (const mapping of editMappings) {
    const platform = platforms.find(p => p.id === mapping.target_platform_id);
    if (!platform) continue;
    priceModels[platform.platform_type] = Array.from(new Set([
      ...(priceModels[platform.platform_type] ?? []),
      ...allConfiguredModelValues(platform),
      ...(mapping.target_model ? [mapping.target_model] : []),
    ]));
  }
  const allPrices = useAllModelPrices(priceModels);
  const editGroupId = editTarget?.group.id;
  // ── 高级 tab：模型映射 / 连接 ──
  const [advTab, setAdvTab] = useState("mappings");
  const groupTabs = [
    { id: "mappings", label: t("group.modelMappings", "Model Mappings") },
    { id: "connection", label: t("group.tabConnection", "Connection") },
  ];
  const activeTab = advTab;
  const editGroupExtra = editTarget?.group.extra ?? "";
  useEffect(() => { setPiApi(parseGroupPiApi(editGroupExtra)); }, [editGroupId, editGroupExtra]);
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 20, width: "100%" }}>
      {/* Header */}
      <div style={{ display: "flex", alignItems: "center", gap: 12 }}>
        <Button variant="ghost" size="icon" style={{ height: "auto" }} onClick={onCancel} title={t("action.cancel")}>
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
            <path d="M19 12H5M12 19l-7-7 7-7" />
          </svg>
        </Button>
        <div style={{ flex: 1 }}>
          <div style={{ fontSize: F.title, fontWeight: 700 }}>{editName || t("group.edit")}</div>
          <div className="text-secondary" style={{ fontSize: F.hint, marginTop: 2 }}>#{editTarget!.group.id}</div>
        </div>
        <CopyButton text={editTarget!.group.group_key} label={t("group.apiKey", "API Key")} title={t("group.copyApiKeyTitle", "Copy API Key (= group key)")} />
        <CopyButton text={buildClaudeCommand(editTarget!.group.group_key)} icon={<img src={claudeIcon} width={14} height={14} alt="Claude" />} title={t("group.copyCommand", "Copy launch command")} />
        <CopyButton text={buildCodexCommand(editTarget!.group.group_key)} icon={<img src={codexIcon} width={14} height={14} alt="Codex" />} title={t("group.copyCodexCommand", "Copy Codex command")} />
        <CopyButton text={buildPiCommand(editTarget!.group.group_key)} icon={<img src={piIcon} width={14} height={14} alt="pi" />} title={t("group.copyPiCommand", "Copy pi command")} />
        <Button variant="outline" onClick={onCancel}>{t("action.cancel")}</Button>
        <Button onClick={onSave} disabled={!editName}>{t("action.save")}</Button>
      </div>

      {/* Basic info */}
      <div className="glass-surface" style={{ padding: S.pad, display: "flex", flexDirection: "column", gap: S.gap }}>
        <div style={{ fontSize: F.label, fontWeight: 600, marginBottom: 4 }}>{t("group.basicInfo", "Basic Info")}</div>

        {/* Name */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "center", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>{t("group.name", "Group Name")}</span>
          <Input style={{ fontSize: F.body, padding: S.inputPad }}
            value={editName} onChange={e => dispatchEdit({ type: "patch", patch: { name: e.target.value } })} />
        </div>

        {/* 用途（自由文本，分组头展示；保存时经 group_set_purpose 写入） */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "center", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>{t("group.purpose", "Purpose")}</span>
          <Input data-testid="group-edit-purpose" style={{ fontSize: F.body, padding: S.inputPad }} maxLength={80}
            placeholder={t("group.purposePlaceholder", "e.g. Claude Code coding agents")}
            value={editPurpose} onChange={e => dispatchEdit({ type: "patch", patch: { purpose: e.target.value } })} />
        </div>

        {/* Group key（锁定，创建后不可改） */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "center", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>{t("group.groupKey", "Group key (auto-generated if empty)")}</span>
          <div style={{ display: "flex", gap: 6, alignItems: "center", minWidth: 0 }}>
            <Input style={{ fontSize: F.body, padding: S.inputPad, opacity: 0.7 }}
              value={editTarget!.group.group_key} disabled
              title={t("group.groupKeyLocked", "Group key is locked after creation and cannot be modified")} />
            <CopyButton text={editTarget!.group.group_key} title={t("group.copyApiKeyTitle", "Copy API Key (= group key)")} size={14} />
          </div>
        </div>

        {/* Routing mode */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "start", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)", paddingTop: 6 }}>{t("group.routingMode", "Routing mode")}</span>
          <div style={{ display: "flex", flexDirection: "column", gap: 4, minWidth: 0 }}>
            <Select value={editMode} onValueChange={(v) => dispatchEdit({ type: "patch", patch: { mode: v as RoutingMode } })}>
              <SelectTrigger style={{ fontSize: F.body, padding: S.inputPad }}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {ROUTING_MODES.map(m => (
                  <SelectItem key={m} value={m}>{routingModeLabel(t, m)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
            <span style={{ fontSize: F.small, color: "var(--text-tertiary)", lineHeight: 1.4 }}>{routingModeDesc(t, editMode)}</span>
          </div>
        </div>

        {/* Auto badge */}
        {editTarget!.group.auto_from_platform && (
          <div style={{ display: "flex", alignItems: "center", gap: 6, fontSize: F.hint, color: "var(--text-tertiary)" }}>
            <Badge variant="secondary" style={{ fontSize: 14, padding: "0 5px" }}>auto</Badge>
            {t("group.autoFromPlatform", "Auto-created, some fields are read-only")}
          </div>
        )}
      </div>

      {/* Platforms */}
      <div className="glass-surface" style={{ padding: S.pad, display: "flex", flexDirection: "column", gap: S.gap }}>
        <div style={{ fontSize: F.label, fontWeight: 600 }}>{t("group.platforms", "Platforms")}</div>
        <div style={{ fontSize: F.hint, color: "var(--text-tertiary)", marginTop: -8 }}>
          {t("group.platformsHint", "Select and reorder platforms for this group; order defines priority")}
        </div>
        <PlatformPicker
          platformIds={editPlatformIds}
          options={editPlatformOptions}
          onChange={ids => dispatchEdit({ type: "patch", patch: { platformIds: ids } })}
          t={t}
          labelMap={labelMap}
        />
      </div>

      {/* ── 高级 tab（2026-10-08）：顶部 sticky 分段条 ── */}
      <SectionTabs tabs={groupTabs} active={activeTab} onChange={setAdvTab} />

      {/* 模型映射 panel */}
      {/* Model Mappings */}
      {activeTab === "mappings" && (
      <div className="glass-surface" style={{ padding: S.pad, display: "flex", flexDirection: "column", gap: S.gap }}>
        <div style={{ fontSize: F.label, fontWeight: 600 }}>{t("group.modelMappings", "Model Mappings")}</div>
        <div style={{ fontSize: F.hint, color: "var(--text-tertiary)", marginTop: -8 }}>
          {t("group.mappingsHint", "Map source model names to specific models on the target platform")}
        </div>

        <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
          {editMappings.map((m, i) => {
            const targetPlat = platforms.find(p => p.id === m.target_platform_id);
            const models = targetPlat ? allConfiguredModelValues(targetPlat) : [];
            const priceMap = targetPlat ? allPrices.get(targetPlat.platform_type) : undefined;
            return (
              <div key={i} style={{
                display: "flex", gap: 8, alignItems: "center",
                padding: "8px 12px", borderRadius: "var(--radius-sm)",
                background: "var(--bg-glass)", border: "1px solid var(--border)",
              }}>
                <Input style={{ fontSize: F.hint, padding: "6px 10px", width: 140, flexShrink: 0 }}
                  placeholder={t("mapping.source", "Source model (e.g. claude-sonnet-4-6)")}
                  value={m.source_model}
                  onChange={e => {
                    const ms = [...editMappings];
                    ms[i] = { ...ms[i], source_model: e.target.value };
                    dispatchEdit({ type: "patch", patch: { mappings: ms } });
                  }} />
                <svg width="12" height="12" viewBox="0 0 12 12" fill="none" stroke="var(--text-tertiary)" strokeWidth="1.5" strokeLinecap="round">
                  <path d="M2 6h8M8 4l2 2-2 2" />
                </svg>
                {/* radix Select 禁 value="" → __none__ 哨兵映射回 0（= 未选目标平台） */}
                <Select
                  value={m.target_platform_id ? String(m.target_platform_id) : "__none__"}
                  onValueChange={(v) => {
                    const ms = [...editMappings];
                    ms[i] = { ...ms[i], target_platform_id: v === "__none__" ? 0 : Number(v), target_model: "" };
                    dispatchEdit({ type: "patch", patch: { mappings: ms } });
                  }}>
                  <SelectTrigger style={{ fontSize: F.hint, padding: "6px 10px", width: 140, flexShrink: 0 }}>
                    <SelectValue placeholder={t("mapping.targetPlatform", "Target platform")} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="__none__">{t("mapping.targetPlatform", "Target platform")}</SelectItem>
                    {platforms.filter(p => p.enabled && platformSelectable(p, installedIds)).map(p => <SelectItem key={p.id} value={String(p.id)}>{p.name}</SelectItem>)}
                  </SelectContent>
                </Select>
                {/* 透传平台不吃模型槽（模型名原样透传，共识稿 §4）→ 隐藏 target_model 输入 */}
                {targetPlat?.platform_type !== "passthrough" && (
                models.length > 0 ? (
                  <Select
                    value={m.target_model || "__none__"}
                    onValueChange={(v) => {
                      const ms = [...editMappings];
                      ms[i] = { ...ms[i], target_model: v === "__none__" ? "" : v };
                      dispatchEdit({ type: "patch", patch: { mappings: ms } });
                    }}>
                    <SelectTrigger data-testid="mapping-target-model-select" style={{ fontSize: F.hint, padding: "6px 10px", flex: 1 }}>
                      <SelectValue placeholder={t("mapping.target", "Target model (e.g. glm-4-plus)")}>
                        {m.target_model ? (
                          <span style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                            <span style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{m.target_model}</span>
                            <ModelPriceTag info={priceMap?.get(m.target_model)} compact />
                          </span>
                        ) : undefined}
                      </SelectValue>
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="__none__">{t("mapping.target", "Target model (e.g. glm-4-plus)")}</SelectItem>
                      {models.map(m2 => (
                        <SelectItem key={m2} value={m2}>
                          <span style={{ flex: 1, overflow: "hidden", textOverflow: "ellipsis" }}>{m2}</span>
                          <ModelPriceTag info={priceMap?.get(m2)} />
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                ) : (
                  <Input style={{ fontSize: F.hint, padding: "6px 10px", flex: 1 }}
                    placeholder={t("mapping.target", "Target model (e.g. glm-4-plus)")}
                    value={m.target_model}
                    onChange={e => {
                      const ms = [...editMappings];
                      ms[i] = { ...ms[i], target_model: e.target.value };
                      dispatchEdit({ type: "patch", patch: { mappings: ms } });
                    }} />
                )
                )}
                <Button type="button" variant="ghost" size="icon" style={{ height: "auto", color: "var(--text-tertiary)", padding: 4, minWidth: "auto" }} onClick={() => dispatchEdit({ type: "patch", patch: { mappings: editMappings.filter((_, j) => j !== i) } })}>
                  <IconClose size={12} />
                </Button>
              </div>
            );
          })}

          <Button type="button" variant="ghost" style={{ fontSize: F.hint, padding: "6px 12px", height: "auto", alignSelf: "flex-start" }}
            onClick={() => dispatchEdit({ type: "patch", patch: { mappings: [...editMappings, { source_model: "", target_platform_id: 0, target_model: "", request_timeout_secs: 0, connect_timeout_secs: 0 }] } })}>
            + {t("mapping.add", "Add Model Mapping")}
          </Button>
        </div>
      </div>

      )}

      {/* 连接 panel：pi 线路协议 + 超时 + 最大重试（2026-10-08 改版收进 tab） */}
      {activeTab === "connection" && (
      <div className="glass-surface" style={{ padding: S.pad, display: "flex", flexDirection: "column", gap: S.gap }}>
        <div style={{ fontSize: F.label, fontWeight: 600 }}>{t("group.tabConnection", "Connection")}</div>
        {/* pi 线路协议：写 group.extra 即时生效（不参与 onSave 的字段集） */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "start", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)", paddingTop: 6 }}>{t("group.piApiLabel", "pi wire protocol")}</span>
          <div style={{ display: "flex", flexDirection: "column", gap: 4, minWidth: 0 }}>
            <Select value={piApi} onValueChange={v => { setPiApi(v as PiApi); setGroupPiApi(editTarget!.group.id, v as PiApi); }}>
              <SelectTrigger style={{ fontSize: F.body, padding: S.inputPad }}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PI_APIS.map(a => <SelectItem key={a} value={a}>{piApiLabel(t, a)}</SelectItem>)}
              </SelectContent>
            </Select>
            <span style={{ fontSize: F.small, color: "var(--text-tertiary)", lineHeight: 1.4 }}>{t("group.piApiHint", "Picks which API pi uses to call this group. aidog derives the URL for you.")}</span>
          </div>
        </div>

        {/* Timeout */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "center", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>{t("group.timeout", "Timeout")}</span>
          <div style={{ display: "flex", gap: 10, alignItems: "center" }}>
            <Input type="number" min={0} placeholder={t("group.reqTimeout", "Request(s)")}
              value={editReqTimeout || ""} onChange={e => dispatchEdit({ type: "patch", patch: { reqTimeout: Math.max(0, Number(e.target.value)) } })}
              style={{ width: 80, fontSize: F.body, padding: S.inputPad }} />
            <Input type="number" min={0} placeholder={t("group.connTimeout", "Connect(s)")}
              value={editConnTimeout || ""} onChange={e => dispatchEdit({ type: "patch", patch: { connTimeout: Math.max(0, Number(e.target.value)) } })}
              style={{ width: 80, fontSize: F.body, padding: S.inputPad }} />
            <span style={{ fontSize: F.small, color: "var(--text-tertiary)" }}>{t("group.timeoutDefault", "0 = system default (seconds)")}</span>
          </div>
        </div>

        {/* 最大尝试次数（一次请求的上游调用总数，换平台与同平台换模型都计；1–10） */}
        <div style={{ display: "grid", gridTemplateColumns: "auto 1fr", alignItems: "center", gap: 12 }}>
          <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>{t("group.maxRetries", "Max attempts")}</span>
          <div style={{ display: "flex", gap: 10, alignItems: "center" }}>
            <Input type="number" min={1} max={10} data-testid="group-max-attempts"
              value={editMaxRetries}
              onChange={e => dispatchEdit({ type: "patch", patch: { maxRetries: Math.min(10, Math.max(1, Math.round(Number(e.target.value)))) } })}
              style={{ width: 80, fontSize: F.body, padding: S.inputPad }} />
            <span style={{ fontSize: F.small, color: "var(--text-tertiary)" }}>{t("group.maxRetriesHint", "Total upstream calls per request (platform and model switches both count), 1–10")}</span>
          </div>
        </div>

      </div>
      )}

      {/* 环境变量 panel */}
      {/* Environment Variables（分组维度；sync 注入 Claude settings.env + Codex 复制命令前置 export） */}
    </div>
  );
}
