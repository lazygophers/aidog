// 平台编辑页的分区导航：左侧菜单每项独立切换右侧视图（左右主从结构，非滚动锚定）；样式见 pe.css。
import { useEffect, type ReactNode } from "react";

export interface EditSection { id: string; label: string; desc?: string; /** 导航项右侧计数（如「1 条」「4/8」） */ count?: string; /** 计数的含义（悬停与读屏文本） */ countHint?: string }

const secDomId = (id: string) => `pe-sec-${id}`;

/** 最近的真正在滚动的祖先（overflow 为 auto / scroll 且内容溢出）；中间层 overflow:auto 但随内容增高的不算。 */
function scrollParent(el: HTMLElement | null): HTMLElement | null {
  for (let p = el?.parentElement ?? null; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if ((o === "auto" || o === "scroll") && p.scrollHeight > p.clientHeight) return p;
  }
  return null;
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
  };
  return (
    <nav className="pe-nav" aria-label={label} data-testid="pe-nav">
      {sections.map((s) => (
        <button key={s.id} type="button" className="pe-nav-i" data-testid={`pe-nav-${s.id}`}
          aria-current={active === s.id ? "true" : undefined} onClick={() => go(s.id)}>
          <span className="pe-nav-l">{s.label}</span>
          {s.count && <span className="pe-nav-c" data-testid={`pe-count-${s.id}`} title={s.countHint} aria-label={s.countHint ? `${s.countHint}: ${s.count}` : undefined}>{s.count}</span>}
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
