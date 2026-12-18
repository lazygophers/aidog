// 视图切换过渡：浏览器支持 View Transitions 且未开「减弱动效」时用共享元素过渡，否则直接切换。
// source：被点击的卡片，过渡期间临时挂 view-transition-name，目标页根节点挂同名元素即形成「卡片 → 页面」变形。
import { flushSync } from "react-dom";

export const MORPH_NAME = "platform-morph";
export const LOG_MORPH = "log-morph";

type VtDoc = Document & { startViewTransition?: (cb: () => void) => unknown };

export function withViewTransition(update: () => void, source?: HTMLElement | null, name: string = MORPH_NAME): void {
  const doc = document as VtDoc;
  const reduce = typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;
  if (!doc.startViewTransition || reduce) { update(); return; }
  if (source) source.style.setProperty("view-transition-name", name);
  doc.startViewTransition(() => {
    flushSync(update);
    // 旧快照已截取；清掉名字避免与目标页同名冲突
    source?.style.removeProperty("view-transition-name");
  });
}
