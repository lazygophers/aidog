// 设置 15 页共用外观件（J3 设置稿）：整页一张底的外壳、页内二级导航、页头、区块、行式表单。样式见 st.css。
import { createContext, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Check, Info, Search } from "lucide-react";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { BASE_NAV } from "../../navItems";
import { useWorkbenchPlugins } from "../../utils/workbenchPlugins";
import { Ico, Seg } from "../stats/insight";
import "../stats/insight.css";
import "./st.css";

const ShellCtx = createContext<{ eyebrow: string }>({ eyebrow: "" });

export interface StAnchor { id: string; title: string }

function settingsChildren(enabled: boolean) {
  return (BASE_NAV.find((n) => n.id === "settings")?.children ?? []).filter(
    (child) => enabled || child.id !== "settings/client_usage",
  );
}

/** 设置外壳：左侧二级导航（搜索 + 总览 + 四个小标题 + 当前页锚点）+ 右侧内容列。 */
export function StShell({ tab, onNavigate, children }: { tab: string; onNavigate?: (id: string) => void; children: ReactNode }) {
  const { t } = useTranslation();
  const mainRef = useRef<HTMLDivElement>(null);
  const navRef = useRef<HTMLElement>(null);
  const [anchors, setAnchors] = useState<StAnchor[]>([]);
  const [active, setActive] = useState("");
  const [q, setQ] = useState("");
  // 用户手动切换过的组；没切换过的组：当前页所在组展开，其余折叠。
  const [toggled, setToggled] = useState<Record<string, boolean>>({});
  const [{ client_usage }] = useWorkbenchPlugins("client_usage");
  const kids = useMemo(() => settingsChildren(client_usage !== false), [client_usage]);
  const cur = kids.find((c) => c.id === `settings/${tab}`);
  const eyebrow = cur ? `${t("nav.settings")} · ${t(cur.group)}` : t("nav.section.settingsAbout");

  // 内容里的 [data-st-sec] 即锚点来源：各页只管渲染 StSec，导航自己扫描，不另写清单。
  useEffect(() => {
    const root = mainRef.current;
    if (!root) return;
    const scan = () => {
      const next = Array.from(root.querySelectorAll<HTMLElement>("[data-st-sec]")).map((el) => ({ id: el.dataset.stSec ?? "", title: el.dataset.stTitle ?? "" })).filter((a) => a.id && a.title);
      setAnchors((prev) => (prev.length === next.length && prev.every((p, i) => p.id === next[i].id && p.title === next[i].title) ? prev : next));
    };
    scan();
    const mo = new MutationObserver(scan);
    mo.observe(root, { childList: true, subtree: true });
    return () => mo.disconnect();
  }, [tab]);

  // 滚动联动：取视口顶部以上最后一个区块为当前锚点。
  useEffect(() => {
    const root = mainRef.current;
    if (!root) return;
    let sp: HTMLElement | null = root.parentElement;
    while (sp && !/(auto|scroll)/.test(getComputedStyle(sp).overflowY)) sp = sp.parentElement;
    const scroller: HTMLElement | Window = sp ?? window;
    const onScroll = () => {
      const top = sp ? sp.getBoundingClientRect().top : 0;
      let id = "";
      for (const el of Array.from(root.querySelectorAll<HTMLElement>("[data-st-sec]"))) {
        if (el.getBoundingClientRect().top - top <= 96) id = el.dataset.stSec ?? "";
      }
      setActive(id);
    };
    onScroll();
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => scroller.removeEventListener("scroll", onScroll);
  }, [tab, anchors]);

  // 窄窗下导航是横向滚动条：把当前页条目滚到条中间；竖排时没有横向溢出，不动。
  useEffect(() => {
    const nav = navRef.current;
    const on = nav?.querySelector<HTMLElement>(".ni.on");
    if (!nav || !on || nav.scrollWidth <= nav.clientWidth) return;
    const n = nav.getBoundingClientRect(), r = on.getBoundingClientRect();
    nav.scrollLeft += r.left + r.width / 2 - (n.left + n.width / 2);
  }, [tab]);

  const jump = (id: string) => {
    const el = mainRef.current?.querySelector<HTMLElement>(`[data-st-sec="${id}"]`);
    el?.scrollIntoView?.({ block: "start", behavior: "smooth" });
    setActive(id);
  };

  const needle = q.trim().toLowerCase();
  const groups: { key: string; items: typeof kids }[] = [];
  for (const c of kids) {
    if (needle && !t(c.labelKey).toLowerCase().includes(needle)) continue;
    const last = groups[groups.length - 1];
    if (last && last.key === c.group) last.items.push(c);
    else groups.push({ key: c.group, items: [c] });
  }

  const isOpen = (key: string) => !!needle || (toggled[key] ?? (cur?.group === key));

  return (
    <ShellCtx.Provider value={{ eyebrow }}>
      <div className="st-sheet" data-testid="st-sheet">
        <aside className="st-navcol">
        <nav ref={navRef} className="st-nav" aria-label={t("nav.settings")} data-testid="st-nav">
          <label className="qs">
            <Search size={14} aria-hidden />
            <input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t("st.searchPlaceholder", "Search settings…")} aria-label={t("st.searchPlaceholder", "Search settings…")} data-testid="st-nav-search" />
          </label>
          {!needle && (
            <button type="button" className={`ni${tab === "overview" ? " on" : ""}`} data-state={tab === "overview" ? "on" : "off"} onClick={() => onNavigate?.("settings")} data-testid="st-nav-overview">{t("st.overview", "Overview")}</button>
          )}
          {groups.length === 0 && <div className="none">{t("st.noMatch", "No matching settings page")}</div>}
          {groups.map((g) => (
            <div key={g.key}>
              <button type="button" className="gl" aria-expanded={isOpen(g.key)} data-state={isOpen(g.key) ? "open" : "closed"} data-testid={`st-grp-${g.key}`} onClick={() => setToggled((p) => ({ ...p, [g.key]: !isOpen(g.key) }))}>{t(g.key)}</button>
              <div className="gb" hidden={!isOpen(g.key)}>
              {g.items.map((c) => {
                const on = c.id === `settings/${tab}`;
                return (
                  <div key={c.id}>
                    <button type="button" className={`ni${on ? " on" : ""}`} data-state={on ? "on" : "off"} onClick={() => onNavigate?.(c.id)} data-testid={`st-nav-${c.id.slice(9)}`}>{t(c.labelKey)}</button>
                    {on && anchors.length > 0 && (
                      <div className="anc">
                        {anchors.map((a) => (
                          <a key={a.id} className={active === a.id ? "on" : ""} data-state={active === a.id ? "on" : "off"} data-testid={`st-anc-${a.id}`} onClick={() => jump(a.id)} role="link" tabIndex={0} onKeyDown={(e) => { if (e.key === "Enter") jump(a.id); }}>{a.title}</a>
                        ))}
                      </div>
                    )}
                  </div>
                );
              })}
              </div>
            </div>
          ))}
        </nav>
        </aside>
        <div className="st-main" ref={mainRef}>
          <div className="st-w">{children}</div>
        </div>
      </div>
    </ShellCtx.Provider>
  );
}

/** 页头：小标题（设置 · 分组）、大标题、说明、右侧操作（含保存状态）。 */
export function StPageHead({ title, sub, acts, saved, dirtyLabel, testId, eyebrow: eyebrowOverride }: { title: ReactNode; sub?: ReactNode; acts?: ReactNode; saved?: ReactNode | false; dirtyLabel?: ReactNode; testId?: string; eyebrow?: ReactNode }) {
  const { t } = useTranslation();
  const ctx = useContext(ShellCtx);
  const eyebrow = eyebrowOverride ?? ctx.eyebrow;
  return (
    <div className="st-pgh" data-testid={testId}>
      <div>
        <div className="st-eyebrow">{eyebrow}</div>
        <h1>{title}</h1>
        {sub != null && <div className="sub">{sub}</div>}
      </div>
      <div className="acts">
        {dirtyLabel != null ? (
          <span className="st-sv d">{dirtyLabel}</span>
        ) : saved === false ? null : (
          <span className="st-sv" data-testid="st-saved"><Check size={14} aria-hidden />{saved ?? t("st.autoSaved", "Saved automatically")}</span>
        )}
        {acts}
      </div>
    </div>
  );
}

/** 区块：标题 + 说明 + 右侧操作；data-st-sec 供二级导航扫描成锚点。 */
export function StSec({ id, title, sub, right, first, children, testId, extra }: { id: string; title: ReactNode; sub?: ReactNode; right?: ReactNode; first?: boolean; children?: ReactNode; testId?: string; extra?: Record<string, string | number> }) {
  return (
    <section className={`st-ss${first ? " first" : ""}`} data-st-sec={id} data-st-title={typeof title === "string" ? title : undefined} id={`st-${id}`} data-testid={testId} {...extra}>
      <div className="st-sh2">
        <div>
          <h2>{title}</h2>
          {sub != null && <p>{sub}</p>}
        </div>
        {right != null && <div className="rt">{right}</div>}
      </div>
      {children}
    </section>
  );
}

/** 一行：左标题 + 说明，右控件。 */
export function StRow({ title, desc, children, top, full, testId, children2, extra }: { title: ReactNode; desc?: ReactNode; children?: ReactNode; top?: boolean; full?: boolean; testId?: string; children2?: ReactNode; extra?: Record<string, string | number> }) {
  return (
    <div className={`st-sr${top ? " top" : ""}${full ? " full" : ""}`} data-testid={testId} {...extra}>
      <div className="l">
        <b>{title}</b>
        {desc != null && <small>{desc}</small>}
        {children2}
      </div>
      {children != null && <div className="c">{children}</div>}
    </div>
  );
}

export function StNote({ kind = "w", children, testId }: { kind?: "w" | "i" | "g" | "e"; children: ReactNode; testId?: string }) {
  return (
    <div className={`st-note${kind === "w" ? "" : " " + kind}`} role={kind === "e" ? "alert" : undefined} data-testid={testId}>
      <Info aria-hidden />
      <div>{children}</div>
    </div>
  );
}

export function StTag({ kind, mono, children, title, testId }: { kind?: "ok" | "w" | "e" | "b"; mono?: boolean; children: ReactNode; title?: string; testId?: string }) {
  return <span className={`st-tg${kind ? " " + kind : ""}${mono ? " mono" : ""}`} title={title} data-testid={testId}>{children}</span>;
}

export interface StBigItem { key: string; label: ReactNode; value: ReactNode; unit?: ReactNode; small?: boolean; testId?: string }
/** 四格读数条（上下细线分隔）。 */
export function StBig({ items, testId }: { items: StBigItem[]; testId?: string }) {
  return (
    <div className="st-big" data-testid={testId}>
      {items.map((it) => (
        <div key={it.key} data-testid={it.testId}>
          <small>{it.label}</small>
          <div className={`v num${it.small ? " sm" : ""}`}>{it.value}{it.unit != null && <u>{it.unit}</u>}</div>
        </div>
      ))}
    </div>
  );
}

/** 设置页的分段控件：与洞察页共用 Seg（样式 .ins-seg）。 */
export function StSeg<T extends string>({ value, options, onChange, label }: { value: T; options: { id: T; label: ReactNode; testId?: string }[]; onChange: (v: T) => void; label?: string }) {
  return <Seg value={value} options={options} onChange={onChange} label={label} />;
}

/** 推荐值胶囊：琥珀底，写在控件左侧（如「推荐: 开」）。 */
export function StRec({ children, testId }: { children: ReactNode; testId?: string }) {
  return <span className="st-rec" data-testid={testId}>{children}</span>;
}

/** 数字输入 + 小号单位（如「30 天」）。 */
export function StUnit({ children }: { children: ReactNode }) {
  return <span className="st-unit">{children}</span>;
}

export function StField({ label, hint, wide, children }: { label: ReactNode; hint?: ReactNode; wide?: boolean; children: ReactNode }) {
  return (
    <div className={`st-ff${wide ? " w" : ""}`}>
      <label>{label}</label>
      {children}
      {hint != null && <span className="hint">{hint}</span>}
    </div>
  );
}

export interface StMenuItem { key: string; label: ReactNode; title?: ReactNode; content?: ReactNode; onSelect?: () => void; danger?: boolean }

/**
 * 页头「…」更多菜单：设计稿没有的现有功能收在这里。带 content 的项在居中对话框里展示；
 * 其余项直接执行。onSelect 延后一帧（Radix 菜单关闭序列先例 GroupListItem）。
 */
export function StDialogMenu({ items, testId = "st-more" }: { items: StMenuItem[]; testId?: string }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  const [dlg, setDlg] = useState<string | null>(null);
  if (items.length === 0) return null;
  const cur = items.find((i) => i.key === dlg);
  return (
    <>
      <DropdownMenu open={open} onOpenChange={setOpen}>
        <DropdownMenuTrigger asChild>
          <button type="button" className="ins-btn g ic" aria-label={t("common.more", "More")} data-testid={testId}><Ico name="more" /></button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" style={{ minWidth: 190 }}>
          {items.map((it) => (
            <DropdownMenuItem
              key={it.key}
              data-testid={`${testId}-${it.key}`}
              onSelect={() => {
                setOpen(false);
                window.setTimeout(() => (it.content ? setDlg(it.key) : it.onSelect?.()), 0);
              }}
              style={it.danger ? { color: "var(--destructive)" } : undefined}
            >
              {it.label}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <Dialog open={cur != null} onOpenChange={(o) => { if (!o) setDlg(null); }}>
        <DialogContent style={{ maxWidth: 760, maxHeight: "86vh", overflow: "auto" }}>
          <DialogHeader>
            <DialogTitle>{cur?.title ?? cur?.label}</DialogTitle>
            <DialogDescription className="sr-only">{typeof cur?.label === "string" ? cur.label : ""}</DialogDescription>
          </DialogHeader>
          <div data-testid={`${testId}-dialog`}>{cur?.content}</div>
        </DialogContent>
      </Dialog>
    </>
  );
}
