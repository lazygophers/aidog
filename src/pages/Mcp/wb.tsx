import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import "./wb.css";

/** 客户端缩写芯片（CC / CX / GM / OC）。on=已启用（实心点），off=空心点；supported=false 时置灰不可点。 */
export function AgentChip({ code, on, disabled, title, busy, onClick, testId }: {
  code: string; on: boolean; disabled?: boolean; title?: string; busy?: boolean; onClick?: () => void; testId?: string;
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
    ><i />{code}</button>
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

export interface MoreItem { key: string; label: ReactNode; onSelect: () => void; danger?: boolean; separatorBefore?: boolean; disabled?: boolean }

/** 页头「…」更多菜单：设计稿没有的现有功能收在这里。onSelect 延后一帧执行（Radix 菜单关闭序列先例 GroupListItem）。 */
export function MoreMenu({ items, testId = "more-menu" }: { items: MoreItem[]; testId?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  if (items.length === 0) return null;
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <button type="button" className="ins-btn g ic" aria-label={t("common.more", "More")} data-testid={testId}>…</button>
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
            >{it.label}</DropdownMenuItem>
          </span>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
