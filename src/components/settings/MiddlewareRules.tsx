// ─── Middleware Rule Engine UI（统一引擎，ADR 0003）──────────────
// 一条规则 = 条件树 + 动作链 + Applies To。本文件为票 02 级 UI：
// 列表（内置徽标 / Failed 徽标 / 启停 / 删除）+ JSON 级编辑表单。
// 票 04/05（递归树卡片编辑器 + DSL 源码模式）在此文件上迭代。

import { useState, useEffect, useCallback, useRef, useLayoutEffect } from "react";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import {
  middlewareApi,
  onRegistryUpdated,
  type MiddlewareRule,
  type MiddlewareSettings,
  type CreateMiddlewareRule,
  type ConditionNode,
  type ActionStep,
  type AppliesTo,
  type ActionKind,
  type MiddlewareBudgetStatus,
  type MiddlewareStats,
} from "../../services/api";
import { MiddlewareRedactionRecords } from "./MiddlewareRedactionRecords";
import { formatInteger, formatMoney } from "../../utils/formatters";
import { InsightPage, PageHead, Readouts, SectionHead, Tag } from "../stats/insight";
import { Plus, SlidersHorizontal } from "lucide-react";
import { HBtn, MoreMenu } from "../../pages/Mcp/wb";
import { MiddlewareTryPanel } from "./MiddlewareTryPanel";
import "../../pages/Mcp/wb.css";
import "./middleware.css";
import { F } from "./editors";
import { IconClose } from "../icons";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { treeToDsl, parseDsl } from "../../utils/mwDsl";
import { platformApi } from "../../services/api/platforms";
import { groupApi } from "../../services/api/groups";
import { useDisplayCurrency } from "../../utils/displayCurrency";

/**
 * 自由文本输入框：单行起步，内容变长自动增高换行显示全文。
 * 中间件的 pattern / replacement / value 等常写很长（正则、整段提示词），
 * 用单行 <input> 会把超出宽度的部分滚出视野，只能靠光标摸——故一律换成
 * 自动增高的 textarea，写多少看多少。回车不换行（提交语义留给表单）。
 */
function AutoTextarea({
  value,
  onChange,
  placeholder,
  title,
  mono,
  style,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
  title?: string;
  mono?: boolean;
  style?: React.CSSProperties;
}) {
  const ref = useRef<HTMLTextAreaElement>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    // 支持 field-sizing 的引擎由 CSS 自动撑高；Safari < 26.2 / 旧 WebKitGTK 走下面的 JS 回退
    if (!el || CSS.supports?.("field-sizing", "content")) return;
    el.style.height = "auto";
    el.style.height = `${el.scrollHeight}px`;
  }, [value]);
  return (
    <Textarea
      ref={ref}
      rows={1}
      className="min-h-0 resize-none px-2 py-1"
      style={{
        fontSize: F.hint,
        overflow: "hidden",
        fieldSizing: "content",
        wordBreak: "break-all",
        ...(mono ? { fontFamily: '"SF Mono", "Fira Code", monospace' } : {}),
        ...style,
      }}
      placeholder={placeholder}
      title={title}
      value={value}
      onChange={(e) => onChange(e.target.value)}
      onKeyDown={(e) => {
        if (e.key === "Enter" && !e.shiftKey) e.preventDefault();
      }}
    />
  );
}

/** 多选下拉：trigger 展示全部已选项（换行不省略），空 = 全部。 */
function MultiSelect<T extends number | string>({
  options,
  selected,
  onToggle,
  emptyLabel,
  testId,
}: {
  options: { value: T; label: string }[];
  selected: T[];
  onToggle: (v: T, on: boolean) => void;
  emptyLabel: string;
  testId?: string;
}) {
  const { t } = useTranslation();
  const labels = options.filter((o) => selected.includes(o.value)).map((o) => o.label);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          data-testid={testId}
          variant="ghost"
          className="glass-surface"
          style={{
            fontSize: F.hint,
            width: "100%",
            justifyContent: "flex-start",
            textAlign: "left",
            height: "auto",
            minHeight: 32,
            padding: "4px 8px",
            whiteSpace: "normal",
            wordBreak: "break-all",
            color: labels.length ? undefined : "var(--text-tertiary)",
          }}
        >
          {labels.length ? labels.join(t("common.listSeparator", ", ")) : emptyLabel}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" style={{ maxHeight: 280, overflowY: "auto" }}>
        {options.map((o) => (
          <DropdownMenuCheckboxItem
            key={String(o.value)}
            data-testid={testId ? `${testId}-opt-${o.value}` : undefined}
            checked={selected.includes(o.value)}
            onCheckedChange={(on) => onToggle(o.value, !!on)}
            onSelect={(e) => e.preventDefault()}
          >
            {o.label}
          </DropdownMenuCheckboxItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

// ── 编辑器常量 ──

const TARGETS = ["request_body", "request_headers", "response_body", "response_headers", "status", "model"] as const;
const MATCH_TYPES = ["contains", "regex", "exact"] as const;
const ACTION_KINDS = ["mask", "block", "warn", "inject", "override", "classify", "budget_gate"] as const;
// mask 的 fields 是闭集：Rust 侧 inbound.rs 只认 "messages" / "system"，
// 写别的值等于什么都不 mask（静默失效），故这里用多选而非自由文本。
// "all"（全部内容）只有可还原模式的 Rust 侧（reversible.rs）认，固定模式下不提供。
const MASK_FIELDS = ["messages", "system"] as const;
const MASK_FIELDS_REVERSIBLE = [...MASK_FIELDS, "all"] as const;
type MaskField = (typeof MASK_FIELDS_REVERSIBLE)[number];

/** target 是否响应侧（与 Rust Target::is_response_side 对称）。 */
function isResponseTarget(t: string): boolean {
  return t === "response_body" || t === "response_headers" || t === "status";
}

/** 混阶段检查：树内所有叶子必须同侧（与 Rust validate_rule_phases 对称，前端提前提示）。 */
function mixedPhase(node: ConditionNode, t: TFunction): string | null {
  let phase: boolean | null = null;
  const walk = (n: ConditionNode) => {
    if (n.kind === "leaf") {
      const p = isResponseTarget(n.target);
      if (phase !== null && phase !== p) {
        throw new Error(t("middleware.mixedPhaseRejected", "Mixed-phase condition rejected: '{{target}}' cannot share a tree with request-side conditions", { target: n.target }));
      }
      phase = p;
    } else if (n.kind === "not") {
      walk(n.child);
    } else {
      n.children.forEach(walk);
    }
  };
  try {
    walk(node);
    return null;
  } catch (e) {
    return String((e as Error).message);
  }
}

// ── 摘要渲染（列表行用：条件树 / 动作链一眼可读）──

/** 条件树摘要：递归渲染为 `a AND (b OR c)` 形式。 */
function conditionsSummary(node: ConditionNode): string {
  if (node.kind === "leaf") {
    const tgt = { request_body: "req.body", request_headers: "req.headers", response_body: "resp.body", response_headers: "resp.headers", status: "status", model: "model" }[node.target] ?? node.target;
    const field = node.field ? `.${node.field}` : "";
    const checksum = node.validator ? ` +${node.validator}` : "";
    return `${tgt}${field} ${node.match_type} /${node.pattern}/${checksum}`;
  }
  if (node.kind === "not") return `NOT(${conditionsSummary(node.child)})`;
  const joined = node.children.map(conditionsSummary).join(node.kind === "all" ? " AND " : " OR ");
  return node.children.length > 1 ? `(${joined})` : joined || "∅";
}

function actionLabel(t: TFunction, a: ActionKind): string {
  const map: Record<ActionKind, string> = {
    mask: t("middleware.action.mask", "Mask"),
    block: t("middleware.action.block", "Block"),
    warn: t("middleware.action.warn", "Warn"),
    inject: t("middleware.action.inject", "Inject"),
    override: t("middleware.action.override", "Override"),
    classify: t("middleware.action.classify", "Classify"),
    budget_gate: t("middleware.action.budgetGate", "Budget gate"),
  };
  return map[a];
}

function actionsSummary(t: TFunction, steps: ActionStep[]): string {
  return steps.map((s) => actionLabel(t, s.kind)).join(" → ") || "∅";
}

function appliesSummary(t: TFunction, at: AppliesTo): string {
  const parts: string[] = [];
  if (at.platforms.length) parts.push(t("middleware.scope.platforms", "{{n}} platform(s)", { n: at.platforms.length }));
  if (at.groups.length) parts.push(at.groups.join(", "));
  if (at.models.length) parts.push(at.models.join(", "));
  return parts.join(" · ");
}

// ── 规则编辑表单（JSON 级：conditions/actions/applies_to 三块 JSON + 基础字段）──

// ── 条件树编辑器（递归组卡片，票 04）──

interface NodeEditorProps {
  node: ConditionNode;
  onChange: (n: ConditionNode) => void;
  /** 删除本节点；顶层传的是「清空条件」（重置为空叶子），故文案由 removeLabel 决定 */
  onRemove?: () => void;
  /** 删除按钮的 title；缺省 = 「删除」 */
  removeLabel?: string;
  depth: number;
}

/** 空条件叶子（新增子条件 / 顶层清空后的初始形态）。 */
const EMPTY_LEAF: ConditionNode = { kind: "leaf", target: "request_body", field: "", match_type: "contains", pattern: "", validator: "" };

function ConditionLeafEditor({ node, onChange, onRemove, removeLabel }: Omit<NodeEditorProps, "depth"> & { node: Extract<ConditionNode, { kind: "leaf" }> }) {
  const { t } = useTranslation();
  const hasField = node.target === "request_body" || node.target === "response_body" || node.target === "request_headers" || node.target === "response_headers";
  // 设计稿条件行只有「目标下拉 + 表达式」两格；字段 / 匹配方式 / 校验位收进展开区，已设值时默认展开。
  const [adv, setAdv] = useState(() => !!node.field || !!node.validator);
  return (
    <div className="mw-leaf2">
      <div className="mw-leaf">
        <Select value={node.target} onValueChange={(v) => onChange({ ...node, target: v as typeof node.target, field: "" })}>
          <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 140, flexShrink: 0 }}><SelectValue /></SelectTrigger>
          <SelectContent>
            {TARGETS.map((x) => (
              <SelectItem key={x} value={x}>{conditionsTargetLabel(t, x)}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        <div style={{ flex: "3 1 140px", minWidth: 120 }}>
          <AutoTextarea
            mono
            placeholder={t("middleware.pattern", "Pattern / Target")}
            value={node.pattern}
            onChange={(v) => onChange({ ...node, pattern: v })}
          />
        </div>
        <button type="button" className="xbtn" aria-expanded={adv} data-testid="mw-leaf-adv" title={t("middleware.leafAdvanced", "Field, match type, checksum")} onClick={() => setAdv((v) => !v)} style={{ color: adv ? "var(--accent)" : "var(--text-tertiary)" }}>
          <SlidersHorizontal size={14} aria-hidden />
        </button>
        {onRemove && (
          <Button variant="ghost" onClick={onRemove} title={removeLabel ?? t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
            <IconClose size={12} />
          </Button>
        )}
      </div>
      {adv && (
        <div className="mw-leaf mw-leaf-adv">
          {hasField && (
            <div style={{ flex: "1 1 110px", minWidth: 110 }}>
              <AutoTextarea
                mono
                title={t("middleware.fieldHint", "Field (empty = whole / JSON path / header name)")}
                placeholder={t("middleware.fieldShort", "Field")}
                value={node.field}
                onChange={(v) => onChange({ ...node, field: v })}
              />
            </div>
          )}
          <Select value={node.match_type} onValueChange={(v) => onChange({ ...node, match_type: v as typeof node.match_type })}>
            <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 100, flexShrink: 0 }}><SelectValue /></SelectTrigger>
            <SelectContent>
              {MATCH_TYPES.map((x) => (
                <SelectItem key={x} value={x}>{x}</SelectItem>
              ))}
            </SelectContent>
          </Select>
          {node.match_type === "regex" && (
            <Select value={node.validator || "none"} onValueChange={(v) => onChange({ ...node, validator: v === "none" ? "" : v })}>
              <SelectTrigger title={t("middleware.checksumHint", "Run a checksum after the regex match; matches failing it do not count")} style={{ fontSize: F.hint, width: "auto", minWidth: 110, flexShrink: 0 }}><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="none">{t("middleware.checksum.none", "No checksum")}</SelectItem>
                <SelectItem value="luhn">{t("middleware.checksum.luhn", "Luhn (bank card)")}</SelectItem>
                <SelectItem value="iban">{t("middleware.checksum.iban", "IBAN")}</SelectItem>
                <SelectItem value="cn_id">{t("middleware.checksum.cn_id", "China ID card")}</SelectItem>
              </SelectContent>
            </Select>
          )}
        </div>
      )}
    </div>
  );
}

function conditionsTargetLabel(t: TFunction, x: string): string {
  const map: Record<string, string> = {
    request_body: t("middleware.target.request_body", "Request body"),
    request_headers: t("middleware.target.request_headers", "Request headers"),
    response_body: t("middleware.target.response_body", "Response body"),
    response_headers: t("middleware.target.response_headers", "Response headers"),
    status: t("middleware.target.status", "Status code"),
    model: t("middleware.target.model", "Model"),
  };
  return map[x] ?? x;
}

function ConditionNodeEditor({ node, onChange, onRemove, removeLabel, depth }: NodeEditorProps) {
  const { t } = useTranslation();
  if (node.kind === "leaf") {
    return <ConditionLeafEditor node={node} onChange={onChange} onRemove={onRemove} removeLabel={removeLabel} />;
  }
  // NOT 是单子节点组（票 09）；这里统一按「子节点数组」处理，写回时按 kind 还原形状。
  const isNot = node.kind === "not";
  const children = isNot ? [node.child] : node.children;
  const write = (cs: ConditionNode[]) =>
    onChange(isNot ? { kind: "not", child: cs[0] ?? EMPTY_LEAF } : { ...node, children: cs });
  const setChild = (i: number, c: ConditionNode) => write(children.map((x, j) => (j === i ? c : x)));
  const removeChild = (i: number) => write(children.filter((_, j) => j !== i));
  const addChild = (leaf: boolean) =>
    write([...children, leaf ? EMPTY_LEAF : { kind: "any", children: [EMPTY_LEAF] }]);
  const setKind = (v: "all" | "any" | "not") =>
    onChange(v === "not" ? { kind: "not", child: children[0] ?? EMPTY_LEAF } : { kind: v, children });
  return (
    <div className="mw-grp" data-depth={depth}>
      <div className="gh">
        <Select value={node.kind} onValueChange={(v) => setKind(v as "all" | "any" | "not")}>
          <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 92, flexShrink: 0 }}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("middleware.node.all", "AND (all match)")}</SelectItem>
            <SelectItem value="any">{t("middleware.node.any", "OR (any match)")}</SelectItem>
            <SelectItem value="not">{t("middleware.node.not", "NOT (negate)")}</SelectItem>
          </SelectContent>
        </Select>
        <div style={{ flex: 1 }} />
        {onRemove && (
          <Button variant="ghost" onClick={onRemove} title={removeLabel ?? t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
            <IconClose size={12} />
          </Button>
        )}
      </div>
      {children.map((c, i) => (
        <ConditionNodeEditor key={i} node={c} onChange={(n) => setChild(i, n)} onRemove={isNot ? undefined : () => removeChild(i)} depth={depth + 1} />
      ))}
      {!isNot && (
        <div className="gf">
          <button type="button" className="mw-add" onClick={() => addChild(true)}>+ {t("middleware.addLeaf", "Condition")}</button>
          <button type="button" className="mw-add" onClick={() => addChild(false)}>+ {t("middleware.addGroup", "Subgroup")}</button>
        </div>
      )}
    </div>
  );
}

// ── 动作链编辑器（有序，票 04）──

/** ActionParams 前端默认值（与 Rust serde default 对齐）。 */
function defaultParams(): ActionStep["params"] {
  return {
    replacement: "****",
    fields: [],
    mode: "fixed",
    inject_mode: "",
    target: "",
    value: "",
    category: "",
    retryable: true,
    override_status: null,
    override_body: null,
    observe: false,
    budget_usd: 0,
    placeholder_type: "",
  };
}

/** 规则里是否存在「观察模式」的 block 动作（列表徽标用）。 */
/** 规则里是否存在可还原 mask 步骤（列表徽标用）。 */
function hasReversible(steps: ActionStep[]): boolean {
  return steps.some((s) => s.kind === "mask" && s.params.mode === "reversible");
}

function hasObserve(steps: ActionStep[]): boolean {
  return steps.some((s) => s.kind === "block" && s.params.observe);
}

function ActionChainEditor({ steps, onChange }: { steps: ActionStep[]; onChange: (s: ActionStep[]) => void }) {
  const { t } = useTranslation();
  const setStep = (i: number, st: ActionStep) => onChange(steps.map((x, j) => (j === i ? st : x)));
  const remove = (i: number) => onChange(steps.filter((_, j) => j !== i));
  const move = (i: number, d: -1 | 1) => {
    const j = i + d;
    if (j < 0 || j >= steps.length) return;
    const next = [...steps];
    [next[i], next[j]] = [next[j], next[i]];
    onChange(next);
  };
  const add = () => onChange([...steps, { kind: "warn", params: defaultParams() }]);
  const terminal = (k: ActionKind) => k === "block" || k === "classify" || k === "budget_gate";
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
      {steps.map((st, i) => (
        <div key={i} className="mw-step">
          <div style={{ display: "flex", gap: 6, alignItems: "center" }}>
            <span style={{ fontSize: 14, color: "var(--text-tertiary)", width: 18 }}>{i + 1}</span>
            <Select value={st.kind} onValueChange={(v) => setStep(i, { ...st, kind: v as ActionKind })}>
              <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 110, flexShrink: 0 }}><SelectValue /></SelectTrigger>
              <SelectContent>
                {ACTION_KINDS.map((k) => (
                  <SelectItem key={k} value={k}>{actionLabel(t, k)}{terminal(k) ? " ⏹" : ""}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          {/* 参数区（按 kind 显示相关字段） */}
          {(st.kind === "mask" || st.kind === "override") && (
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap", alignItems: "center" }}>
              {st.kind === "mask" && (
                <label style={{ display: "flex", gap: 6, alignItems: "center", fontSize: 14 }}>
                  <Switch
                    data-testid="mask-mode-toggle"
                    checked={st.params.mode === "reversible"}
                    onCheckedChange={(v) =>
                      setStep(i, {
                        ...st,
                        params: { ...st.params, mode: v ? "reversible" : "fixed", fields: v ? st.params.fields : st.params.fields.filter((f) => f !== "all") },
                      })
                    }
                  />
                  {t("middleware.maskReversible", "Reversible (placeholder, restored in the reply)")}
                </label>
              )}
              {!(st.kind === "mask" && st.params.mode === "reversible") && (
                <div style={{ flex: "1 1 120px", minWidth: 120 }}>
                  <AutoTextarea
                    mono
                    placeholder={t("middleware.replacementPlaceholder", "replacement (default ****; regex supports $1)")}
                    value={st.params.replacement}
                    onChange={(v) => setStep(i, { ...st, params: { ...st.params, replacement: v } })}
                  />
                </div>
              )}
              {st.kind === "mask" && (
                <div style={{ flex: "1 1 140px", minWidth: 140 }}>
                  <MultiSelect
                    testId="mask-fields"
                    options={(st.params.mode === "reversible" ? MASK_FIELDS_REVERSIBLE : MASK_FIELDS).map((f) => ({
                      value: f,
                      label: f === "all" ? t("middleware.maskScopeAll", "All content") : f,
                    }))}
                    selected={st.params.fields.filter((f): f is MaskField => (MASK_FIELDS_REVERSIBLE as readonly string[]).includes(f))}
                    onToggle={(v, on) =>
                      setStep(i, {
                        ...st,
                        // all 是 messages + system 的超集：与二者互斥
                        params: {
                          ...st.params,
                          fields: !on
                            ? st.params.fields.filter((x) => x !== v)
                            : v === "all"
                              ? ["all"]
                              : [...st.params.fields.filter((x) => x !== "all"), v],
                        },
                      })
                    }
                    emptyLabel={t("middleware.maskFieldsAll", "All fields (messages + system)")}
                  />
                </div>
              )}
            </div>
          )}
          {st.kind === "block" && (
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap", alignItems: "center" }}>
              <label style={{ display: "flex", gap: 6, alignItems: "center", fontSize: 14 }}>
                <Switch
                  checked={st.params.observe}
                  onCheckedChange={(v) => setStep(i, { ...st, params: { ...st.params, observe: v } })}
                />
                {t("middleware.observe", "Observe mode")}
              </label>
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>
                {t("middleware.observeHint", "When on, a match no longer blocks: the request is forwarded and billed as usual and only recorded in the log, so you can check whether the rule misfires.")}
              </span>
            </div>
          )}
          {st.kind === "inject" && (
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap" }}>
              <Select value={st.params.inject_mode || "system_append"} onValueChange={(v) => setStep(i, { ...st, params: { ...st.params, inject_mode: v } })}>
                <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 150, flexShrink: 0 }}><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="system_append">system_append</SelectItem>
                  <SelectItem value="body_set">body_set</SelectItem>
                  <SelectItem value="header_set">header_set</SelectItem>
                </SelectContent>
              </Select>
              {st.params.inject_mode === "body_set" && (
                <div style={{ flex: "1 1 100px", minWidth: 100 }}>
                  <AutoTextarea
                    mono
                    placeholder="target JSON key"
                    value={st.params.target}
                    onChange={(v) => setStep(i, { ...st, params: { ...st.params, target: v } })}
                  />
                </div>
              )}
              <div style={{ flex: "2 1 160px", minWidth: 160 }}>
                <AutoTextarea
                  placeholder="value"
                  value={st.params.value}
                  onChange={(v) => setStep(i, { ...st, params: { ...st.params, value: v } })}
                />
              </div>
            </div>
          )}
          {st.kind === "budget_gate" && (
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap", alignItems: "center" }}>
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>$</span>
              <Input
                style={{ fontSize: F.hint, minWidth: 110, flex: "0 1 160px" }}
                type="number"
                min={0}
                step="0.01"
                placeholder={t("middleware.budgetAmount", "Monthly budget cap (USD)")}
                value={st.params.budget_usd || ""}
                onChange={(e) =>
                  setStep(i, { ...st, params: { ...st.params, budget_usd: Number(e.target.value) || 0 } })
                }
              />
              <span style={{ fontSize: 14, color: "var(--text-tertiary)" }}>
                {t("middleware.budgetHint", "Once spend within this scope reaches the cap in the current calendar month, requests are rejected (resets on the 1st).")}
              </span>
            </div>
          )}
          {st.kind === "classify" && (
            <div style={{ display: "flex", gap: 6, flexWrap: "wrap", alignItems: "center" }}>
              <div style={{ flex: "1 1 100px", minWidth: 100 }}>
                <AutoTextarea
                  placeholder="category"
                  value={st.params.category}
                  onChange={(v) => setStep(i, { ...st, params: { ...st.params, category: v } })}
                />
              </div>
              <label style={{ display: "flex", gap: 4, alignItems: "center", fontSize: 14 }}>
                <Switch checked={st.params.retryable} onCheckedChange={(v) => setStep(i, { ...st, params: { ...st.params, retryable: v } })} />
                retryable
              </label>
              <Input
                style={{ fontSize: F.hint, minWidth: 110, flex: "0 1 140px" }}
                type="number"
                placeholder="override status"
                value={st.params.override_status ?? ""}
                onChange={(e) => setStep(i, { ...st, params: { ...st.params, override_status: e.target.value ? Number(e.target.value) : null } })}
              />
              <div style={{ flex: "1 1 120px", minWidth: 120 }}>
                <AutoTextarea
                  placeholder="override body"
                  value={st.params.override_body ?? ""}
                  onChange={(v) => setStep(i, { ...st, params: { ...st.params, override_body: v || null } })}
                />
              </div>
            </div>
          )}
          <div className="mw-step-ctl">
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => move(i, -1)} disabled={i === 0}>↑</Button>
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => move(i, 1)} disabled={i === steps.length - 1}>↓</Button>
            <Button variant="ghost" onClick={() => remove(i)} title={t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
              <IconClose size={12} />
            </Button>
          </div>
        </div>
      ))}
      <Button variant="ghost" style={{ fontSize: F.hint, alignSelf: "flex-start" }} onClick={add}>
        + {t("middleware.addAction", "Action")}
      </Button>
    </div>
  );
}

// ── Applies To 编辑器（三维多选，票 04）──

function AppliesToEditor({ value, onChange }: { value: AppliesTo; onChange: (a: AppliesTo) => void }) {
  const { t } = useTranslation();
  const [platforms, setPlatforms] = useState<{ id: number; name: string }[]>([]);
  const [groups, setGroups] = useState<{ id: number; name: string; group_key: string }[]>([]);
  // 加载失败必须可见：静默吞错会让 picker 空列表被当成「空 = 全部平台/分组」，
  // 用户本想限定单平台的规则保存成作用于全部流量（审计发现 12，语义反转）
  const [loadFailed, setLoadFailed] = useState(false);
  useEffect(() => {
    setLoadFailed(false);
    platformApi
      .list()
      .then((ps: { id: number; name: string }[]) => setPlatforms(ps.map((x) => ({ id: x.id, name: x.name }))))
      .catch(() => setLoadFailed(true));
    groupApi.list().then((gs: { id: number; name: string; group_key: string }[]) => setGroups(gs)).catch(() => setLoadFailed(true));
  }, []);
  const toggle = (dim: "platforms" | "groups", v: number | string, on: boolean) => {
    const cur = value[dim] as (number | string)[];
    onChange({
      ...value,
      [dim]: on ? [...cur, v] : cur.filter((x) => x !== v),
    } as AppliesTo);
  };
  const check = (dim: "platforms" | "groups", v: number | string) => (value[dim] as (number | string)[]).includes(v);
  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 8 }}>
      {loadFailed && (
        <div style={{ color: "var(--destructive)" }}>
          {t("skills.loadFailed")} — {t("middleware.appliesPlatforms", "Platforms (empty = all)")}
        </div>
      )}
      <div className="mw-scope">
      <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.appliesPlatforms", "Platforms (empty = all)")}
        </span>
        <MultiSelect
          options={platforms.map((p) => ({ value: p.id, label: p.name }))}
          selected={platforms.filter((p) => check("platforms", p.id)).map((p) => p.id)}
          onToggle={(v, on) => toggle("platforms", v, on)}
          emptyLabel={t("middleware.appliesAll", "All")}
        />
      </label>
      <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.appliesGroups", "Groups (empty = all)")}
        </span>
        <MultiSelect
          options={groups.map((g) => ({ value: g.group_key, label: g.name }))}
          selected={groups.filter((g) => check("groups", g.group_key)).map((g) => g.group_key)}
          onToggle={(v, on) => toggle("groups", v, on)}
          emptyLabel={t("middleware.appliesAll", "All")}
        />
      </label>
      <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.appliesModels", "Models (comma-separated, empty = all)")}
        </span>
        <AutoTextarea
          mono
          value={value.models.join(",")}
          onChange={(v) => onChange({ ...value, models: v.split(",").map((x) => x.trim()).filter(Boolean) })}
        />
      </label>
      </div>
      {/* 口径提示（评审 F5）：预算闸门的花费聚合按上游实际模型名统计，两侧必须填同一个名字。 */}
      <span style={{ fontSize: F.hint, color: "var(--text-tertiary)" }}>
        {t(
          "middleware.appliesModelsHint",
          "Use the upstream model name (the one after model remapping, if configured). Budget gates aggregate spend by this name.",
        )}
      </span>
    </div>
  );
}

// ── 规则编辑表单（卡片树 / DSL 双模式，票 04 + 05）──

interface RuleFormProps {
  rule?: MiddlewareRule;
  /** 内置规则已修改时的「还原默认」（弹窗左下角）。 */
  onReset?: () => Promise<void> | void;
  onSave: (draft: CreateMiddlewareRule) => Promise<void>;
  onCancel: () => void;
}

export function RuleForm({ rule, onSave, onCancel, onReset }: RuleFormProps) {
  const { t } = useTranslation();
  const [name, setName] = useState(rule?.name ?? "");
  const [description, setDescription] = useState(rule?.description ?? "");
  const [priority, setPriority] = useState(rule?.priority ?? 0);
  const [enabled, setEnabled] = useState(rule?.enabled ?? true);
  const [conditions, setConditions] = useState<ConditionNode>(
    rule?.conditions ?? EMPTY_LEAF,
  );
  const [actions, setActions] = useState<ActionStep[]>(
    rule?.actions?.length ? rule.actions : [{ kind: "mask", params: { ...defaultParams(), replacement: "****" } }],
  );
  const [applies, setApplies] = useState<AppliesTo>(rule?.applies_to ?? { platforms: [], groups: [], models: [] });
  const [mode, setMode] = useState<"cards" | "dsl">("cards");
  const [dslText, setDslText] = useState<string>(() => treeToDsl(rule?.conditions ?? EMPTY_LEAF));
  const [dslError, setDslError] = useState("");
  const [saveError, setSaveError] = useState("");
  const [saving, setSaving] = useState(false);

  const phaseError = mixedPhase(conditions, t);

  const handleSave = async () => {
    if (mode === "dsl") {
      // DSL 模式下保存前必须解析成功（切回卡片时已同步，此处兜底）。
      try {
        setConditions(parseDsl(dslText, t));
      } catch (e) {
        setDslError(String((e as Error).message));
        return;
      }
    }
    if (mixedPhase(conditions, t)) return; // 前端已禁用保存按钮，兜底
    setSaving(true);
    try {
      await onSave({
        name,
        description,
        conditions,
        actions,
        applies_to: applies,
        priority,
        is_builtin: false,
        enabled,
      });
    } catch (e) {
      console.error("save middleware rule failed", e);
      setSaveError(String(e));
    } finally {
      setSaving(false);
    }
  };

  const switchToDsl = () => {
    setDslText(treeToDsl(conditions));
    setDslError("");
    setMode("dsl");
  };
  const switchToCards = () => {
    try {
      setConditions(parseDsl(dslText, t));
      setDslError("");
      setMode("cards");
    } catch (e) {
      setDslError(String((e as Error).message));
    }
  };

  return (
    <>
      <div className="mb">
        <div className="two">
          <label className="fl">
            <small>{t("middleware.name", "Rule Name")}</small>
            <Input placeholder={t("middleware.name", "Rule Name")} value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label className="fl">
            <small>{t("middleware.priority", "Priority")}</small>
            <Input type="number" value={priority} onChange={(e) => setPriority(Number(e.target.value) || 0)} />
          </label>
        </div>
        <label className="fl">
          <small>{t("middleware.description", "Description (optional)")}</small>
          <Input placeholder={t("middleware.description", "Description (optional)")} value={description} onChange={(e) => setDescription(e.target.value)} />
        </label>

        {/* 条件区：卡片树 / DSL 双模式 */}
        <div className="sec">
          <div className="hd">
            <small>{t("middleware.conditions", "Conditions")}</small>
            {mode === "cards" ? (
              <button type="button" className="link" onClick={switchToDsl}>{t("middleware.toDsl", "DSL source")}</button>
            ) : (
              <button type="button" className="link" onClick={switchToCards} disabled={!!dslError}>{t("middleware.toCards", "Card mode")}</button>
            )}
          </div>
          {mode === "cards" ? (
            <ConditionNodeEditor
              node={conditions}
              onChange={setConditions}
              onRemove={() => setConditions(EMPTY_LEAF)}
              removeLabel={t("middleware.clearConditions", "Clear conditions")}
              depth={0}
            />
          ) : (
            <label style={{ display: "flex", flexDirection: "column", gap: 4 }}>
              <Textarea
                style={{ fontFamily: "var(--font-mono)", lineHeight: 1.6, minHeight: 120, resize: "vertical", whiteSpace: "pre" }}
                data-testid="mw-dsl"
                value={dslText}
                onChange={(e) => {
                  setDslText(e.target.value);
                  try {
                    parseDsl(e.target.value, t);
                    setDslError("");
                  } catch (err) {
                    setDslError(String((err as Error).message));
                  }
                }}
                spellCheck={false}
              />
              <div className="ses-mut">
                {t("middleware.dslHint", 'Syntax: ALL(...)/ANY(...)/NOT(...)/leaf, leaf = target[.field] contains|regex|exact "pattern" [checksum luhn|iban|cn_id]')}
              </div>
              {dslError && <div className="err">{dslError}</div>}
            </label>
          )}
          {phaseError && <div className="err">{phaseError}</div>}
        </div>

        {/* 动作链 */}
        <div className="sec">
          <small>{t("middleware.actions", "Actions (run in order; stop after block/classify)")}</small>
          <ActionChainEditor steps={actions} onChange={setActions} />
        </div>

        {/* applies_to */}
        <div className="sec">
          <small>{t("middleware.appliesTo", "Applies to (each empty = unrestricted; multiple values = any match)")}</small>
          <AppliesToEditor value={applies} onChange={setApplies} />
        </div>

        {saveError && <div className="err">{saveError}</div>}
      </div>

      <div className="mf">
        {onReset && <button type="button" className="link" onClick={() => void onReset()} disabled={saving}>{t("middleware.resetBuiltin", "Restore default")}</button>}
        <span className="gap" />
        <span className="on">
          {t("middleware.enabled", "Enabled")}
          <Switch checked={enabled} onCheckedChange={setEnabled} />
        </span>
        <button type="button" className="ins-btn g" onClick={onCancel} disabled={saving}>{t("action.cancel", "Cancel")}</button>
        <button
          type="button"
          className="ins-btn"
          onClick={() => { void handleSave(); }}
          disabled={saving || !name || !!phaseError || (mode === "dsl" && !!dslError)}
        >
          {t("action.save", "Save")}
        </button>
      </div>
    </>
  );
}

/** 规则编辑弹窗：独立居中 modal（Radix Portal → document.body，满足 modal 居中规则；祖先的 backdrop-filter 不再把 fixed 拉回 page 内）。 */
export function RuleFormDialog({
  open,
  onOpenChange,
  ...formProps
}: RuleFormProps & { open: boolean; onOpenChange: (v: boolean) => void }) {
  const { t } = useTranslation();
  const title = formProps.rule
    ? t("middleware.editRule", "Edit Rule")
    : t("middleware.addRule", "Add Rule");
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="mw-dlg" onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader className="mh">
          <DialogTitle asChild><h2>{title}</h2></DialogTitle>
          {formProps.rule?.is_builtin && <p>{t("middleware.editHint", "A built-in rule you change is marked Modified and can be restored to its default at any time.")}</p>}
        </DialogHeader>
        <RuleForm {...formProps} />
      </DialogContent>
    </Dialog>
  );
}

// ── 单条规则行（J3 稿：规则名 + 标签 / 动作链 / 范围 / 本月命中 / 启用 / 操作）──

interface RuleRowProps {
  /** 本月命中数；undefined = 无数据（命令失败）显示占位。 */
  hits?: number;
  rule: MiddlewareRule;
  budget?: MiddlewareBudgetStatus;
  onEdit: (rule: MiddlewareRule) => void;
  onToggle: (rule: MiddlewareRule) => void;
  onDelete: (id: number) => void;
  onReset: (id: number) => void;
}

const ACTION_TONE: Partial<Record<ActionKind, "ok" | "er" | "wr" | "bd">> = { mask: "bd", block: "er", warn: "wr", budget_gate: "wr", classify: "wr" };

function RuleRow({ rule, budget, hits, onEdit, onToggle, onDelete, onReset }: RuleRowProps) {
  useDisplayCurrency();
  const { t } = useTranslation();
  const scope = appliesSummary(t, rule.applies_to);
  const cond = conditionsSummary(rule.conditions);
  return (
    <div className="mw-row" data-testid="mw-row" data-off={!rule.enabled} data-failed={!!rule.failed}>
      <div className="mw-nm">
        <div className="t">
          <b>{rule.name}</b>
          {rule.is_builtin && <Tag>{t("middleware.builtin", "Built-in")}</Tag>}
          {rule.is_builtin && rule.user_modified && (
            <Tag tone="wr" title={t("middleware.modifiedHint", "Your changes are in effect; restoring re-enables automatic built-in default updates on upgrade")}>
              {t("middleware.modified", "Modified")}
            </Tag>
          )}
          {rule.failed && <Tag tone="er">{t("middleware.failed", "Failed")}</Tag>}
          {hasReversible(rule.actions) && (
            <Tag tone="ok" testId="rule-reversible-badge" title={t("middleware.maskReversibleHint", "Matched text is sent upstream as a placeholder and restored automatically in the response")}>
              {t("middleware.reversible", "Reversible")}
            </Tag>
          )}
          {hasObserve(rule.actions) && (
            <Tag tone="bd" title={t("middleware.observeHint", "When on, a match no longer blocks: the request is forwarded and billed as usual and only recorded in the log, so you can check whether the rule misfires.")}>
              {t("middleware.observe", "Observe mode")}
            </Tag>
          )}
        </div>
        {!rule.failed && (rule.description ? <div className="d">{rule.description}</div> : <div className="d mo" title={cond}>{cond}</div>)}
        {budget && (
          <div className="mw-bud">
            {/* 本自然月已用 / 上限进度条：超限变红，剩余额度紧随其后 */}
            <div className="bar"><i className={budget.remaining_usd <= 0 ? "over" : ""} style={{ width: `${Math.min(100, (budget.spent_usd / budget.budget_usd) * 100)}%` }} /></div>
            <span data-testid="budget-used">
              {t("middleware.budgetUsed", "Used this month")} {formatMoney(budget.spent_usd)} /{" "}
              {formatMoney(budget.budget_usd)}
            </span>
            <span data-testid="budget-remaining" className={budget.remaining_usd <= 0 ? undefined : "sr-only"} style={budget.remaining_usd <= 0 ? { color: "var(--err)" } : undefined}>
              {budget.remaining_usd <= 0
                ? t("middleware.budgetExceeded", "Budget exceeded — requests rejected")
                : `${t("middleware.budgetRemaining", "Remaining")} ${formatMoney(budget.remaining_usd)}`}
            </span>
          </div>
        )}
      </div>
      <div className="c-act"><Tag tone={ACTION_TONE[rule.actions[0]?.kind]}>{actionsSummary(t, rule.actions)}</Tag></div>
      <div className="c-scope" style={{ fontSize: 14, overflowWrap: "anywhere" }}>{scope || t("middleware.appliesAll", "All")}</div>
      <div className="r num c-hits" data-testid="mw-rule-hits" data-hits={hits ?? ""}>{hits == null ? "—" : formatInteger(hits)}</div>
      <div className="r">
        <Switch checked={rule.enabled} onCheckedChange={() => onToggle(rule)} title={t("middleware.enabled", "Enabled")} />
      </div>
      {/* 内置规则已修改时提供还原默认；Failed 规则（含内置残留）只可删除 */}
      <div className="mw-act">
        {!rule.is_plugin && !rule.failed && (
          <button type="button" className="wb-lnk" onClick={() => onEdit(rule)} title={t("action.edit", "Edit")}>{t("action.edit", "Edit")}</button>
        )}
        {!rule.is_plugin && rule.is_builtin && rule.user_modified && !rule.failed && (
          <button type="button" className="wb-lnk" onClick={() => onReset(rule.id)} title={t("middleware.resetBuiltin", "Restore default")}>{t("middleware.resetBuiltin", "Restore default")}</button>
        )}
        {!rule.is_plugin && (!rule.is_builtin || rule.failed) ? (
          <button type="button" className="wb-lnk dg" onClick={() => onDelete(rule.id)} title={t("action.delete", "Delete")}>{t("action.delete", "Delete")}</button>
        ) : null}
      </div>
    </div>
  );
}

// ── 规则面板（全局唯一入口：规则限定平台 / 分组一律经表单里的「应用范围」）──

export function MiddlewareRulesPanel({ hideAdd = false, createTick = 0, onRules }: {
  /** 页面头部已有「新增规则」按钮时隐藏面板自带的。 */
  hideAdd?: boolean;
  /** 递增即请求打开「新增规则」对话框（页面头部按钮用）。 */
  createTick?: number;
  onRules?: (rules: MiddlewareRule[]) => void;
} = {}) {
  const { t } = useTranslation();
  const [rules, setRules] = useState<MiddlewareRule[]>([]);
  // 预算闸门规则的本月已用 / 剩余（rule_id → 状态）。无 budget_gate 规则时为空 Map。
  const [budgets, setBudgets] = useState<Map<number, MiddlewareBudgetStatus>>(new Map());
  const [loading, setLoading] = useState(true);
  const [showForm, setShowForm] = useState(false);
  const [editingRule, setEditingRule] = useState<MiddlewareRule | undefined>(undefined);
  const [error, setError] = useState("");
  // 各规则本月命中数（rule_id → 次数）；没命中过的规则不在后端列表里 = 0；命令失败 = null 显示占位。
  const [ruleHits, setRuleHits] = useState<Map<number, number> | null>(null);

  // silent=true：写操作（启停 / 删除 / 保存）后的刷新。不置 loading，否则整张规则列表
  // 被「加载中」占位替换一帧，改一条规则的体感变成整页重来。首屏加载才需要 loading。
  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const all = await middlewareApi.listRules();
      setRules(all || []);
      onRules?.(all || []);
      try {
        const hs = await middlewareApi.ruleHits();
        setRuleHits(new Map((hs || []).map((h) => [h.rule_id, h.hits])));
      } catch {
        setRuleHits(null);
      }
      // 预算状态查库（每规则一次聚合），与规则列表同批刷新；失败不影响列表渲染。
      try {
        const st = await middlewareApi.budgetStatus();
        setBudgets(new Map((st || []).map((b) => [b.rule_id, b])));
      } catch (e) {
        console.error("middleware budget status failed", e);
      }
    } catch (e) {
      console.error("list middleware rules failed", e);
      setError(String(e));
    } finally {
      setLoading(false);
    }
  // onRules 只是上报回调，换引用不应重拉
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    void load();
    return onRegistryUpdated(() => void load(true));
  }, [load]);

  const handleSave = async (draft: CreateMiddlewareRule) => {
    if (editingRule) {
      await middlewareApi.updateRule({ ...draft, id: editingRule.id });
    } else {
      await middlewareApi.createRule(draft);
    }
    setShowForm(false);
    setEditingRule(undefined);
    await load(true);
  };

  const handleToggle = async (rule: MiddlewareRule) => {
    try {
      await middlewareApi.updateRule({
        id: rule.id,
        name: rule.name,
        description: rule.description,
        conditions: rule.conditions,
        actions: rule.actions,
        applies_to: rule.applies_to,
        priority: rule.priority,
        enabled: !rule.enabled,
      });
      await load(true);
    } catch (e) {
      console.error("toggle middleware rule failed", e);
      setError(String(e));
    }
  };

  const handleDelete = async (id: number) => {
    try {
      await middlewareApi.deleteRule(id);
      await load(true);
    } catch (e) {
      console.error("delete middleware rule failed", e);
      setError(String(e));
    }
  };

  const handleReset = async (id: number) => {
    try {
      await middlewareApi.resetRule(id);
      await load(true);
    } catch (e) {
      console.error("reset middleware rule failed", e);
      setError(String(e));
    }
  };

  const openEdit = (rule: MiddlewareRule) => {
    setEditingRule(rule);
    setShowForm(true);
  };

  const openCreate = useCallback(() => {
    setEditingRule(undefined);
    setShowForm(true);
  }, []);
  useEffect(() => { if (createTick > 0) openCreate(); }, [createTick, openCreate]);

  return (
    <div data-testid="mw-panel">
      <div className="ses-mut" style={{ marginBottom: 10 }}>
        {t("middleware.globalRulesHint", "Global rules apply to all groups/platforms and can be overridden by group/platform-level rules (nearest wins)")}
      </div>

      {loading ? (
        <div className="ins-empty">{t("status.loading", "Loading...")}</div>
      ) : (
        <div>
          <div className="mw-head" aria-hidden>
            <span>{t("middleware.col.rule", "Rule")}</span>
            <span>{t("middleware.col.actions", "Action chain")}</span>
            <span className="c-scope">{t("middleware.col.scope", "Scope")}</span>
            <span className="r c-hits">{t("middleware.col.hits", "Hits this month")}</span>
            <span className="r">{t("middleware.enabled", "Enabled")}</span>
            <span />
          </div>
          {rules.length === 0 && <div className="ins-empty">{t("middleware.noRules", "No rules yet")}</div>}
          {rules.map((rule) => (
            <RuleRow
              key={rule.id}
              rule={rule}
              budget={budgets.get(rule.id)}
              hits={ruleHits ? (ruleHits.get(rule.id) ?? 0) : undefined}
              onEdit={openEdit}
              onToggle={handleToggle}
              onDelete={handleDelete}
              onReset={handleReset}
            />
          ))}
        </div>
      )}

      {!hideAdd && (
        <div style={{ marginTop: 12 }}>
          <button type="button" className="ins-btn g" onClick={openCreate}>
            + {t("middleware.addRule", "Add Rule")}
          </button>
        </div>
      )}

      {/* 新增 / 编辑 / 查看一律走弹窗（key 强制换实例：切换规则时表单 state 重新初始化） */}
      <RuleFormDialog
        key={editingRule?.id ?? "new"}
        open={showForm}
        onOpenChange={(v) => {
          if (!v) {
            setShowForm(false);
            setEditingRule(undefined);
          }
        }}
        rule={editingRule}
        onSave={handleSave}
        onCancel={() => {
          setShowForm(false);
          setEditingRule(undefined);
        }}
        onReset={editingRule?.is_builtin && editingRule.user_modified ? async () => { await handleReset(editingRule.id); setShowForm(false); setEditingRule(undefined); } : undefined}
      />

      {error && <div className="wb-msg err" role="alert">{error}</div>}
    </div>
  );
}

// ── 中间件页（总开关 + 全局规则表 + 试一试；脱敏记录收进「…」菜单）──

export function MiddlewareSettingsTab() {
  const [tab, setTab] = useState<"rules" | "records">("rules");
  const { t } = useTranslation();
  const [settings, setSettings] = useState<MiddlewareSettings>({ enabled: true });
  const [error, setError] = useState("");
  const [rules, setRules] = useState<MiddlewareRule[]>([]);
  const [createTick, setCreateTick] = useState(0);
  // 本月命中 / 拦截 / 有效占位符；命令失败保持 null 显示占位。
  const [stats, setStats] = useState<MiddlewareStats | null>(null);
  useEffect(() => {
    let alive = true;
    Promise.resolve().then(() => middlewareApi.stats()).then((s) => { if (alive) setStats(s ?? null); }).catch(() => { if (alive) setStats(null); });
    return () => { alive = false; };
  }, []);

  useEffect(() => {
    (async () => {
      try {
        const s = await middlewareApi.getSettings();
        setSettings(s);
      } catch (e) {
        console.error("get middleware settings failed", e);
        setSettings({ enabled: true });
      }
    })();
  }, []);

  const persist = async (next: MiddlewareSettings) => {
    setSettings(next);
    try {
      await middlewareApi.setSettings(next);
    } catch (e) {
      console.error("set middleware settings failed", e);
      setError(String(e));
    }
  };

  const toggleMaster = () => persist({ ...settings, enabled: !settings.enabled });
  const builtin = rules.filter((r) => r.is_builtin).length;

  return (
    <InsightPage testId="middleware-page" flat>
      <PageHead title={t("middleware.title", "Middleware")} sub={t("middleware.pageDesc", "Redaction, blocking and budget gates. Rules run in order before and after forwarding; a hit can rewrite, block or only log.")}>
        <label className="wb-tgl">
          {t("middleware.masterToggle", "Middleware Master Switch")}
          <Switch checked={settings.enabled} onCheckedChange={toggleMaster} aria-label={t("middleware.masterToggle", "Middleware Master Switch")} />
        </label>
        {tab === "rules" && (
          <HBtn icon={Plus} primary data-testid="mw-add" onClick={() => setCreateTick((n) => n + 1)}>
            {t("middleware.addRule", "Add Rule")}
          </HBtn>
        )}
        <MoreMenu
          testId="mw-more"
          items={[
            tab === "rules"
              ? { key: "records", label: t("middleware.records.title", "Redaction records"), onSelect: () => setTab("records") }
              : { key: "rules", label: t("middleware.globalRules", "Global Rules"), onSelect: () => setTab("rules") },
          ]}
        />
      </PageHead>
      <Readouts
        testId="mw-readouts"
        items={[
          { key: "n", label: t("middleware.ro.rules", "Rules"), value: rules.length, unit: t("middleware.ro.unitRules", "rules"), sub: t("middleware.ro.rulesSub", "Built-in {{b}} · custom {{c}}", { b: builtin, c: rules.length - builtin }) },
          { key: "hits", testId: "mw-ro-hits", label: t("middleware.ro.hits", "Hits this month"), value: stats ? formatInteger(stats.month_hits) : "—", sub: stats ? t("middleware.ro.hitsSub", "Fixed masking rules") : t("middleware.ro.noSource", "Not reported yet") },
          { key: "blocks", testId: "mw-ro-blocks", label: t("middleware.ro.blocks", "Blocked"), value: stats ? formatInteger(stats.month_blocked) : "—", sub: stats ? t("middleware.ro.blocksSub", "Requests rejected this month") : t("middleware.ro.noSource", "Not reported yet") },
          { key: "ph", testId: "mw-ro-ph", label: t("middleware.ro.placeholders", "Active placeholders"), value: stats ? formatInteger(stats.active_placeholders) : "—", sub: t("middleware.ro.placeholdersSub", "Redaction records · restorable") },
        ]}
      />
      <div className="ins-cols" style={{ marginTop: 18, borderTop: "1px solid var(--border)", paddingTop: 18, opacity: settings.enabled ? 1 : 0.6 }}>
        <div className="lc">
          <SectionHead title={tab === "rules" ? t("middleware.globalRules", "Global Rules") : t("middleware.records.title", "Redaction records")} />
          {tab === "records" ? <MiddlewareRedactionRecords /> : <MiddlewareRulesPanel hideAdd createTick={createTick} onRules={setRules} />}
        </div>
        <div className="vl" />
        <div className="rc"><MiddlewareTryPanel /></div>
      </div>
      {error && <div className="wb-msg err" role="alert">{error}</div>}
    </InsightPage>
  );
}
