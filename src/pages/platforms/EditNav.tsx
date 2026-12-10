// 平台编辑页的分区导航：左侧粘性导航随滚动高亮（IntersectionObserver），点击平滑滚到分区；样式见 pe.css。
import { useEffect, useState, type ReactNode } from "react";

export interface EditSection { id: string; label: string; desc?: string; /** 导航项右侧计数（如「1 条」「4/8」） */ count?: string }

const secDomId = (id: string) => `pe-sec-${id}`;

/** 粘顶标题栏高度（pe.css --pe-hh）+ 8px：观察线在标题栏下沿之下。 */
const LINE_OFFSET = 76;

/** 最近的真正在滚动的祖先（overflow 为 auto / scroll 且内容溢出）；中间层 overflow:auto 但随内容增高的不算。 */
function scrollParent(el: HTMLElement | null): HTMLElement | null {
  for (let p = el?.parentElement ?? null; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if ((o === "auto" || o === "scroll") && p.scrollHeight > p.clientHeight) return p;
  }
  return null;
}

/** 当前高亮分区：页面滚动容器内、标题栏下沿处有一条 2px 观察线，与它相交的分区即当前分区（分区首尾相接，同一时刻至多两个，取文档顺序靠后者）。 */
export function useActiveSection(ids: string[]): [string, (id: string) => void] {
  const [active, setActive] = useState(ids[0] ?? "");
  const [tick, setTick] = useState(0);
  const key = ids.join("|");
  useEffect(() => {
    const onResize = () => setTick((n) => n + 1);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  useEffect(() => {
    if (typeof IntersectionObserver === "undefined") return;
    const list = key.split("|");
    const first = document.getElementById(secDomId(list[0]));
    const root = scrollParent(first);
    // IntersectionObserver 的根矩形 = 滚动容器的内容区（不含 padding），观察线位置按内容区换算。
    const cs = root ? getComputedStyle(root) : null;
    const padT = cs ? parseFloat(cs.paddingTop) || 0 : 0;
    const padB = cs ? parseFloat(cs.paddingBottom) || 0 : 0;
    const contentH = (root ? root.clientHeight : window.innerHeight) - padT - padB;
    const lineTop = LINE_OFFSET - padT;
    const visible = new Set<string>();
    const io = new IntersectionObserver((entries) => {
      for (const e of entries) {
        const id = e.target.id.replace(/^pe-sec-/, "");
        if (e.isIntersecting) visible.add(id); else visible.delete(id);
      }
      const hit = [...list].reverse().find((id) => visible.has(id));
      if (hit) setActive(hit);
    }, { root, rootMargin: `-${lineTop}px 0px -${Math.max(0, contentH - lineTop - 2)}px 0px` });
    for (const id of list) {
      const el = document.getElementById(secDomId(id));
      if (el) io.observe(el);
    }
    return () => io.disconnect();
  }, [key, tick]);
  return [active, setActive];
}

/** 进入编辑页时把页面滚动容器回到顶部（从滚动过的列表进入，容器滚动位置会被带过来）。 */
export function useResetScrollOnMount() {
  useEffect(() => {
    const sp = scrollParent(document.querySelector<HTMLElement>(".pe"));
    if (sp) sp.scrollTop = 0;
  }, []);
}

export function EditNav({ sections, active, onSelect, label }: {
  sections: EditSection[]; active: string; onSelect: (id: string) => void; label: string;
}) {
  const go = (id: string) => {
    onSelect(id);
    document.getElementById(secDomId(id))?.scrollIntoView?.({ behavior: "smooth", block: "start" });
  };
  return (
    <nav className="pe-nav" aria-label={label} data-testid="pe-nav">
      {sections.map((s) => (
        <button key={s.id} type="button" className="pe-nav-i" data-testid={`pe-nav-${s.id}`}
          aria-current={active === s.id ? "true" : undefined} onClick={() => go(s.id)}>
          <span className="pe-nav-l">{s.label}</span>
          {s.count && <span className="pe-nav-c" data-testid={`pe-count-${s.id}`}>{s.count}</span>}
        </button>
      ))}
    </nav>
  );
}

export function EditSectionBlock({ id, section, children }: { id: string; section: EditSection; children: ReactNode }) {
  return (
    <section id={secDomId(id)} className="pe-sec" data-testid={`pe-section-${id}`}>
      <h3>{section.label}</h3>
      {section.desc && <p className="pe-sec-desc">{section.desc}</p>}
      <div className="pe-sec-body">{children}</div>
    </section>
  );
}
