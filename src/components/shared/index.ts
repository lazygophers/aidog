import { createElement, lazy, Suspense } from "react";
import type { JsonCodeEditorProps } from "./JsonCodeEditor";
// ── shared 通用展示组件 barrel ──
// 供三页（Platforms / Groups / Stats）统一 import。

export { CopyButton, type CopyButtonProps } from "./CopyButton";
export { CompactCard, type CompactCardProps } from "./CompactCard";
export { FilterDropdown, type FilterDropdownProps } from "./FilterDropdown";
export { StatChip, type StatChipProps } from "./StatChip";
export { BalanceBar, type BalanceBarProps } from "./BalanceBar";
export { useCountUp } from "./useCountUp";
export {
  TestResultBody,
  type TestResultBodyProps,
  parseTestBody,
  type ParsedTestBody,
} from "./TestResultBody";
export {
  type ColorLevel,
  levelColor,
  levelBg,
  successRateLevel,
  errorRateLevel,
  costLevel,
  successRateColor,
} from "./colorScale";
export {
  type UsageLevelStr,
  usageLevelToColor,
  cycleMsForTier,
  codingPaceDelta,
  colorFromPaceDelta,
  codingTierLevel,
  balanceColorLevel,
} from "./usageColor";
export { stableStringify } from "./stableStringify";
export { SectionTabs, type SectionTab } from "./SectionTabs";
export { ModelPriceTag } from "./ModelPriceTag";
// CodeMirror 体积大：动态加载，不随入口 chunk。8 个使用处仍从本桶导入，渲染前由 Suspense 占位。
export type { JsonCodeEditorProps } from "./JsonCodeEditor";
const LazyJsonCodeEditor = lazy(() => import("./JsonCodeEditor").then((m) => ({ default: m.JsonCodeEditor })));
export function JsonCodeEditor(props: JsonCodeEditorProps) {
  const holder = createElement("div", { style: props.fill ? { height: "100%" } : { minHeight: props.minHeight ?? 140 }, "data-testid": "json-editor-loading" });
  return createElement(Suspense, { fallback: holder }, createElement(LazyJsonCodeEditor, props));
}
export { PiUnsupportedNote } from "./PiUnsupportedNote";
export { useReveal, useInView, useCounter, makeRipple } from "../../utils/motion";
