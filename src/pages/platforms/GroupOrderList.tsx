// 平台编辑页「所属分组」：勾选加入 + 已加入分组的组内顺序（上移 / 下移）与档位 L（1-10）/ 组内优先 P（1-N）步进器。
// 加入 / 移出沿用保存时的 join_group_ids；已有成员关系的顺序与 L / P 立即写回：
// group_platform_reorder（priority = 位置 + 1，与拖拽、批次 04 的 L·P 芯片一致）与 group_platform_set_level_priority。
// 新勾选的分组保存后默认 L=5、P=组内最大 + 1（后端 sync_platform_manual_groups 追加到末位），此处只预览。
import { useEffect, useState } from "react";
import type { TFunction } from "i18next";
import { groupDetailApi, type GroupDetail, type Platform } from "../../services/api";
import { routingModeLabel } from "../../domains/groups/routing";
import { Checkbox } from "@/components/ui/checkbox";
import { LevelPriorityInput } from "./LevelPriorityInput";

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
        <span>{t("platform.groupOrder.colLp", "Priority: tier L / in-group P")}</span>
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
            <span style={{ fontSize: 14, fontWeight: 600, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }} title={gd.group.name}>{gd.group.name}</span>
            <span style={{ fontSize: 14, color: "var(--text-secondary)" }}>{routingModeLabel(t, gd.group.routing_mode)}</span>
            {checked && member ? (
              <>
                <span style={{ display: "inline-flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
                  <span className="pe-step">
                    <button type="button" data-testid={`group-up-${gid}`} aria-label={t("platform.groupOrder.moveUp", "Move up")} disabled={idx <= 0} onClick={() => setPosition(gid, idx)}>{"\u25B2"}</button>
                    <button type="button" data-testid={`group-down-${gid}`} aria-label={t("platform.groupOrder.moveDown", "Move down")} disabled={idx >= total - 1} onClick={() => setPosition(gid, idx + 2)}>{"\u25BC"}</button>
                  </span>
                  <span style={{ fontSize: 14, fontVariantNumeric: "tabular-nums" }}>{t("platform.groupOrder.position", "#{{n}} of {{total}}", { n: idx + 1, total })}</span>
                </span>
                <span style={{ display: "inline-flex", gap: 12, flexWrap: "wrap" }}>
                  <Step label={t("group.lp.level", "Tier L (1-10)")} short="L" value={member.level_priority} min={1} max={10} onChange={(v) => setLevel(gid, v)} testId={`group-level-${gid}`} />
                  <Step label={t("group.lp.order", "In-group order P")} short="P" value={idx + 1} min={1} max={Math.max(1, total)} onChange={(v) => setPosition(gid, v)} testId={`group-pos-${gid}`} />
                </span>
              </>
            ) : checked ? (
              <span data-testid={`group-pending-${gid}`} style={{ gridColumn: "4 / -1", fontSize: 14, color: "var(--text-secondary)" }}>
                {t("platform.groupOrder.pending", "On save: L{{l}} · P{{p}} (last in the group)", { l: NEW_LEVEL, p: total + 1 })}
              </span>
            ) : (
              <span style={{ gridColumn: "4 / -1", fontSize: 14, color: "var(--text-tertiary)" }}>{t("platform.groupOrder.notJoined", "Not joined")}</span>
            )}
          </div>
        );
      })}
      {err && <div role="alert" style={{ fontSize: 14, color: "var(--destructive)", paddingTop: 8 }}>{err}</div>}
      <div style={{ fontSize: 14, color: "var(--text-tertiary)", lineHeight: 1.5, paddingTop: 12 }}>
        {t("platform.groupOrder.hint", "Order: tier L descending (1-10, 10 highest), then in-group P ascending. Moving up or down matches dragging on the Groups & platforms page; changes to joined groups apply immediately, joining or leaving applies on save.")}
      </div>
    </div>
  );
}
