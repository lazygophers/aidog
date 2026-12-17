// 洞察 6 页共用外观件（J3 观测稿）：页头、分段控件、读数条、分页。样式见 insight.css。
import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import "./insight.css";

const ICONS: Record<string, ReactNode> = {
  refresh: <path d="M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5" />,
  trash: <path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14M10 11v6M14 11v6" />,
  check: <path d="M5 12l5 5L20 7" />,
  checks: <path d="M2 13l4 4L14 8M9 16l1 1L21 6" />,
  gear: <><circle cx="12" cy="12" r="3" /><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M4.9 19.1L7 17M17 7l2.1-2.1" /></>,
  more: <><circle cx="5" cy="12" r="1.4" fill="currentColor" /><circle cx="12" cy="12" r="1.4" fill="currentColor" /><circle cx="19" cy="12" r="1.4" fill="currentColor" /></>,
  copy: <><rect x="9" y="9" width="11" height="11" rx="2" /><path d="M5 15V6a2 2 0 0 1 2-2h8" /></>,
  bolt: <path d="M13 2L4 14h7l-1 8 9-12h-7z" />,
  info: <><circle cx="12" cy="12" r="9" /><path d="M12 8h.01M11 12h1v5h1" /></>,
  close: <path d="M6 6l12 12M18 6L6 18" />,
  save: <path d="M5 4h11l3 3v13H5zM8 4v5h7M8 20v-6h8v6" />,
};

/** 页头 / 控件用 16px 线性图标。 */
export function Ico({ name, size = 16 }: { name: keyof typeof ICONS | string; size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" style={{ flex: "none" }}>
      {ICONS[name]}
    </svg>
  );
}

/** 页头操作按钮：16px 线性图标 + 文字（InsightHeader 图标插槽；icon 可省）。 */
export function HeadBtn({ icon, children, primary, danger, ...rest }: { icon?: string; children?: ReactNode; primary?: boolean; danger?: boolean } & Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, "className">) {
  return (
    <button type="button" className={`ins-btn${primary ? "" : danger ? " dg" : " g"}`} {...rest}>
      {icon && <Ico name={icon} />}{children}
    </button>
  );
}

export interface MoreItem { key: string; label: ReactNode; onSelect: () => void; testId?: string; danger?: boolean; separatorBefore?: boolean }

/** 页头「⋯」更多菜单：28px 方形 ⋯ 图标按钮；onSelect 延后一拍执行，避免与菜单关闭序列冲突（先例 GroupListItem）。 */
export function MoreMenu({ items, label, testId }: { items: MoreItem[]; label: string; testId?: string }) {
  if (items.length === 0) return null;
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button type="button" className="ins-btn g ic ins-more" aria-label={label} data-testid={testId}><Ico name="more" /></button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" style={{ minWidth: 190 }}>
        {items.map((it) => (
          <span key={it.key}>
            {it.separatorBefore && <DropdownMenuSeparator />}
            <DropdownMenuItem onSelect={() => { setTimeout(it.onSelect, 0); }} data-testid={it.testId} style={it.danger ? { color: "var(--err)" } : undefined}>{it.label}</DropdownMenuItem>
          </span>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function InsightPage({ testId, flat, children }: { testId?: string; flat?: boolean; children: ReactNode }) {
  return <div className={`ins${flat ? " ins-flat" : ""}`} data-testid={testId}>{children}</div>;
}

export function PageHead({ title, sub, children, titleTestId, subTestId }: { title: ReactNode; sub?: ReactNode; children?: ReactNode; titleTestId?: string; subTestId?: string }) {
  return (
    <div className="ins-hd">
      <div className="tt">
        <h1 data-testid={titleTestId}>{title}</h1>
        {sub != null && <div className="sub" data-testid={subTestId}>{sub}</div>}
      </div>
      <div className="sp" />
      {children != null && <div className="ctl">{children}</div>}
    </div>
  );
}

export interface SegOption<T extends string> { id: T; label: ReactNode; testId?: string }

/** 分段控件：role=tablist 时用 tab 语义（aria-selected），否则用 aria-pressed 的按钮组。 */
export function Seg<T extends string>({ value, options, onChange, label, tabs, testId }: {
  value: T; options: SegOption<T>[]; onChange: (v: T) => void; label?: string; tabs?: boolean; testId?: string;
}) {
  return (
    <div className="ins-seg" role={tabs ? "tablist" : "group"} aria-label={label} data-testid={testId} data-value={value}>
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          role={tabs ? "tab" : undefined}
          aria-selected={tabs ? value === o.id : undefined}
          aria-pressed={tabs ? undefined : value === o.id}
          data-state={value === o.id ? "active" : "inactive"}
          data-testid={o.testId}
          onClick={() => onChange(o.id)}
        >{o.label}</button>
      ))}
    </div>
  );
}

export interface Readout { key: string; label: ReactNode; value: ReactNode; unit?: ReactNode; delta?: ReactNode; deltaTitle?: string; deltaTone?: "up" | "dn" | "nt"; sub?: ReactNode; tone?: "er" | "wr"; display?: boolean; testId?: string; title?: string }

export function Readouts({ items, testId }: { items: Readout[]; testId?: string }) {
  return (
    <div className={`ins-ro${items.length <= 4 ? " n4" : ""}`} style={{ ["--n" as string]: items.length }} data-testid={testId}>
      {items.map((r) => (
        <div key={r.key} data-testid={r.testId} title={r.title}>
          <small>{r.label}</small>
          <div className={`v num${r.display ? " disp" : ""}${r.tone ? " " + r.tone : ""}`}>
            {r.value}{r.unit != null && <u>{r.unit}</u>}
            {r.delta != null && <i className={r.deltaTone === "dn" ? "dn" : r.deltaTone === "nt" ? "nt" : ""} title={r.deltaTitle}>{r.delta}</i>}
          </div>
          {r.sub != null && <span className="sb">{r.sub}</span>}
        </div>
      ))}
    </div>
  );
}

/** 宽表格外壳：窄窗横向滚动留在表内，页面不出现横向滚动条。 */
export function TableWrap({ children }: { children: ReactNode }) {
  return <div className="ins-tw">{children}</div>;
}

export function SectionHead({ title, hint, right }: { title: ReactNode; hint?: ReactNode; right?: ReactNode }) {
  return (
    <div className="ins-sh">
      <h2>{title}</h2>
      {hint != null && <small>{hint}</small>}
      {right != null && <span className="r">{right}</span>}
    </div>
  );
}

export function Tag({ tone, mono, children, title, testId }: { tone?: "ok" | "er" | "wr" | "bd"; mono?: boolean; children: ReactNode; title?: string; testId?: string }) {
  return <span className={`ins-tag${tone ? " " + tone : ""}${mono ? " mo" : ""}`} title={title} data-testid={testId}>{children}</span>;
}

/** 状态码胶囊：2xx 绿、429 琥珀、其余红；颜色之外带数字文本。 */
export function StatusCode({ code, label }: { code: number; label?: ReactNode }) {
  const cls = code >= 200 && code < 300 ? "" : code === 429 || code === 499 || code === 0 ? " w" : " e";
  return <span className={`ins-sc${cls}`}>{label ?? code}</span>;
}

export function ShareBar({ pct, color }: { pct: number; color: string }) {
  return (
    <span style={{ display: "inline-flex", alignItems: "center", gap: 8 }}>
      <span className="ins-bar" style={{ width: 90 }}><i style={{ width: `${Math.max(0, Math.min(100, pct))}%`, background: color }} /></span>
      <span className="num" style={{ color: "var(--muted-foreground)", minWidth: 36, textAlign: "end" }}>{pct.toFixed(0)}%</span>
    </span>
  );
}

export function Pager({ left, onPrev, onNext, prevDisabled, nextDisabled, prevLabel, nextLabel, middle, testIds }: {
  left?: ReactNode; middle?: ReactNode; onPrev: () => void; onNext: () => void; prevDisabled?: boolean; nextDisabled?: boolean; prevLabel: ReactNode; nextLabel: ReactNode; testIds?: { prev?: string; next?: string };
}) {
  return (
    <div className="ins-pgr">
      {left}
      <span className="sp" />
      <button type="button" disabled={prevDisabled} onClick={onPrev} data-testid={testIds?.prev}>{prevLabel}</button>
      {middle}
      <button type="button" disabled={nextDisabled} onClick={onNext} data-testid={testIds?.next}>{nextLabel}</button>
    </div>
  );
}

/** 读数拆成「数值 + 小号单位」：<1 万 = 千分位整数，K / M / B 分别保留 1 / 2 / 3 位。 */
export function compactParts(n: number): { value: string; unit?: string } {
  if (n >= 1_000_000_000) return { value: (n / 1_000_000_000).toFixed(3), unit: "B" };
  if (n >= 1_000_000) return { value: (n / 1_000_000).toFixed(2), unit: "M" };
  if (n >= 10_000) return { value: (n / 1_000).toFixed(1), unit: "K" };
  return { value: Math.round(n).toLocaleString("en-US") };
}

/** 窄柱状图（HTML 柱，随容器宽度伸缩）：Y 轴 0 / 中 / 最大，隔列 X 标签，末柱浅色表示当期未完。 */
export function MiniBars({ data, color, fmt, height = 150, testId }: { data: { label: string; value: number }[]; color: string; fmt: (n: number) => string; height?: number; testId?: string }) {
  const max = Math.max(...data.map((d) => d.value), 0);
  const mag = max <= 0 ? 1 : 10 ** Math.floor(Math.log10(max));
  const top = max <= 0 ? 1 : ([1, 1.5, 2, 3, 4, 5, 6, 8, 10].map((m) => m * mag).find((v) => v >= max) ?? 10 * mag);
  const step = Math.ceil(data.length / 8);
  return (
    <div className="ins-mb" data-testid={testId} style={{ ["--h" as string]: `${height}px` }}>
      <div className="y">{[top, top / 2, 0].map((v) => <span key={v} className="num">{fmt(v)}</span>)}</div>
      <div className="bars">
        {data.map((d, i) => (
          <div key={i} className="c" title={`${d.label}  ${fmt(d.value)}`}>
            <i style={{ height: `${(d.value / top) * 100}%`, background: color, opacity: i === data.length - 1 && data.length > 1 ? 0.55 : 1 }} />
            <small className="num">{i % step === 0 ? d.label : ""}</small>
          </div>
        ))}
      </div>
    </div>
  );
}

/** 视口固定浮层提示（列表类页面的失败 / 完成提示）：portal 到 body，fixed 底部居中，4 秒后自动收起。 */
export function FloatNotice({ message, tone = "err", onClose, testId = "float-notice" }: { message: string; tone?: "err" | "ok"; onClose: () => void; testId?: string }) {
  useEffect(() => {
    if (!message) return;
    const id = setTimeout(onClose, 4000);
    return () => clearTimeout(id);
  }, [message, onClose]);
  if (!message) return null;
  return createPortal(
    <div className={`ins-float ${tone}`} role={tone === "err" ? "alert" : "status"} data-testid={testId}>
      <span>{message}</span>
      <button type="button" aria-label="close" onClick={onClose}>×</button>
    </div>,
    document.body,
  );
}
