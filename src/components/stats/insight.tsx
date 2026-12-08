// 洞察 6 页共用外观件（J3 观测稿）：页头、分段控件、读数条、分页。样式见 insight.css。
import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";
import "./insight.css";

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
export function Seg<T extends string>({ value, options, onChange, label, tabs }: {
  value: T; options: SegOption<T>[]; onChange: (v: T) => void; label?: string; tabs?: boolean;
}) {
  return (
    <div className="ins-seg" role={tabs ? "tablist" : "group"} aria-label={label}>
      {options.map((o) => (
        <button
          key={o.id}
          type="button"
          role={tabs ? "tab" : undefined}
          aria-selected={tabs ? value === o.id : undefined}
          aria-pressed={tabs ? undefined : value === o.id}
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
      <h3>{title}</h3>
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
