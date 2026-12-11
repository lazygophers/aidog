import { useState, type ButtonHTMLAttributes, type ReactNode } from "react";
import { MoreHorizontal, Search, type LucideIcon } from "lucide-react";
import { useTranslation } from "react-i18next";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import "./wb.css";

/** 带放大镜图标的搜索框（设计稿筛选条右侧）。其余属性透传给 input。 */
export function SearchInput({ width = 260, className, ...rest }: React.InputHTMLAttributes<HTMLInputElement> & { width?: number }) {
  return (
    <label className="wb-search" style={{ width, maxWidth: "100%" }}>
      <Search aria-hidden size={16} strokeWidth={1.7} />
      <input {...rest} className={`ins-in${className ? " " + className : ""}`} />
    </label>
  );
}

/** 读数单位（中文「个 / 项 / 次 / 类」，其余语言留空不显示）。 */
export function useUnits() {
  const { t } = useTranslation();
  return { item: t("wb.unit.item", "") || undefined, entry: t("wb.unit.entry", "") || undefined, times: t("wb.unit.times", "") || undefined, kind: t("wb.unit.kind", "") || undefined };
}

/** 页头操作按钮：16px 线性图标 + 文字（设计稿）。primary = 黑底主按钮，缺省为描边。 */
export function HBtn({ icon: Icon, primary, children, ...rest }: ButtonHTMLAttributes<HTMLButtonElement> & { icon?: LucideIcon; primary?: boolean }) {
  return (
    <button type="button" {...rest} className={`ins-btn${primary ? "" : " g"}${rest.className ? " " + rest.className : ""}`}>
      {Icon && <Icon aria-hidden size={16} strokeWidth={1.7} />}
      {children}
    </button>
  );
}

/** 客户端芯片：icon 传 logo 图显示 logo，否则显示 code 缩写。on=已启用（实心点），off=空心点；supported=false 时置灰不可点。 */
export function AgentChip({ code, icon, on, disabled, title, busy, onClick, testId }: {
  code?: string; icon?: string; on: boolean; disabled?: boolean; title?: string; busy?: boolean; onClick?: () => void; testId?: string;
}) {
  return (
    <button
      type="button"
      className={`wb-chip ${on ? "on" : "off"}`}
      title={title}
      aria-pressed={on}
      disabled={disabled || busy || !onClick}
      onClick={onClick}
      data-testid={testId}
      data-state={on ? "on" : "off"}
    ><i />{icon ? <img src={icon} alt="" style={{ width: 14, height: 14, objectFit: "contain" }} /> : code}</button>
  );
}

const HUES = ["#5566EE", "#16A99A", "#EE8460", "#DDA21C", "#DB5A8B", "#3D97E0", "#8D6AE6"];
/** 名称首字母头像，渐变色按名称哈希取，保证同名同色。 */
export function Av({ name }: { name: string }) {
  let h = 0;
  for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0;
  const a = HUES[h % HUES.length];
  const b = HUES[(h >>> 3) % HUES.length];
  const letter = (name.trim()[0] ?? "?").toUpperCase();
  return <span className="wb-av" style={{ background: `linear-gradient(135deg,${a},${b})` }} aria-hidden>{letter}</span>;
}

export interface MoreItem { key: string; icon?: LucideIcon; label: ReactNode; onSelect: () => void; danger?: boolean; separatorBefore?: boolean; disabled?: boolean }

/** 页头「…」更多菜单：设计稿没有的现有功能收在这里。onSelect 延后一帧执行（Radix 菜单关闭序列先例 GroupListItem）。 */
export function MoreMenu({ items, testId = "more-menu" }: { items: MoreItem[]; testId?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  if (items.length === 0) return null;
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <button type="button" className="ins-btn g ic" aria-label={t("common.more", "More")} data-testid={testId}><MoreHorizontal aria-hidden size={16} strokeWidth={1.8} /></button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" style={{ minWidth: 190 }}>
        {items.map((it) => (
          <span key={it.key}>
            {it.separatorBefore && <DropdownMenuSeparator />}
            <DropdownMenuItem
              disabled={it.disabled}
              data-testid={`${testId}-${it.key}`}
              style={it.danger ? { color: "var(--err)" } : undefined}
              onSelect={() => { setTimeout(it.onSelect, 0); }}
            >{it.icon && <it.icon aria-hidden size={16} strokeWidth={1.7} />}{it.label}</DropdownMenuItem>
          </span>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
