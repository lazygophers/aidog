// ─── Middleware Rule Engine UI（统一引擎，ADR 0003）──────────────
// 一条规则 = 条件树 + 动作链 + Applies To。本文件为票 02 级 UI：
// 列表（内置徽标 / Failed 徽标 / 启停 / 删除）+ JSON 级编辑表单。
// 票 04/05（递归树卡片编辑器 + DSL 源码模式）在此文件上迭代。

import { useState, useEffect, useCallback, useRef, useLayoutEffect } from "react";
import type { ReactNode } from "react";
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
} from "../../services/api";
import { MiddlewareRedactionRecords } from "./MiddlewareRedactionRecords";
import { formatMoney } from "../../utils/formatters";
import { F, S } from "./editors";
import { IconClose, IconEdit, IconRotateCcw } from "../icons";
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
import { useReveal, makeRipple } from "../../components/shared";
import { treeToDsl, parseDsl } from "../../utils/mwDsl";
import { platformApi } from "../../services/api/platforms";
import { groupApi } from "../../services/api/groups";
import { useDisplayCurrency } from "../../utils/displayCurrency";

// ponytail: 单卡片包装 — 每实例独立 useReveal (React 规则禁 map 内条件 hook),
// hover-lift + reveal 萤火虫入场 (stagger idx*60)。
function MwSectionCard({
  staggerMs,
  style,
  children,
}: {
  staggerMs: number;
  style?: React.CSSProperties;
  children: ReactNode;
}) {
  const { ref, shown } = useReveal<HTMLDivElement>(staggerMs);
  return (
    <div
      ref={ref}
      className={`glass-surface glass-highlight hover-lift reveal${shown ? " in" : ""}`}
      style={style}
    >
      {children}
    </div>
  );
}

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
  mono,
  style,
}: {
  value: string;
  onChange: (v: string) => void;
  placeholder?: string;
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

function appliesSummary(at: AppliesTo): string {
  const parts: string[] = [];
  if (at.platforms.length) parts.push(`p:${at.platforms.join(",")}`);
  if (at.groups.length) parts.push(`g:${at.groups.join(",")}`);
  if (at.models.length) parts.push(`m:${at.models.join(",")}`);
  return parts.join(" ");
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
  return (
    <div style={{ display: "flex", gap: 6, flexWrap: "wrap", alignItems: "center" }}>
      <Select value={node.target} onValueChange={(v) => onChange({ ...node, target: v as typeof node.target, field: "" })}>
        <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 140, flexShrink: 0 }}><SelectValue /></SelectTrigger>
        <SelectContent>
          {TARGETS.map((x) => (
            <SelectItem key={x} value={x}>{conditionsTargetLabel(t, x)}</SelectItem>
          ))}
        </SelectContent>
      </Select>
      {(node.target === "request_body" || node.target === "response_body" || node.target === "request_headers" || node.target === "response_headers") && (
        <div style={{ flex: "1 1 100px", minWidth: 100 }}>
          <AutoTextarea
            mono
            placeholder={t("middleware.fieldHint", "Field (empty = whole / JSON path / header name)")}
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
      <div style={{ flex: "2 1 160px", minWidth: 160 }}>
        <AutoTextarea
          mono
          placeholder={t("middleware.pattern", "Pattern / Target")}
          value={node.pattern}
          onChange={(v) => onChange({ ...node, pattern: v })}
        />
      </div>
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
      {onRemove && (
        <Button variant="ghost" onClick={onRemove} title={removeLabel ?? t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
          <IconClose size={12} />
        </Button>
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
    <div
      style={{
        border: "1px solid var(--border)",
        borderRadius: "var(--radius-sm)",
        padding: 8,
        display: "flex",
        flexDirection: "column",
        gap: 6,
        marginLeft: depth * 12,
        background: "var(--bg-glass)",
      }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
        <Select value={node.kind} onValueChange={(v) => setKind(v as "all" | "any" | "not")}>
          <SelectTrigger style={{ fontSize: F.hint, width: "auto", minWidth: 92, flexShrink: 0 }}><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t("middleware.node.all", "AND (all match)")}</SelectItem>
            <SelectItem value="any">{t("middleware.node.any", "OR (any match)")}</SelectItem>
            <SelectItem value="not">{t("middleware.node.not", "NOT (negate)")}</SelectItem>
          </SelectContent>
        </Select>
        <div style={{ flex: 1 }} />
        {!isNot && (
          <>
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => addChild(true)}>
              + {t("middleware.addLeaf", "Condition")}
            </Button>
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => addChild(false)}>
              + {t("middleware.addGroup", "Subgroup")}
            </Button>
          </>
        )}
        {onRemove && (
          <Button variant="ghost" onClick={onRemove} title={removeLabel ?? t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
            <IconClose size={12} />
          </Button>
        )}
      </div>
      {children.map((c, i) => (
        <ConditionNodeEditor key={i} node={c} onChange={(n) => setChild(i, n)} onRemove={isNot ? undefined : () => removeChild(i)} depth={depth + 1} />
      ))}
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
        <div key={i} style={{ border: "1px solid var(--border)", borderRadius: "var(--radius-sm)", padding: 8, display: "flex", flexDirection: "column", gap: 6, background: "var(--bg-glass)" }}>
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
            <div style={{ flex: 1 }} />
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => move(i, -1)} disabled={i === 0}>↑</Button>
            <Button variant="ghost" style={{ fontSize: 14 }} onClick={() => move(i, 1)} disabled={i === steps.length - 1}>↓</Button>
            <Button variant="ghost" onClick={() => remove(i)} title={t("action.delete", "Delete")} style={{ color: "var(--text-tertiary)" }}>
              <IconClose size={12} />
            </Button>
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
        {/* 口径提示（评审 F5）：预算闸门的花费聚合按上游实际模型名统计，两侧必须填同一个名字。 */}
        <span style={{ fontSize: F.hint, color: "var(--text-tertiary)" }}>
          {t(
            "middleware.appliesModelsHint",
            "Use the upstream model name (the one after model remapping, if configured). Budget gates aggregate spend by this name.",
          )}
        </span>
      </label>
    </div>
  );
}

// ── 规则编辑表单（卡片树 / DSL 双模式，票 04 + 05）──

interface RuleFormProps {
  rule?: MiddlewareRule;
  onSave: (draft: CreateMiddlewareRule) => Promise<void>;
  onCancel: () => void;
}

export function RuleForm({ rule, onSave, onCancel }: RuleFormProps) {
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
    <div style={{ display: "flex", flexDirection: "column", gap: S.gap }}>
      <div style={{ display: "flex", flexDirection: "column", gap: S.gap }}>
      <Input
        style={{ fontSize: F.body }}
        placeholder={t("middleware.name", "Rule Name")}
        value={name}
        onChange={(e) => setName(e.target.value)}
      />
      <Input
        style={{ fontSize: F.hint }}
        placeholder={t("middleware.description", "Description (optional)")}
        value={description}
        onChange={(e) => setDescription(e.target.value)}
      />

      {/* 条件区：卡片树 / DSL 双模式 */}
      <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.conditions", "Conditions")}
        </span>
        <div style={{ flex: 1 }} />
        {mode === "cards" ? (
          <Button variant="ghost" style={{ fontSize: 14 }} onClick={switchToDsl}>
            {t("middleware.toDsl", "DSL source")}
          </Button>
        ) : (
          <Button variant="ghost" style={{ fontSize: 14 }} onClick={switchToCards} disabled={!!dslError}>
            {t("middleware.toCards", "Card mode")}
          </Button>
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
            style={{
              fontFamily: '"SF Mono", "Fira Code", monospace',
              fontSize: 14,
              lineHeight: 1.6,
              minHeight: 120,
              resize: "vertical",
              whiteSpace: "pre",
            }}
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
          <div style={{ fontSize: 14, color: "var(--text-tertiary)" }}>
            {t("middleware.dslHint", 'Syntax: ALL(...)/ANY(...)/NOT(...)/leaf, leaf = target[.field] contains|regex|exact "pattern" [checksum luhn|iban|cn_id]')}
          </div>
          {dslError && (
            <div style={{ fontSize: 14, color: "var(--color-danger)", wordBreak: "break-all" }}>{dslError}</div>
          )}
        </label>
      )}
      {phaseError && (
        <div style={{ fontSize: 14, color: "var(--color-danger)" }}>{phaseError}</div>
      )}

      {/* 动作链 */}
      <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
        {t("middleware.actions", "Actions (run in order; stop after block/classify)")}
      </span>
      <ActionChainEditor steps={actions} onChange={setActions} />

      {/* applies_to */}
      <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
        {t("middleware.appliesTo", "Applies to (each empty = unrestricted; multiple values = any match)")}
      </span>
      <AppliesToEditor value={applies} onChange={setApplies} />

      <label style={{ display: "flex", flexDirection: "column", gap: 4, width: 120 }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.priority", "Priority")}
        </span>
        <Input
          type="number"
          style={{ fontSize: F.hint }}
          value={priority}
          onChange={(e) => setPriority(Number(e.target.value) || 0)}
        />
      </label>

      <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
        <span style={{ fontSize: F.hint, color: "var(--text-secondary)" }}>
          {t("middleware.enabled", "Enabled")}
        </span>
        <Switch checked={enabled} onCheckedChange={setEnabled} />
      </div>
      </div>

      {saveError && (
        <div style={{ fontSize: 14, color: "var(--color-danger)", wordBreak: "break-all" }}>{saveError}</div>
      )}

      <div style={{ display: "flex", justifyContent: "flex-end", gap: 8 }}>
        <Button variant="outline" style={{ fontSize: F.hint }} onClick={onCancel} disabled={saving}>
          {t("action.cancel", "Cancel")}
        </Button>
        <Button
          variant="default"
          className="ripple"
          style={{ fontSize: F.hint }}
          onClick={(e) => { makeRipple(e); handleSave(); }}
          disabled={saving || !name || !!phaseError || (mode === "dsl" && !!dslError)}
        >
          {t("action.save", "Save")}
        </Button>
      </div>
    </div>
  );
}

/** 规则编辑弹窗：表单从「页面最底部内嵌」改为独立 modal（Radix Portal → document.body，
 *  满足 modal 居中规则；祖先的 backdrop-filter 不再把 fixed 拉回 page 内）。 */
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
      <DialogContent
        className="glass-surface"
        style={{
          padding: 20,
          maxWidth: 720,
          width: "min(92vw, 720px)",
          maxHeight: "86vh",
          overflowY: "auto",
          borderRadius: "var(--radius-lg)",
          gap: 12,
        }}
      >
        <DialogHeader>
          <DialogTitle style={{ fontSize: F.label, fontWeight: 600 }}>{title}</DialogTitle>
        </DialogHeader>
        <RuleForm {...formProps} />
      </DialogContent>
    </Dialog>
  );
}

// ── 单条规则行 ──

interface RuleRowProps {
  rule: MiddlewareRule;
  budget?: MiddlewareBudgetStatus;
  onEdit: (rule: MiddlewareRule) => void;
  onToggle: (rule: MiddlewareRule) => void;
  onDelete: (id: number) => void;
  onReset: (id: number) => void;
}

function RuleRow({ rule, budget, onEdit, onToggle, onDelete, onReset }: RuleRowProps) {
  useDisplayCurrency();
  const { t } = useTranslation();
  return (
    <div
      style={{
        display: "flex",
        gap: 10,
        alignItems: "center",
        padding: "10px 14px",
        borderRadius: "var(--radius-sm)",
        background: "var(--bg-glass)",
        border: rule.failed ? "1px solid var(--color-danger)" : "1px solid var(--border)",
        opacity: rule.enabled ? 1 : 0.55,
      }}
    >
      <div style={{ flex: 1, minWidth: 0 }}>
        <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
          <span style={{ fontSize: F.hint, fontWeight: 600 }}>{rule.name}</span>
          {rule.is_builtin && (
            <span className="badge badge-accent" style={{ fontSize: 14 }}>
              {t("middleware.builtin", "Built-in")}
            </span>
          )}
          {rule.is_builtin && rule.user_modified && (
            <span
              className="badge"
              style={{ fontSize: 14, color: "var(--color-warning)" }}
              title={t("middleware.modifiedHint", "Your changes are in effect; restoring re-enables automatic built-in default updates on upgrade")}
            >
              {t("middleware.modified", "Modified")}
            </span>
          )}
          {rule.failed && (
            <span className="badge" style={{ fontSize: 14, color: "var(--color-danger)" }}>
              {t("middleware.failed", "Failed")}
            </span>
          )}
          <span className="badge" style={{ fontSize: 14 }}>
            {actionsSummary(t, rule.actions)}
          </span>
          {hasReversible(rule.actions) && (
            <span
              data-testid="rule-reversible-badge"
              className="badge"
              style={{ fontSize: 14 }}
              title={t("middleware.maskReversibleHint", "Matched text is sent upstream as a placeholder and restored automatically in the response")}
            >
              {t("middleware.reversible", "Reversible")}
            </span>
          )}
          {hasObserve(rule.actions) && (
            <span
              className="badge"
              style={{ fontSize: 14, color: "var(--color-warning)" }}
              title={t("middleware.observeHint", "When on, a match no longer blocks: the request is forwarded and billed as usual and only recorded in the log, so you can check whether the rule misfires.")}
            >
              {t("middleware.observe", "Observe mode")}
            </span>
          )}
          {!!appliesSummary(rule.applies_to) && (
            <span className="badge" style={{ fontSize: 14 }}>
              {appliesSummary(rule.applies_to)}
            </span>
          )}
        </div>
        {!rule.failed && (
          <div
            style={{
              fontSize: 14,
              color: "var(--text-tertiary)",
              marginTop: 3,
              fontFamily: '"SF Mono", "Fira Code", monospace',
              // 条件全文照列，不截断成省略号（长条件正是需要看清的那种）
              whiteSpace: "pre-wrap",
              wordBreak: "break-all",
            }}
          >
            {conditionsSummary(rule.conditions)}
          </div>
        )}
        {budget && (
          <div style={{ marginTop: 4, display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
            {/* 本自然月已用 / 上限进度条：超限变红，剩余额度紧随其后 */}
            <div
              style={{
                position: "relative",
                flex: "1 1 120px",
                minWidth: 100,
                maxWidth: 220,
                height: 4,
                borderRadius: 2,
                background: "var(--border)",
                overflow: "hidden",
              }}
            >
              <div
                style={{
                  width: `${Math.min(100, (budget.spent_usd / budget.budget_usd) * 100)}%`,
                  height: "100%",
                  background: budget.remaining_usd <= 0 ? "var(--color-danger)" : "var(--color-accent)",
                }}
              />
            </div>
            <span data-testid="budget-used" style={{ fontSize: 14, color: "var(--text-tertiary)" }}>
              {t("middleware.budgetUsed", "Used this month")} {formatMoney(budget.spent_usd)} /{" "}
              {formatMoney(budget.budget_usd)}
            </span>
            <span
              data-testid="budget-remaining"
              style={{
                fontSize: 14,
                color: budget.remaining_usd <= 0 ? "var(--color-danger)" : "var(--text-tertiary)",
              }}
            >
              {budget.remaining_usd <= 0
                ? t("middleware.budgetExceeded", "Budget exceeded — requests rejected")
                : `${t("middleware.budgetRemaining", "Remaining")} ${formatMoney(budget.remaining_usd)}`}
            </span>
          </div>
        )}
      </div>

      <Switch
        checked={rule.enabled}
        onCheckedChange={() => onToggle(rule)}
        title={t("middleware.enabled", "Enabled")}
      />

      {/* 内置规则已修改时提供还原默认；Failed 规则（含内置残留）只可删除 */}
      {!rule.is_plugin && !rule.failed && (
        <Button variant="ghost" onClick={() => onEdit(rule)} title={t("action.edit", "Edit")}>
          <IconEdit size={14} />
        </Button>
      )}
      {!rule.is_plugin && rule.is_builtin && rule.user_modified && !rule.failed && (
        <Button
          variant="ghost"
          onClick={() => onReset(rule.id)}
          title={t("middleware.resetBuiltin", "Restore default")}
          style={{ color: "var(--text-tertiary)" }}
        >
          <IconRotateCcw size={14} />
        </Button>
      )}
      {!rule.is_plugin && (!rule.is_builtin || rule.failed) ? (
        <Button
          variant="ghost"
          onClick={() => onDelete(rule.id)}
          title={t("action.delete", "Delete")}
          style={{ color: "var(--text-tertiary)" }}
        >
          <IconClose size={14} />
        </Button>
      ) : null}
    </div>
  );
}

// ── 规则面板（全局唯一入口：规则限定平台 / 分组一律经表单里的「应用范围」）──

export function MiddlewareRulesPanel() {
  const { t } = useTranslation();
  const [rules, setRules] = useState<MiddlewareRule[]>([]);
  // 预算闸门规则的本月已用 / 剩余（rule_id → 状态）。无 budget_gate 规则时为空 Map。
  const [budgets, setBudgets] = useState<Map<number, MiddlewareBudgetStatus>>(new Map());
  const [loading, setLoading] = useState(true);
  const [showForm, setShowForm] = useState(false);
  const [editingRule, setEditingRule] = useState<MiddlewareRule | undefined>(undefined);
  const [error, setError] = useState("");

  // silent=true：写操作（启停 / 删除 / 保存）后的刷新。不置 loading，否则整张规则列表
  // 被「加载中」占位替换一帧，改一条规则的体感变成整页重来。首屏加载才需要 loading。
  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const all = await middlewareApi.listRules();
      setRules(all || []);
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

  const openCreate = () => {
    setEditingRule(undefined);
    setShowForm(true);
  };

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
      <div style={{ fontSize: F.hint, color: "var(--text-tertiary)" }}>
        {t("middleware.globalRulesHint", "Global rules apply to all groups/platforms and can be overridden by group/platform-level rules (nearest wins)")}
      </div>

      {loading ? (
        <div className="text-secondary" style={{ fontSize: F.hint, padding: 8 }}>
          {t("status.loading", "Loading...")}
        </div>
      ) : (
        <div style={{ display: "flex", flexDirection: "column", gap: 6 }}>
          {rules.length === 0 && (
            <div className="text-tertiary" style={{ fontSize: F.hint, padding: 8 }}>
              {t("middleware.noRules", "No rules yet")}
            </div>
          )}
          {rules.map((rule) => (
            <RuleRow
              key={rule.id}
              rule={rule}
              budget={budgets.get(rule.id)}
              onEdit={openEdit}
              onToggle={handleToggle}
              onDelete={handleDelete}
              onReset={handleReset}
            />
          ))}
        </div>
      )}

      <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
        <Button variant="ghost" style={{ fontSize: F.hint }} onClick={openCreate}>
          + {t("middleware.addRule", "Add Rule")}
        </Button>
      </div>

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
      />

      {error && (
        <div className="toast" style={{ fontSize: 14, wordBreak: "break-all" }}>
          {error}
        </div>
      )}
    </div>
  );
}

// ── 中间件设置 tab（总开关 + 全局规则列表）──

export function MiddlewareSettingsTab() {
  const [tab, setTab] = useState<"rules" | "records">("rules");
  const { t } = useTranslation();
  const [settings, setSettings] = useState<MiddlewareSettings>({ enabled: true });
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    (async () => {
      try {
        const s = await middlewareApi.getSettings();
        setSettings(s);
      } catch (e) {
        console.error("get middleware settings failed", e);
        setSettings({ enabled: true });
      } finally {
        setLoading(false);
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

  if (loading) {
    return (
      <div className="text-secondary" style={{ padding: 20 }}>
        {t("status.loading", "Loading...")}
      </div>
    );
  }

  return (
    <div style={{ display: "flex", flexDirection: "column", gap: 20 }}>
      <div role="tablist" style={{ display: "flex", gap: 12 }}>
        <button type="button" role="tab" aria-selected={tab === "rules"} onClick={() => setTab("rules")}>{t("middleware.globalRules", "Global Rules")}</button>
        <button type="button" role="tab" aria-selected={tab === "records"} onClick={() => setTab("records")}>{t("middleware.records.title", "Redaction records")}</button>
      </div>
      {tab === "records" ? <MiddlewareRedactionRecords /> : <>
      {/* 总开关（默认 ON） */}
      <MwSectionCard
        staggerMs={0}
        style={{ padding: "16px 20px", display: "flex", justifyContent: "space-between", alignItems: "center" }}
      >
        <div>
          <div style={{ fontSize: 14, fontWeight: 600 }}>{t("middleware.masterToggle", "Middleware Master Switch")}</div>
          <div className="text-secondary" style={{ fontSize: 14, marginTop: 2 }}>
            {t("middleware.masterToggleDesc", "When off, all rules are bypassed; requests/responses skip middleware processing")}
          </div>
        </div>
        <Switch checked={settings.enabled} onCheckedChange={toggleMaster} />
      </MwSectionCard>

      {/* 规则列表 */}
      <MwSectionCard
        staggerMs={60}
        style={{ padding: "16px 20px", display: "flex", flexDirection: "column", gap: 12, opacity: settings.enabled ? 1 : 0.55 }}
      >
        <div style={{ fontSize: 14, fontWeight: 600 }}>{t("middleware.globalRules", "Global Rules")}</div>
        <MiddlewareRulesPanel />
      </MwSectionCard>

      {error && (
        <div className="toast" style={{ fontSize: 14, wordBreak: "break-all" }}>
          {error}
        </div>
      )}
      </>}
    </div>
  );
}
