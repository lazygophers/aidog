import { useLang } from '@rspress/core/runtime';
import { Link } from '@rspress/core/theme-original';
import type { ReactNode } from 'react';
import './HomePage.css';
import { FlowChart } from './FlowChart';
import { HOME_LINKS, type HomeGroupId, type HomeLang } from './homeData';
import { HOME_TEXT } from './homeText';

const GROUP_ORDER: HomeGroupId[] = [
  'gettingStarted',
  'platforms',
  'clients',
  'observe',
  'reference',
];

function Icon({ children }: { children: ReactNode }) {
  return (
    <svg className="ah-i" viewBox="0 0 24 24" aria-hidden="true">
      {children}
    </svg>
  );
}

/** 打开 Rspress 自带的搜索面板：点击导航栏里的搜索按钮，保持与 ⌘K 同一入口。 */
function openSearch() {
  const btn =
    document.querySelector<HTMLElement>('.rp-search-button') ??
    document.querySelector<HTMLElement>('.rp-search-button--mobile');
  btn?.click();
}

/**
 * 文档首页（L-文档站 设计）：定位句、搜索框、请求流向图（界面示意）、四步上手、五组入口。
 * 做成独立组件，由 index.mdx 引用；挂在 /docs/（zh|en/docs/index.mdx），根路径是官网 LandingPage。
 */
export function HomePage() {
  const lang: HomeLang = useLang() === 'en' ? 'en' : 'zh';
  const t = HOME_TEXT[lang];
  const href = (path: string) => (lang === 'en' ? '/en' : '') + path;

  return (
    <>
    <main className={lang === 'en' ? 'ah ah-en' : 'ah'}>
      <div className="ah-wrap">
        <div className="ah-hh">
          <div>
            <div className="ah-badge">
              <span className="ah-dot" />
              {t.badge}
              <span className="ah-mono">127.0.0.1:9890</span>
            </div>
            <h1>
              {t.titleLead} <em>{t.titleEm}</em>
            </h1>
            <p className="ah-sub">{t.sub}</p>
          </div>
          <div className="ah-hr">
            <button type="button" className="ah-bigsearch" onClick={openSearch}>
              <Icon>
                <circle cx="11" cy="11" r="7" />
                <path d="m20 20-3.5-3.5" />
              </Icon>
              <span>{t.searchPlaceholder}</span>
              <span className="ah-kb">⌘ K</span>
            </button>
            <div className="ah-cta">
              <Link
                className="ah-btn pri"
                href={href('/getting-started/installation')}
              >
                <Icon>
                  <path d="M12 4v11m0 0-4-4m4 4 4-4M5 20h14" />
                </Icon>
                {t.install}
              </Link>
              <Link
                className="ah-btn ghost"
                href={href('/getting-started/connect-claude-code')}
              >
                <Icon>
                  <path d="M5 4h11a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3V4Z" />
                  <path d="M5 17a3 3 0 0 1 3-3h11" />
                </Icon>
                {t.connect}
              </Link>
            </div>
          </div>
          <div className="ah-hfl">
            <div className="ah-panel ah-flow">
              <FlowChart lang={lang} />
            </div>
            <p className="ah-cap">{t.flow.demoNote}</p>
          </div>
        </div>

        <div className="ah-steps">
          {t.steps.map((s, i) => (
            <Link key={s.path} href={href(s.path)}>
              <b className="ah-n">{String(i + 1).padStart(2, '0')}</b>
              <strong>{s.title}</strong>
              <span>{s.desc}</span>
            </Link>
          ))}
        </div>
        <p className="ah-note">
          <Icon>
            <circle cx="12" cy="12" r="9" />
            <path d="M12 8h.01M11 12h1v5h1" />
          </Icon>
          {t.note}
        </p>

        {GROUP_ORDER.map((g, i) => (
          <section className="ah-sec" key={g}>
            <div>
              <div className="ah-eyebrow">
                <b>{String(i + 1).padStart(2, '0')}</b>
              </div>
              <h2>{t.groups[g].title}</h2>
              <p className="ah-d">{t.groups[g].desc}</p>
            </div>
            <div className="ah-lk">
              {HOME_LINKS[g].map((l) => (
                <Link key={l.path} href={href(l.path)}>
                  <b>{l.title[lang]}</b>
                  <span>{l.desc[lang]}</span>
                </Link>
              ))}
            </div>
          </section>
        ))}

        <div className="ah-foot">
          {t.maintenance.lead}
          <Link href={href(t.maintenance.path)}>{t.maintenance.link}</Link>
          {t.maintenance.tail}
        </div>
      </div>
    </main>
    <nav className="ah-fnav" aria-label={t.fnav.aria}>
      <Link className="on" href={href('/docs/')}>
        {t.fnav.home}
      </Link>
      <Link href={href('/getting-started/introduction')}>{t.fnav.guide}</Link>
      <Link href={href('/api/')}>{t.fnav.ref}</Link>
      <button type="button" onClick={openSearch}>
        {t.fnav.search}
      </button>
    </nav>
    </>
  );
}
