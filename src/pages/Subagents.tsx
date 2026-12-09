// ─── 扩展 → 子代理 ──────────────────────────────────────
// Claude Code（$CLAUDE_CONFIG_DIR/agents/<name>.md）与 Codex（$CODEX_HOME/agents/<name>.toml）
// 的子代理。每个 agent 一个开关；后端只撤回 aidog 写出且未被修改的文件，
// 用户改过标「已被修改」，同名外来文件标「同名文件已存在」（不覆盖）。
// 版面（J3 扩展与工作台稿）：左列表 + 右侧内嵌编辑区；导入 / 删除确认仍是居中弹窗。
import { useCallback, useEffect, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  subagentsApi,
  type Subagent,
  type SubagentAgent,
  type SubagentCapability,
  type SubagentImportCandidate,
  type SubagentImportReport,
  type SubagentView,
} from "../services/api/subagents";
import { skillsApi } from "../services/api/skills";
import { mcpApi } from "../services/api/mcp";
import { Button } from "../components/ui/button";
import { Input } from "../components/ui/input";
import { Checkbox } from "../components/ui/checkbox";
import { PluginOriginBadge } from "../components/PluginOrigin";
import { InsightPage, PageHead, Tag } from "../components/stats/insight";
import { Download, Plus } from "lucide-react";
import { AgentChip, HBtn } from "./Mcp/wb";
import { Popover, PopoverContent, PopoverTrigger } from "../components/ui/popover";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "../components/ui/dialog";

const AGENTS: SubagentAgent[] = ["claude-code", "codex"];
const AGENT_LABEL: Record<SubagentAgent, string> = {
  "claude-code": "mcp.agent.claude-code",
  codex: "mcp.agent.codex",
};
const AGENT_CODE: Record<SubagentAgent, string> = { "claude-code": "CC", codex: "CX" };
const AGENT_DIR: Record<SubagentAgent, string> = { "claude-code": "~/.claude/agents", codex: "~/.codex/agents" };
const STATUS_LABEL: Partial<Record<string, string>> = {
  modified: "subagents.status.modified",
  conflict: "subagents.status.conflict",
};
const EMPTY: Subagent = { name: "", description: "", prompt: "", agents: [] };

export function Subagents() {
  const { t } = useTranslation();
  const [list, setList] = useState<SubagentView[]>([]);
  const [error, setError] = useState("");
  const [editing, setEditing] = useState<{ old: string | null; draft: Subagent } | null>(null);
  const [deleting, setDeleting] = useState<string | null>(null);
  const [importOpen, setImportOpen] = useState(false);
  const [source, setSource] = useState("");
  const [importAgents, setImportAgents] = useState<SubagentAgent[]>([]);
  const [cands, setCands] = useState<SubagentImportCandidate[] | null>(null);
  const [checked, setChecked] = useState<string[]>([]);
  const [report, setReport] = useState<SubagentImportReport | null>(null);
  const [busy, setBusy] = useState(false);
  const [skillOptions, setSkillOptions] = useState<string[]>([]);
  const [mcpOptions, setMcpOptions] = useState<string[]>([]);

  /** 返回是否成功；失败信息显示在页面。 */
  const run = useCallback(async (fn: () => Promise<void>) => {
    setError("");
    setBusy(true);
    try {
      await fn();
      return true;
    } catch (e) {
      setError(String(e));
      return false;
    } finally {
      setBusy(false);
    }
  }, []);
  const autoPicked = useRef(false);
  useEffect(() => {
    void run(async () => setList(await subagentsApi.list()));
  }, [run]);
  // 设计稿默认选中第一项（仅首次加载一次，之后由用户操作决定）
  useEffect(() => {
    if (autoPicked.current || list.length === 0) return;
    autoPicked.current = true;
    setEditing({ old: list[0].name, draft: { ...list[0] } });
  }, [list]);
  useEffect(() => {
    void skillsApi.listInstalled({ kind: "global" }).then((c) => setSkillOptions((c.items ?? []).map((s) => s.name)), (e) => setError(String(e)));
    void mcpApi.list().then((rows) => setMcpOptions(rows.map((r) => r.name)), (e) => setError(String(e)));
  }, []);

  const save = (old: string | null, s: Subagent) =>
    run(async () => {
      try {
        setList(await subagentsApi.save(old, s));
      } catch (e) {
        // 写出部分失败时条目已落库，刷新拿真实状态
        await subagentsApi.list().then(setList, () => {});
        throw e;
      }
    });

  const toggle = (s: SubagentView, agent: SubagentAgent, on: boolean) => {
    const agents = on ? [...s.agents.filter((a) => a !== agent), agent] : s.agents.filter((a) => a !== agent);
    void save(s.name, { ...s, agents });
  };

  const draft = editing?.draft;
  const setDraft = (patch: Partial<Subagent>) => editing && setEditing({ ...editing, draft: { ...editing.draft, ...patch } });
  const capLabel: Partial<Record<SubagentCapability, string>> = {
    skills: t("subagents.cap.skills"),
    mcpServers: t("subagents.cap.mcp"),
    model: t("subagents.cap.model"),
  };
  /** 绑定项 chips：已绑定带 ×，未绑定（来自选项）显示 + 名称；testid 沿用 subagent-<kind>-opt-<name>。 */
  /** 绑定项：只显示已绑定芯片（带 ×）+「+ 选择…」弹出层列出未绑定候选；testid 沿用 subagent-<kind>-opt-<name>，选择器按钮 subagent-<kind>-pick。 */
  const bindChips = (kind: "skill" | "mcp", options: string[], bound: string[], set: (next: string[]) => void) => {
    const free = options.filter((n) => !bound.includes(n));
    const mono = { fontFamily: "var(--font-mono)", fontWeight: 500 } as const;
    return (
      <span className="wb-ag" style={{ flexWrap: "wrap" }}>
        {bound.map((n) => {
          const id = `subagent-${kind}-opt-${n}`;
          return (
            <button key={n} type="button" id={id} data-testid={id} aria-pressed className="wb-chip sq on" style={mono} onClick={() => set(bound.filter((x) => x !== n))}>{`${n} ×`}</button>
          );
        })}
        <Popover>
          <PopoverTrigger asChild>
            <button type="button" className="wb-chip sq off" data-testid={`subagent-${kind}-pick`}>
              + {kind === "skill" ? t("subagents.pickSkill", "Pick skill") : t("subagents.pickServer", "Pick server")}
            </button>
          </PopoverTrigger>
          <PopoverContent align="start" className="w-64 max-h-64 overflow-y-auto p-2" data-testid={`subagent-${kind}-pop`}>
            {free.length === 0 ? (
              <div className="px-2 py-1.5 text-sm text-muted-foreground">{t("subagents.pickEmpty", "Nothing left to pick")}</div>
            ) : free.map((n) => {
              const id = `subagent-${kind}-opt-${n}`;
              return (
                <button key={n} type="button" id={id} data-testid={id} aria-pressed={false} className="wb-pick" style={mono} onClick={() => set([...bound, n])}>{n}</button>
              );
            })}
          </PopoverContent>
        </Popover>
      </span>
    );
  };

  return (
    <InsightPage testId="subagents-page" flat>
      <PageHead title={t("subagents.title")} sub={t("subagents.pageDesc", "Maintain subagents for Claude Code and Codex and write them to each agents directory by toggle; files AiDog wrote and that are unmodified are removed together on delete.")}>
        <HBtn icon={Download} data-testid="subagent-import" onClick={() => { setReport(null); setCands(null); setChecked([]); setImportOpen(true); }}>
          {t("subagents.import")}
        </HBtn>
        <HBtn icon={Plus} primary data-testid="subagent-add" onClick={() => setEditing({ old: null, draft: { ...EMPTY } })}>
          {t("subagents.add")}
        </HBtn>
      </PageHead>
      {error && <div className="wb-msg err" data-testid="subagent-error">{error}</div>}

      <div className="wb-split">
        <div className="l" style={{ paddingInlineEnd: 20 }}>
          <div style={{ display: "flex", justifyContent: "space-between", fontSize: 14, color: "var(--muted-foreground)", marginBottom: 6 }}>
            <span>{t("subagents.listTitle", "Subagents ({{count}})", { count: list.length })}</span>
            <span>{t("subagents.agents")}</span>
          </div>
          {list.length === 0 && <div className="ins-empty">{t("subagents.empty")}</div>}
          {list.map((s) => {
            const selected = editing?.old === s.name;
            return (
              <div
                key={s.name}
                data-testid={`subagent-row-${s.name}`}
                role="button"
                tabIndex={0}
                onClick={() => setEditing({ old: s.name, draft: { ...s } })}
                onKeyDown={(e) => { if (e.key === "Enter" && e.target === e.currentTarget) setEditing({ old: s.name, draft: { ...s } }); }}
                style={{ display: "flex", alignItems: "flex-start", gap: 12, padding: "10px 12px", borderRadius: 12, cursor: "pointer", background: selected ? "var(--accent-subtle)" : undefined, borderBottom: selected ? undefined : "1px solid var(--border)" }}
              >
                <div style={{ minWidth: 0, flex: 1 }}>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <span className="wb-mono" style={{ fontWeight: 600, color: selected ? "var(--accent)" : undefined }}>{s.name}</span>
                    <PluginOriginBadge plugin={s.bundle} testId={`subagent-plugin-${s.name}`} />
                  </div>
                  <div style={{ fontSize: 14, color: "var(--muted-foreground)", overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>{s.description}</div>
                  <div style={{ display: "flex", flexWrap: "wrap", alignItems: "center", gap: 6, marginTop: 5 }}>
                    {AGENTS.map((a) => {
                      const caps: SubagentCapability[] = s.capabilities?.[a] ?? [];
                      return (["skills", "mcpServers", "model"] as SubagentCapability[]).map((c) => {
                        const supported = caps.includes(c);
                        const n = !supported ? 0 : c === "skills" ? s.skills?.length ?? 0 : c === "mcpServers" ? s.mcp_servers?.length ?? 0 : s.codex_model ? 1 : 0;
                        const bound = n > 0;
                        // 未绑定的能力徽标只保留 DOM（测试与读屏用），不占版面
                        return (
                          <span key={`${a}-${c}`} hidden={!bound}>
                            <Tag
                              tone={undefined}
                              testId={bound ? `subagent-binding-${s.name}-${a}-${c}` : `subagent-cap-${s.name}-${a}-${c}`}
                              title={bound ? `${AGENT_CODE[a]} ${capLabel[c]}: ${n}` : AGENT_CODE[a]}
                            >{bound ? (c === "model" ? s.codex_model : `${capLabel[c]} ${n}`) : capLabel[c]}</Tag>
                          </span>
                        );
                      });
                    })}
                    {AGENTS.map((a) => {
                      const label = STATUS_LABEL[s.status?.[a]];
                      return label ? <Tag key={a} tone="wr" testId={`subagent-status-${s.name}-${a}`}>{t(label)}</Tag> : null;
                    })}
                    {s.from && <span style={{ fontSize: 14, color: "var(--muted-foreground)" }}>{t("subagents.from", { from: s.from })}</span>}
                  </div>
                </div>
                <div style={{ display: "flex", flexDirection: "row", gap: 6, alignItems: "center", flex: "none" }} onClick={(e) => e.stopPropagation()}>
                  {AGENTS.map((a) => {
                    return (
                      <span key={a} className="wb-ag">
                        <AgentChip
                          code={AGENT_CODE[a]}
                          on={s.agents.includes(a)}
                          disabled={busy}
                          title={`${s.name} ${t(AGENT_LABEL[a])}`}
                          testId={`subagent-toggle-${s.name}-${a}`}
                          onClick={() => toggle(s, a, !s.agents.includes(a))}
                        />
                      </span>
                    );
                  })}
                </div>
              </div>
            );
          })}
        </div>
        <div className="vl" />
        <div className="r" data-testid="subagent-editor">
          {!editing || !draft ? (
            <div className="ins-empty">{t("subagents.pickHint", "Select a subagent on the left, or create a new one.")}</div>
          ) : (
            <div>
              <div style={{ display: "flex", alignItems: "baseline", gap: 10, marginBottom: 12 }}>
                <h3 style={{ margin: 0, fontSize: 16, fontWeight: 600 }}>{t("subagents.editTitle", "Edit")}{editing.old ? <> · <span className="wb-mono">{editing.old}</span></> : null}</h3>
                <span style={{ flex: 1 }} />
                {editing.old && <button type="button" className="wb-lnk dg" data-testid="subagent-delete" onClick={() => setDeleting(editing.old)}>{t("subagents.delete")}</button>}
              </div>
              <label className="wb-fld">
                <small>{t("subagents.name")}<em>{t("subagents.nameHint")}</em></small>
                <input className="ins-in wb-mono" style={{ width: "100%" }} data-testid="subagent-edit-name" value={draft.name} placeholder={t("subagents.nameHint")} onChange={(e) => setDraft({ name: e.target.value })} />
              </label>
              <label className="wb-fld">
                <small>{t("subagents.description")}</small>
                <input className="ins-in" style={{ width: "100%" }} data-testid="subagent-edit-description" value={draft.description} onChange={(e) => setDraft({ description: e.target.value })} />
              </label>
              <label className="wb-fld">
                <small>{t("subagents.prompt")}</small>
                <textarea className="wb-ta" rows={5} data-testid="subagent-edit-prompt" value={draft.prompt} onChange={(e) => setDraft({ prompt: e.target.value })} />
              </label>
              <div className="wb-fld" data-testid="subagent-edit-skills" role="group" aria-label={t("subagents.skills")}>
                <small>{t("subagents.skills")}</small>
                {bindChips("skill", skillOptions, draft.skills ?? [], (next) => setDraft({ skills: next }))}
              </div>
              <div className="wb-fld" data-testid="subagent-edit-mcp" role="group" aria-label={t("subagents.mcpServers")}>
                <small>{t("subagents.mcpServers")}</small>
                {bindChips("mcp", mcpOptions, draft.mcp_servers ?? [], (next) => setDraft({ mcp_servers: next }))}
              </div>
              <label className="wb-fld">
                <small>{t("subagents.codexModel")}</small>
                <input className="ins-in wb-mono" style={{ width: "100%" }} data-testid="subagent-edit-codex-model" value={draft.codex_model ?? ""} onChange={(e) => setDraft({ codex_model: e.target.value })} />
              </label>
              <div className="wb-fld">
                <small>{t("subagents.agents")}</small>
                <span className="wb-ag" style={{ flexWrap: "wrap" }}>
                  {AGENTS.map((a) => {
                    const on = draft.agents.includes(a);
                    return (
                      <button key={a} type="button" className={`wb-chip sq ${on ? "on" : "off"}`} aria-pressed={on} data-testid={`subagent-edit-agent-${a}`} onClick={() => setDraft({ agents: on ? draft.agents.filter((x) => x !== a) : [...draft.agents, a] })}>
                        <i />{t(AGENT_LABEL[a])} · {AGENT_DIR[a]}
                      </button>
                    );
                  })}
                </span>
              </div>
              <div style={{ display: "flex", gap: 8, marginTop: 14 }}>
                <button
                  type="button"
                  className="ins-btn"
                  data-testid="subagent-edit-save"
                  disabled={busy}
                  onClick={() => {
                    const { old, draft: d } = editing;
                    void save(old, d).then((ok) => ok && setEditing(null));
                  }}
                >{t("subagents.save")}</button>
                <button
                  type="button"
                  className="ins-btn g"
                  data-testid="subagent-edit-cancel"
                  onClick={() => {
                    if (editing.old) {
                      const orig = list.find((x) => x.name === editing.old);
                      if (orig) setEditing({ old: editing.old, draft: { ...orig } });
                    } else setEditing(null);
                  }}
                >{editing.old ? t("subagents.revert", "Revert") : t("subagents.cancel")}</button>
              </div>
            </div>
          )}
        </div>
      </div>

      <Dialog open={deleting !== null} onOpenChange={(o) => !o && setDeleting(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("subagents.delete")}</DialogTitle>
          </DialogHeader>
          <p className="text-sm">{t("subagents.deleteConfirm", { name: deleting ?? "" })}</p>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleting(null)}>{t("subagents.cancel")}</Button>
            <Button
              variant="destructive"
              data-testid="subagent-delete-confirm"
              onClick={() => {
                const name = deleting;
                setDeleting(null);
                if (!name) return;
                void run(async () => {
                  const kept = await subagentsApi.delete(name);
                  setList(await subagentsApi.list());
                  setEditing((cur) => (cur?.old === name ? null : cur));
                  if (kept.length) setError(t("subagents.keptFiles", { paths: kept.join(", ") }));
                });
              }}
            >
              {t("subagents.delete")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={importOpen} onOpenChange={setImportOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("subagents.importTitle")}</DialogTitle>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <div className="flex gap-2">
              <Input
                data-testid="subagent-import-source"
                value={source}
                placeholder={t("subagents.importSource")}
                onChange={(e) => setSource(e.target.value)}
              />
              <Button
                variant="outline"
                data-testid="subagent-import-scan"
                disabled={busy || !source.trim()}
                onClick={() =>
                  void run(async () => {
                    const c = await subagentsApi.preview(source.trim());
                    setCands(c);
                    setChecked(c.map((x) => x.rel));
                  })
                }
              >
                {t("subagents.importScan")}
              </Button>
            </div>
            {cands !== null &&
              (cands.length === 0 ? (
                <p className="text-sm text-muted-foreground">{t("subagents.importEmpty")}</p>
              ) : (
                <div className="flex max-h-48 flex-col gap-1 overflow-y-auto">
                  {cands.map((c) => (
                    <label key={c.rel} className="flex items-center gap-2 text-sm">
                      <Checkbox
                        data-testid={`subagent-import-cand-${c.rel}`}
                        checked={checked.includes(c.rel)}
                        onCheckedChange={(on) =>
                          setChecked(on ? [...checked, c.rel] : checked.filter((x) => x !== c.rel))
                        }
                      />
                      <span className="font-mono text-sm">{c.rel}</span>
                      <span className="truncate text-muted-foreground">{c.description}</span>
                    </label>
                  ))}
                </div>
              ))}
            <div className="flex items-center gap-4 text-sm">
              {t("subagents.agents")}
              {AGENTS.map((a) => (
                <label key={a} className="flex items-center gap-2">
                  <Checkbox
                    data-testid={`subagent-import-agent-${a}`}
                    checked={importAgents.includes(a)}
                    onCheckedChange={(on) =>
                      setImportAgents(on ? [...importAgents, a] : importAgents.filter((x) => x !== a))
                    }
                  />
                  {t(AGENT_LABEL[a])}
                </label>
              ))}
            </div>
            {report && (
              <p className="text-sm" data-testid="subagent-import-result">
                {t("subagents.importResult", {
                  added: report.added.length,
                  updated: report.updated.length,
                  have: report.have.length,
                  edited: report.edited.length,
                  conflicts: report.conflicts.length,
                })}
              </p>
            )}
            {error && <p className="text-sm text-destructive">{error}</p>}
          </div>
          <DialogFooter>
            <Button
              data-testid="subagent-import-run"
              disabled={busy || !source.trim()}
              onClick={() =>
                void run(async () => {
                  setReport(await subagentsApi.import(source.trim(), importAgents, cands === null ? undefined : checked));
                  setList(await subagentsApi.list());
                })
              }
            >
              {t("subagents.importRun")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </InsightPage>
  );
}
export default Subagents;
