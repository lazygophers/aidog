// 平台编辑页「所属分组」：勾选加入 + 已加入分组的组内顺序（上移 / 下移）与档位 L（1-10）步进器。
// 加入 / 移出沿用保存时的 join_group_ids；已有成员关系的顺序与 L 立即写回：
// group_platform_reorder（priority = 位置 + 1，仅用于显示排序，不参与调度）与 group_platform_set_level_priority。
// 新勾选的分组保存后默认 L=5、排在组末（后端 sync_platform_manual_groups 追加到末位），此处只预览。
import { useEffect, useState } from "react";
import type { TFunction } from "i18next";
import { groupDetailApi, type GroupDetail, type Platform } from "../../services/api";
import { routingModeLabel } from "../../domains/groups/routing";
import { Checkbox } from "@/components/ui/checkbox";
import { LevelPriorityInput } from "./LevelPriorityInput";
import { groupColor } from "./groupColor";

const NEW_LEVEL = 5;

function Step({ label, short, value, min, max, onChange, testId }: {
  label: string; short: string; value: number; min: number; max: number; onChange: (v: number) => void; testId: string;
}) {
  return (
    <span className="pe-step" role="group" aria-label={label}>
      <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>{short}</span>
      <button type="button" data-testid={`${testId}-dec`} aria-label={`${label} -`} disabled={value <= min} onClick={() => onChange(value - 1)}>{"\u2212"}</button>
      <LevelPriorityInput testId={testId} value={value} min={min} max={max} onChange={onChange} />
      <button type="button" data-testid={`${testId}-inc`} aria-label={`${label} +`} disabled={value >= max} onClick={() => onChange(value + 1)}>+</button>
    </span>
  );
}

export function GroupOrderList({ editing, groupDetails, joinGroupIds, onToggle, t }: {
  editing: Platform | null;
  groupDetails: GroupDetail[];
  joinGroupIds: number[];
  onToggle: (groupId: number, checked: boolean) => void;
  t: TFunction;
}) {
  const [local, setLocal] = useState<GroupDetail[]>(groupDetails);
  const [err, setErr] = useState("");
  useEffect(() => { setLocal(groupDetails); }, [groupDetails]);
  const reload = () => { groupDetailApi.list().then(setLocal).catch(() => {}); };
  const fail = (e: unknown) => {
    setErr(t("platform.groupOrder.saveFailed", "Failed to save order: {{err}}", { err: String(e) }));
    reload();
  };
  const pid = editing?.id;

  const setPosition = (gid: number, to: number) => {
    const d = local.find((x) => x.group.id === gid);
    if (!d || pid == null) return;
    const ids = d.platforms.map((gp) => gp.platform.id);
    const from = ids.indexOf(pid);
    const target = Math.min(ids.length, Math.max(1, to)) - 1;
    if (from < 0 || from === target) return;
    const reordered = ids.filter((id) => id !== pid);
    reordered.splice(target, 0, pid);
    setErr("");
    setLocal((prev) => prev.map((x) => x.group.id !== gid ? x : {
      ...x, platforms: reordered.map((id, i) => ({ ...x.platforms.find((g) => g.platform.id === id)!, priority: i + 1 })),
    }));
    groupDetailApi.reorderPlatforms(gid, reordered).catch(fail);
  };
  const setLevel = (gid: number, level: number) => {
    if (pid == null) return;
    setErr("");
    setLocal((prev) => prev.map((x) => x.group.id !== gid ? x : {
      ...x, platforms: x.platforms.map((g) => g.platform.id === pid ? { ...g, level_priority: level } : g),
    }));
    groupDetailApi.setPlatformLevelPriority(gid, pid, level).catch(fail);
  };

  const rows = local
    // 编辑态隐藏该平台自己的 auto 分组（由上方 toggle 管理）。
    .filter((gd) => !editing || gd.group.auto_from_platform !== String(editing.id));
  return (
    <div className="pe-gtable" data-testid="group-order-list">
      <div className="pe-grow pe-ghead">
        <span />
        <span>{t("platform.groupOrder.colGroup", "Group")}</span>
        <span>{t("platform.groupOrder.colMode", "Routing")}</span>
        <span>{t("platform.groupOrder.colOrder", "Order in group (up / down)")}</span>
        <span>{t("platform.groupOrder.colLp", "Priority: tier L")}</span>
      </div>
      {rows.map((gd) => {
        const gid = gd.group.id;
        const checked = joinGroupIds.includes(gid);
        const idx = pid == null ? -1 : gd.platforms.findIndex((gp) => gp.platform.id === pid);
        const member = idx >= 0 ? gd.platforms[idx] : null;
        const total = gd.platforms.length;
        return (
          <div className="pe-grow" key={gid} data-testid={`group-row-${gid}`}>
            <Checkbox checked={checked} aria-label={gd.group.name} data-testid={`group-join-${gid}`}
              onCheckedChange={(v) => onToggle(gid, v === true)} />
            <span style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }} title={gd.group.name}>
              <span aria-hidden="true" style={{ width: 4, height: 18, borderRadius: 2, background: groupColor(gid), flexShrink: 0 }} />
              <span style={{ fontSize: 14, fontWeight: 650, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{gd.group.name}</span>
            </span>
            <span><span style={{ display: "inline-block", fontSize: 14, fontWeight: 600, padding: "0 10px", borderRadius: 99, whiteSpace: "nowrap", color: "var(--primary)", background: "color-mix(in srgb, var(--primary) 10%, transparent)" }}>{routingModeLabel(t, gd.group.routing_mode)}</span></span>
            {checked && member ? (
              <>
                <span style={{ display: "inline-flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                  <span className="pe-step">
                    <button type="button" data-testid={`group-up-${gid}`} aria-label={t("platform.groupOrder.moveUp", "Move up")} disabled={idx <= 0} onClick={() => setPosition(gid, idx)}>
                      <svg width="12" height="12" viewBox="0 0 12 12" fill="none"><path d="M2.5 7.5L6 4l3.5 3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
                    </button>
                    <button type="button" data-testid={`group-down-${gid}`} aria-label={t("platform.groupOrder.moveDown", "Move down")} disabled={idx >= total - 1} onClick={() => setPosition(gid, idx + 2)}>
                      <svg width="12" height="12" viewBox="0 0 12 12" fill="none"><path d="M2.5 4.5L6 8l3.5-3.5" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" /></svg>
                    </button>
                  </span>
                  <span data-testid={`group-pos-${gid}`} className="num" style={{ fontSize: 14, fontVariantNumeric: "tabular-nums", whiteSpace: "nowrap" }}>
                    <b style={{ fontWeight: 650 }}>{t("platform.groupOrder.pos", "#{{n}}", { n: idx + 1 })}</b>
                    <span style={{ color: "var(--text-tertiary)" }}> / {t("platform.groupOrder.total", "of {{n}}", { n: total })}</span>
                  </span>
                </span>
                <span style={{ display: "inline-flex", gap: 12, flexWrap: "wrap" }}>
                  <Step label={t("group.lp.level", "Tier L (1-10)")} short="L" value={member.level_priority} min={1} max={10} onChange={(v) => setLevel(gid, v)} testId={`group-level-${gid}`} />
                </span>
              </>
            ) : checked ? (
              <span data-testid={`group-pending-${gid}`} style={{ gridColumn: "4 / -1", fontSize: 14, color: "var(--text-secondary)" }}>
                {t("platform.groupOrder.pending", "On save: L{{l}} (last in the group)", { l: NEW_LEVEL })}
              </span>
            ) : null}
          </div>
        );
      })}
      {err && <div role="alert" style={{ fontSize: 14, color: "var(--destructive)", paddingTop: 8 }}>{err}</div>}
      <div style={{ fontSize: 14, color: "var(--text-tertiary)", lineHeight: 1.5, paddingTop: 12 }}>
        {t("platform.groupOrder.hint", "Order: tier L descending (1-10, 10 highest); within a tier, expiring sooner first, then more quota left. Moving up or down matches dragging on the Groups & platforms page and only changes the displayed order; changes to joined groups apply immediately, joining or leaving applies on save.")}
      </div>
    </div>
  );
}
