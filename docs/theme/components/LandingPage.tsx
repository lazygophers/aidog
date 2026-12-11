import { useLang } from '@rspress/core/runtime';
import { Link } from '@rspress/core/theme-original';
import { useEffect, useState } from 'react';
import './HomePage.css';
import './LandingPage.css';
import { FlowChart } from './FlowChart';
import type { HomeLang } from './homeData';
import { LANDING_EN } from './landingText';

const NAV: [string, string][] = [
  ['routing', '分组路由'],
  ['limits', '额度与限频'],
  ['logs', '请求日志'],
  ['tools', '插件与工具'],
  ['privacy', '隐私'],
  ['start', '开始使用'],
];

const SPRITE = (
  <svg width="0" height="0" style={{ position: 'absolute' }} aria-hidden="true">
    <defs>
<symbol id="lp-i-dl" viewBox="0 0 24 24"><path d="M12 4v11M7 11l5 5 5-5M5 20h14"/></symbol>
<symbol id="lp-i-book" viewBox="0 0 24 24"><path d="M5 4h10a3 3 0 0 1 3 3v13H8a3 3 0 0 1-3-3zM5 17a3 3 0 0 1 3-3h10"/></symbol>
<symbol id="lp-i-gh" viewBox="0 0 24 24"><path d="M9 19c-4 1.2-4-2-6-2.5M15 21v-3.2a2.8 2.8 0 0 0-.8-2.2c2.7-.3 5.5-1.3 5.5-6a4.6 4.6 0 0 0-1.3-3.2 4.3 4.3 0 0 0-.1-3.2s-1-.3-3.4 1.3a11.6 11.6 0 0 0-6 0C6.5 2.9 5.5 3.2 5.5 3.2a4.3 4.3 0 0 0-.1 3.2A4.6 4.6 0 0 0 4 9.6c0 4.6 2.8 5.7 5.5 6a2.8 2.8 0 0 0-.8 2.2V21"/></symbol>
<symbol id="lp-i-globe" viewBox="0 0 24 24"><circle cx="12" cy="12" r="9"/><path d="M3 12h18M12 3c2.5 2.5 3.5 5.5 3.5 9S14.5 18.5 12 21c-2.5-2.5-3.5-5.5-3.5-9S9.5 5.5 12 3z"/></symbol>
<symbol id="lp-i-sun" viewBox="0 0 24 24"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"/></symbol>
<symbol id="lp-i-moon" viewBox="0 0 24 24"><path d="M20 14.5A8 8 0 0 1 9.5 4 8 8 0 1 0 20 14.5z"/></symbol>
<symbol id="lp-i-route" viewBox="0 0 24 24"><circle cx="6" cy="6" r="2.5"/><circle cx="18" cy="18" r="2.5"/><path d="M8.5 6H15a3 3 0 0 1 0 6H9a3 3 0 0 0 0 6h6.5"/></symbol>
<symbol id="lp-i-gauge" viewBox="0 0 24 24"><path d="M4 18a8 8 0 1 1 16 0M12 18l4-6"/></symbol>
<symbol id="lp-i-list" viewBox="0 0 24 24"><path d="M8 6h12M8 12h12M8 18h12M4 6h.01M4 12h.01M4 18h.01"/></symbol>
<symbol id="lp-i-puzzle" viewBox="0 0 24 24"><path d="M10 4a2 2 0 1 1 4 0v2h4a1 1 0 0 1 1 1v4h-2a2 2 0 1 0 0 4h2v4a1 1 0 0 1-1 1h-4v-2a2 2 0 1 0-4 0v2H6a1 1 0 0 1-1-1v-4h2a2 2 0 1 0 0-4H5V7a1 1 0 0 1 1-1h4z"/></symbol>
<symbol id="lp-i-shield" viewBox="0 0 24 24"><path d="M12 3l8 3v6c0 4.5-3.2 7.8-8 9-4.8-1.2-8-4.5-8-9V6z"/><path d="M9 12l2 2 4-4"/></symbol>
<symbol id="lp-i-check" viewBox="0 0 24 24"><path d="M5 12.5l4.5 4.5L19 7.5"/></symbol>
<symbol id="lp-i-bolt" viewBox="0 0 24 24"><path d="M13 3L5 14h6l-1 7 8-11h-6z"/></symbol>
<symbol id="lp-i-term" viewBox="0 0 24 24"><rect x="3" y="5" width="18" height="14" rx="3"/><path d="M7 10l3 2-3 2M13 15h4"/></symbol>
<symbol id="lp-i-lock" viewBox="0 0 24 24"><rect x="5" y="11" width="14" height="9" rx="2.5"/><path d="M8 11V8a4 4 0 0 1 8 0v3"/></symbol>
<symbol id="lp-i-arrow" viewBox="0 0 24 24"><path d="M5 12h14M13 6l6 6-6 6"/></symbol>
<symbol id="lp-i-warn" viewBox="0 0 24 24"><path d="M12 4l9 16H3zM12 10v4M12 17.5h.01"/></symbol>
<symbol id="lp-i-chev" viewBox="0 0 24 24"><path d="M6 9l6 6 6-6"/></symbol>
<symbol id="lp-i-grip" viewBox="0 0 24 24"><path d="M9 6h.01M15 6h.01M9 12h.01M15 12h.01M9 18h.01M15 18h.01"/></symbol>
<symbol id="lp-i-box" viewBox="0 0 24 24"><path d="M12 3l8 4.5v9L12 21l-8-4.5v-9zM4 7.5l8 4.5 8-4.5M12 12v9"/></symbol>
<symbol id="lp-i-server" viewBox="0 0 24 24"><rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/></symbol>
<symbol id="lp-i-bell" viewBox="0 0 24 24"><path d="M6 16V11a6 6 0 0 1 12 0v5l1.5 2h-15zM10 21h4"/></symbol>
<symbol id="lp-i-menu" viewBox="0 0 24 24"><path d="M4 7h16M4 12h16M4 17h16" /></symbol><symbol id="lp-i-x" viewBox="0 0 24 24"><path d="M6 6l12 12M18 6L6 18" /></symbol></defs>
  </svg>
);

/** 官网落地页（K-官网 设计）：根路径首页。界面与数据均为示意。文案以中文为键，英文在 landingText.ts。 */
export function LandingPage() {
  const lang: HomeLang = useLang() === 'en' ? 'en' : 'zh';
  const en = lang === 'en';
  const t = (s: string) => (en ? (LANDING_EN[s] ?? s) : s);
  const href = (path: string) => (en ? '/en' : '') + path;
  const [langOpen, setLangOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [dark, setDark] = useState(false);

  useEffect(() => {
    const root = document.documentElement;
    const sync = () => setDark(root.classList.contains('rp-dark'));
    sync();
    const mo = new MutationObserver(sync);
    mo.observe(root, { attributes: true, attributeFilter: ['class'] });
    return () => mo.disconnect();
  }, []);

  // 与 Rspress 自带切换同一存储键，刷新与跳转到文档页后保持
  const toggleTheme = () => {
    const next = !document.documentElement.classList.contains('rp-dark');
    document.documentElement.classList.toggle('rp-dark', next);
    try {
      localStorage.setItem('rspress-theme-appearance', next ? 'dark' : 'light');
    } catch {
      /* 隐私模式下写不进存储，仅当前页生效 */
    }
  };

  return (
    <div className={en ? 'lp lp-en' : 'lp'}>
      {SPRITE}
      <header className="lp-hdr">
        <div className="lp-wrap">
          <a className="lp-brand" href="#top">
            <span className="lp-logo">A</span>AiDog
          </a>
          <nav className="lp-nav" aria-label={t('主导航')}>
            {NAV.map(([id, label]) => (
              <a key={id} href={'#' + id}>
                {t(label)}
              </a>
            ))}
          </nav>
          <div className="lp-sp" />
          <div className={langOpen ? 'lp-lang lp-on' : 'lp-lang'}>
            <button
              type="button"
              className="lp-pill lp-langb"
              aria-haspopup="true"
              aria-expanded={langOpen}
              aria-label={t('语言')}
              onClick={() => setLangOpen((v) => !v)}
            >
              <svg className="lp-i lp-s" aria-hidden="true">
                <use href="#lp-i-globe" />
              </svg>
              <span className="lp-tx">{en ? 'English' : '简体中文'}</span>
              <svg className="lp-i lp-s" aria-hidden="true">
                <use href="#lp-i-chev" />
              </svg>
            </button>
            <ul role="menu">
              <li>
                <Link href="/" aria-current={en ? undefined : 'true'}>
                  简体中文
                </Link>
              </li>
              <li>
                <Link href="/en/" aria-current={en ? 'true' : undefined}>
                  English
                </Link>
              </li>
            </ul>
          </div>
          <button
            type="button"
            className="lp-pill lp-themeb"
            aria-label={t('切换浅色 / 深色')}
            onClick={toggleTheme}
          >
            <svg className="lp-i lp-s" aria-hidden="true">
              <use href={dark ? '#lp-i-sun' : '#lp-i-moon'} />
            </svg>
            <span className="lp-tx">{dark ? t('浅色') : t('深色')}</span>
          </button>
          <a
            className="lp-pill lp-ghb"
            href="https://github.com/lazygophers/aidog"
            aria-label="GitHub"
          >
            <svg className="lp-i lp-s" aria-hidden="true">
              <use href="#lp-i-gh" />
            </svg>
            <span className="lp-tx">GitHub</span>
          </a>
          <button
            type="button"
            className="lp-pill lp-burger"
            aria-expanded={menuOpen}
            aria-controls="lp-mnav"
            aria-label={t('主导航')}
            onClick={() => setMenuOpen((v) => !v)}
          >
            <svg className="lp-i" aria-hidden="true">
              <use href={menuOpen ? '#lp-i-x' : '#lp-i-menu'} />
            </svg>
          </button>
        </div>
        {menuOpen && (
          <nav id="lp-mnav" className="lp-mnav" aria-label={t('主导航')}>
            {NAV.map(([id, label]) => (
              <a key={id} href={'#' + id} onClick={() => setMenuOpen(false)}>
                {t(label)}
              </a>
            ))}
          </nav>
        )}
      </header><main id="top"><section className="lp-hero"><div className="lp-wrap"><div className="lp-hero-top"><div className="lp-badge"><span className="lp-dot" style={{ color: 'var(--ok)' }}></span>{t('本机 AI 请求代理网关')}<span className="lp-mono" style={{ color: 'var(--tx3)' }}>{'127.0.0.1:9890'}</span></div><h1>{t('让 Claude Code、Codex 连上')}<em>{t('你选的每一个')}</em>{' '}{t('AI 平台。')}</h1></div><div className="lp-hero-sub"><p className="lp-sub">{t('AiDog 在你的电脑上运行代理。平台与 API Key 存在本机，客户端只连一个本地入口；分组路由、失败切换、额度与请求记录都在一个桌面应用里。')}</p><div className="lp-hero-cta"><div className="lp-cta"><a className="lp-btn lp-pri" href="https://github.com/lazygophers/aidog/releases/latest"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-dl" /></svg>{t('下载 macOS 版')}</a><Link className="lp-btn lp-ghost" href={href('/docs/')}><svg className="lp-i" aria-hidden="true"><use href="#lp-i-book" /></svg>{t('查看文档')}</Link></div><p className="lp-cta-note">{t('其他系统的安装包见 GitHub Releases 发布页。')}</p></div></div><div className="lp-flowwrap"><div className="lp-panel lp-flow-box"><FlowChart lang={lang} /></div><p className="lp-cap">{t('界面示意，数据为演示。')}</p></div><div className="lp-today"><div className="lp-reads-h"><span>{t('今日概览')}</span><span>{t('演示数据')}</span></div><div className="lp-reads"><div><small>{t('转发请求')}</small><b className="lp-num">{'12,486'}</b></div><div><small>{t('成功率')}</small><b className="lp-num">{'99.4'}<i>{'%'}</i></b></div><div><small>{'Token'}</small><b className="lp-num">{'3.42'}<i>{'M'}</i><span className="lp-up">{'↑5.1%'}</span></b></div><div><small>{t('首字延迟中位')}</small><b className="lp-num">{'612'}<i>{'ms'}</i><span className="lp-up">{'↑12 ms'}</span></b></div></div></div><div className="lp-facts"><div><b>{'127.0.0.1:9890'}</b>{t('默认仅监听本机回环地址')}</div><div><b>{'OpenAI · Anthropic · Gemini'}</b>{t('协议转发与适配')}</div><div><b>{'8'}</b>{t('种界面语言')}</div><div><b>{'AGPL-3.0'}</b>{t('开源许可')}</div></div></div></section><section className="lp-sec" id="routing"><div className="lp-wrap"><div className="lp-split"><div><div className="lp-eyebrow"><b>{'01'}</b><i></i>{t('分组与路由')}</div><h2>{t('一个入口，')}<em>{t('多个平台')}</em>{t('自动接力。')}</h2><p className="lp-lead">{t('把平台加进分组，客户端只用这个分组的连接方式。请求按模型映射、端点协议和可用状态挑选候选平台，失败就换下一个。')}</p><ul className="lp-pts"><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('路由方式')}</b>{t('可选故障转移、健康感知、负载均衡，直接在分组头切换')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('模型链')}</b>{t('每个模型槽位是有序列表，首个为主，请求失败时尝试后续候选')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('拖动排序')}</b>{t('按住手柄调整平台优先级，松开即按新顺序重排')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('协议适配')}</b>{t('OpenAI、Anthropic、Gemini 等协议的转发与转换，能力取决于平台端点')}</span></li></ul></div><div><div className="lp-panel"><div className="lp-gh"><h3>{t('编码分组')}</h3><span className="lp-mode"><svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-route" /></svg>{t('健康感知')}<svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-chev" /></svg></span><span className="lp-tag">{'Claude Code'}</span><div className="lp-gs"><div>{t('今日请求')}<b className="lp-num">{'7,336'}</b></div><div>{t('成功率')}<b className="lp-num">{'99.2%'}</b></div><div>{t('占比')}<b className="lp-num">{'58.8%'}</b></div></div></div><div className="lp-cols"><span></span><span>{t('平台')}</span><span className="lp-q">{t('额度')}</span><span className="lp-l">{t('限频')}</span><span className="lp-p">{t('高峰期')}</span><span></span></div><div className="lp-pr lp-first"><span className="lp-ord lp-num">{'1'}</span><div className="lp-pn"><b><span className="lp-dot" style={{ color: 'var(--ok)' }}></span>{'Anthropic'}</b><span className="lp-t"><span className="lp-tag">{'anthropic'}</span><span className="lp-tag lp-br">{t('首选')}</span></span></div><div className="lp-meter"><div className="lp-row"><span>{t('本月额度')}</span><span className="lp-num">{'38%'}</span></div><div className="lp-bar lp-q"><i style={{ width: '38%' }}></i></div><span>{t('剩 $212.40 · 月底重置')}</span></div><div className="lp-meter"><div className="lp-row"><span>{'RPM'}</span><span className="lp-num">{'18 / 50'}</span></div><div className="lp-bar lp-l"><i style={{ width: '36%' }}></i></div><span>{t('TPM 12% · 并发 1/8')}</span></div><div className="lp-meter"><div className="lp-row"><span>{t('无高峰时段')}</span></div><div className="lp-axis" role="img" aria-label={t('24 小时高峰时间轴')}><u style={{ left: '40.416666666666664%' }}></u></div><span>{t('倍率恒为 ×1')}</span></div><span className="lp-sw" role="img" aria-label={t('已启用')}></span></div><div className="lp-pr"><span className="lp-ord lp-num">{'2'}</span><div className="lp-pn"><b><span className="lp-dot" style={{ color: 'var(--ok)' }}></span>{t('智谱 GLM Coding')}</b><span className="lp-t"><span className="lp-tag">{'glm_coding'}</span><span className="lp-tag lp-br">{t('Coding 套餐')}</span><span className="lp-tag">{t('备选')}</span></span></div><div className="lp-meter"><div className="lp-row"><span>{t('5 小时窗口')}</span><span className="lp-num">{'62%'}</span></div><div className="lp-bar lp-q lp-hi"><i style={{ width: '62%' }}></i></div><span>{t('周 38% · 每月 21%')}</span></div><div className="lp-meter"><div className="lp-row"><span>{'RPM'}</span><span className="lp-num">{'12 / 60'}</span></div><div className="lp-bar lp-l"><i style={{ width: '20%' }}></i></div><span>{t('TPM 9% · 并发 0/5')}</span></div><div className="lp-meter"><div className="lp-row"><span>{t('非高峰')}</span></div><div className="lp-axis" role="img" aria-label={t('24 小时高峰时间轴')}><i style={{ left: '58.333333333333336%', width: '16.666666666666664%' }}></i><u style={{ left: '40.416666666666664%' }}></u></div><span>{t('下次 14:00 起 ×3')}</span></div><span className="lp-sw" role="img" aria-label={t('已启用')}></span></div><div className="lp-pr"><span className="lp-ord lp-num">{'3'}</span><div className="lp-pn"><b><span className="lp-dot" style={{ color: 'var(--ok)' }}></span>{'DeepSeek'}</b><span className="lp-t"><span className="lp-tag">{'openai'}</span><span className="lp-tag">{t('备选')}</span></span></div><div className="lp-meter"><div className="lp-row"><span>{t('账户余额')}</span><span className="lp-num">{'26%'}</span></div><div className="lp-bar lp-q"><i style={{ width: '26%' }}></i></div><span>{t('剩 ¥186.20')}</span></div><div className="lp-meter"><div className="lp-row"><span>{'RPM'}</span><span className="lp-num">{'22 / 100'}</span></div><div className="lp-bar lp-l"><i style={{ width: '22%' }}></i></div><span>{t('TPM 17% · 并发 2/10')}</span></div><div className="lp-meter"><div className="lp-row"><span>{t('高峰中 ×2')}</span></div><div className="lp-axis" role="img" aria-label={t('24 小时高峰时间轴')}><i style={{ left: '37.5%', width: '12.5%' }}></i><i style={{ left: '58.333333333333336%', width: '16.666666666666664%' }}></i><u style={{ left: '40.416666666666664%' }}></u></div><span>{t('至 12:00 结束')}</span></div><span className="lp-sw" role="img" aria-label={t('已启用')}></span></div><div className="lp-pr"><span className="lp-ord lp-num">{'4'}</span><div className="lp-pn"><b><span className="lp-dot lp-w" style={{ color: 'var(--warn)' }}></span>{'SiliconFlow'}</b><span className="lp-t"><span className="lp-tag lp-warn">{t('冷却中')}</span><span className="lp-tag">{'openai'}</span></span></div><div className="lp-meter"><div className="lp-row"><span>{t('免费额度')}</span><span className="lp-num">{'71%'}</span></div><div className="lp-bar lp-q lp-hi"><i style={{ width: '71%' }}></i></div><span>{t('已用 71%')}</span></div><div className="lp-cool"><svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-warn" /></svg><span className="lp-num">{t('限频冷却 · 09:46 恢复')}</span></div><div className="lp-meter"><div className="lp-row"><span>{t('北京 17–次日 2 点')}</span></div><div className="lp-axis" role="img" aria-label={t('24 小时高峰时间轴')}><i style={{ left: '70.83333333333334%', width: '29.166666666666668%' }}></i><i style={{ left: '0%', width: '8.333333333333332%' }}></i><u style={{ left: '40.416666666666664%' }}></u></div><span>{t('本时段未命中 ×1.25')}</span></div><span className="lp-sw" role="img" aria-label={t('已启用')}></span></div><div className="lp-slots"><h4>{t('展开「智谱 GLM Coding」· 模型槽位 6 / 8')}</h4><div className="lp-g"><div>{t('默认')}<b>{'glm-4.6'}</b></div><div>{'Sonnet'}<b>{'glm-4.6'}</b></div><div>{'Opus'}<b>{'glm-4.6'}</b></div><div>{'Haiku'}<b>{'glm-4.5-air'}</b></div><div className="lp-empty">{'Embedding'}<b>{'—'}</b></div><div className="lp-empty">{'Rerank'}<b>{'—'}</b></div><div className="lp-empty">{t('槽位 7')}<b>{t('未配置')}</b></div><div className="lp-empty">{t('槽位 8')}<b>{t('未配置')}</b></div></div></div></div><p className="lp-cap">{t('界面示意，平台、额度与模型为演示数据。')}</p></div></div></div></section><section className="lp-sec" id="limits"><div className="lp-wrap"><div className="lp-eyebrow"><b>{'02'}</b><i></i>{t('额度、限频与高峰期')}</div><div className="lp-head2"><h2>{t('用到哪、剩多少，')}<br /><em>{t('一行就看得见')}</em>{t('。')}</h2><p className="lp-lead" style={{ marginTop: '0' }}>{t('每个平台行并排显示三件事：额度还剩多少、限频占了多少、现在是不是高峰。颜色之外都带文字或图标，不靠颜色区分。')}</p></div><div className="lp-panel lp-tri"><div className="lp-tc"><h3 className="lp-ok"><span className="lp-sq" style={{ background: 'var(--ok)' }}></span>{t('额度')}</h3><p className="lp-d">{t('取各窗口中已用比例最高者作主角，其余窗口缩成一行；60% 起转琥珀，85% 起转红并带警告图标。')}</p><div className="lp-ringrow"><svg width="132" height="132" viewBox="0 0 108 108" role="img" aria-label={t('额度同心环：62%、38%、26%')} style={{ flex: 'none' }}><circle cx="54" cy="54" r="46" fill="none" stroke="var(--track)" strokeWidth="8" /><circle cx="54" cy="54" r="46" fill="none" stroke="var(--c7)" strokeWidth="8" strokeLinecap="round" strokeDasharray="179.2 289.0" transform="rotate(-90 54 54)" /><circle cx="54" cy="54" r="36" fill="none" stroke="var(--track)" strokeWidth="8" /><circle cx="54" cy="54" r="36" fill="none" stroke="var(--c3)" strokeWidth="8" strokeLinecap="round" strokeDasharray="86.0 226.2" transform="rotate(-90 54 54)" /><circle cx="54" cy="54" r="26" fill="none" stroke="var(--track)" strokeWidth="8" /><circle cx="54" cy="54" r="26" fill="none" stroke="var(--c6)" strokeWidth="8" strokeLinecap="round" strokeDasharray="42.5 163.4" transform="rotate(-90 54 54)" /></svg><div className="lp-legend"><div className="lp-leg"><span className="lp-lsw" style={{ background: 'var(--c7)' }}></span><div>{t('智谱 GLM Coding')}<small>{t('5 小时窗口')}</small></div><b className="lp-num">{'62%'}</b></div><div className="lp-leg"><span className="lp-lsw" style={{ background: 'var(--c3)' }}></span><div>{'Anthropic'}<small>{t('本月额度 · 剩 $212.40')}</small></div><b className="lp-num">{'38%'}</b></div><div className="lp-leg"><span className="lp-lsw" style={{ background: 'var(--c6)' }}></span><div>{'DeepSeek'}<small>{t('账户余额 · 剩 ¥186.20')}</small></div><b className="lp-num">{'26%'}</b></div></div></div><div className="lp-kv"><div><small>{t('窗口类型')}</small><b>{t('5 小时 · 每周 · 每月 · 每日预算 · 余额')}</b></div><div><small>{t('重置方式')}</small><b>{t('滑动 · 按自然日 · 按自然小时')}</b></div></div></div><div className="lp-tc"><h3 className="lp-l"><span className="lp-sq" style={{ background: 'var(--c6)' }}></span>{t('限频')}</h3><p className="lp-d">{t('RPM、TPM、并发的当前占用与上限；占用 70% 转琥珀，90% 转红。触发冷却时整块换成倒计时。')}</p><div className="lp-rl"><div className="lp-meter"><div className="lp-row"><span>{t('RPM 每分钟请求')}</span><span className="lp-num">{'18 / 50'}</span></div><div className="lp-bar lp-l"><i style={{ width: '36%' }}></i></div></div><div className="lp-meter"><div className="lp-row"><span>{t('TPM 每分钟 Token')}</span><span className="lp-num">{'96K / 800K'}</span></div><div className="lp-bar lp-l"><i style={{ width: '12%' }}></i></div></div><div className="lp-meter"><div className="lp-row"><span>{t('并发')}</span><span className="lp-num">{'6 / 8'}</span></div><div className="lp-bar lp-l lp-hi"><i style={{ width: '75%', background: 'var(--warn)' }}></i></div></div><div className="lp-cool lp-big"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-warn" /></svg><div>{t('SiliconFlow 限频冷却')}<small className="lp-num">{t('连续 2 次 429 · 09:46 恢复 · 流量已绕行')}</small></div></div></div></div><div className="lp-tc"><h3 className="lp-p"><span className="lp-sq" style={{ background: 'var(--c4)' }}></span>{t('高峰期')}</h3><p className="lp-d">{t('按平台时区的本地时刻判断；高峰窗口带倍率，也可开启「高峰期禁用」，窗口内该平台不接请求。')}</p><div className="lp-pkst"><span className="lp-tag lp-warn"><span className="lp-dot lp-w" style={{ color: 'var(--warn)', width: '6px', height: '6px' }}></span>{t('高峰中 ×2')}</span><span className="lp-tag">{t('高峰期禁用 · 关')}</span></div><div className="lp-axis lp-tall" role="img" aria-label={t('DeepSeek 24 小时高峰时间轴，当前 09:42 在高峰窗口内')}><i style={{ left: '37.5%', width: '12.5%' }}></i><i style={{ left: '58.3%', width: '16.7%' }}></i><u style={{ left: '40.4%' }}></u></div><div className="lp-ticks"><span className="lp-num">{'00'}</span><span className="lp-num">{'06'}</span><span className="lp-num">{'12'}</span><span className="lp-num">{'18'}</span><span className="lp-num">{'24'}</span></div><ul className="lp-wl"><li><span>{t('北京 · 工作日')}</span><b className="lp-num">{'09:00 – 12:00'}</b><em className="lp-num">{'×2'}</em></li><li><span>{t('北京 · 工作日')}</span><b className="lp-num">{'14:00 – 18:00'}</b><em className="lp-num">{'×2'}</em></li></ul><p className="lp-hint">{t('竖线 = 现在（09:42），至 12:00 结束。')}</p></div></div><p className="lp-cap">{t('界面示意，额度、限频与高峰窗口为演示数据。')}</p></div></section><section className="lp-sec" id="logs"><div className="lp-wrap"><div className="lp-split lp-rev"><div><div className="lp-panel lp-det"><div className="lp-dh"><b>{t('请求详情')}</b><span className="lp-mono lp-sm">{'c7d2e815'}</span><span className="lp-tag lp-ok lp-mono">{'200'}</span><span className="lp-tag lp-warn">{t('经过 1 次重试')}</span></div><div className="lp-meta"><div><small>{t('分组 / 平台')}</small><b>{t('编码分组 · Anthropic')}</b></div><div><small>{t('模型')}</small><b className="lp-mono">{'claude-sonnet-4-5'}</b></div><div><small>{t('Token 输入 / 输出')}</small><b className="lp-num">{'24,780 / 1,902'}</b></div><div><small>{t('耗时')}</small><b className="lp-num">{'12.6 s'}</b></div></div><div className="lp-tabs"><span className="lp-on">{t('路由决策')}</span><span>{t('尝试记录')}{' '}<i className="lp-num">{'2'}</i></span><span>{t('请求')}</span><span>{t('响应')}</span></div><div className="lp-cand"><h4>{t('候选筛选与排序')}{' '}<span>{t('→ 逐平台转发')}</span></h4><div className="lp-ci"><span className="lp-n lp-bad">{'1'}</span><div><b>{t('智谱 GLM Coding')}{' '}<span className="lp-tag lp-mono">{'L10 · P1'}</span>{' '}<span className="lp-tag lp-br">{t('Coding 套餐')}</span></b><code>{t('glm-4.6 · 来自 Sonnet 槽位映射')}</code></div><span className="lp-tag lp-err">{t('失败 · 429 · 服务类')}</span></div><div className="lp-ci"><span className="lp-n lp-good">{'2'}</span><div><b>{'Anthropic'}{' '}<span className="lp-tag lp-mono">{'L8 · P1'}</span></b><code>{t('claude-sonnet-4-5 · 默认槽位')}</code></div><span className="lp-tag lp-ok">{t('已选用 · 200 · 10.8 s')}</span></div><div className="lp-ci"><span className="lp-n">{'3'}</span><div><b>{'DeepSeek'}{' '}<span className="lp-tag lp-mono">{'L6 · P2'}</span></b><code>{'deepseek-v4-chat'}</code></div><span className="lp-tag">{t('未尝试 · 已有成功')}</span></div><div className="lp-ci"><span className="lp-n">{'–'}</span><div><b>{'SiliconFlow'}{' '}<span className="lp-tag lp-mono">{'L4 · P4'}</span></b><code>{'Qwen3-235B'}</code></div><span className="lp-tag lp-warn">{t('排除 · 限频冷却至 09:46')}</span></div><p className="lp-note">{t('第 1 次失败为服务类错误，直接换平台；本次请求内不再选这个平台。熔断计数 +1，冷却 1 秒起算。')}</p></div></div><p className="lp-cap">{t('界面示意，请求为演示数据。')}</p></div><div><div className="lp-eyebrow"><b>{'03'}</b><i></i>{t('请求日志与路由决策')}</div><h2>{t('每个请求')}<em>{t('去了哪里')}</em>{t('，')}<br />{t('为什么去那里。')}</h2><p className="lp-lead">{t('每个经过网关的 AI 请求记一行：谁发的、走了哪条链路、花了多少。点开一行，路由决策、尝试记录、请求与响应都在里面。')}</p><ul className="lp-pts"><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('路由快照')}</b>{t('入站信息、判定条件、候选排序与每次尝试的结果，排除原因写明')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('用量与费用估算')}</b>{t('按响应用量和内置模型价格估算；估算不替代上游账单')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('两侧原始内容')}</b>{t('用户请求与上游请求可分别开关；关掉后状态、模型、用量等元数据仍记录')}</span></li><li><svg className="lp-i" aria-hidden="true"><use href="#lp-i-check" /></svg><span><b>{t('可复现')}</b>{t('从日志里复制请求 ID，或导出用户请求 / 上游请求的 curl')}</span></li></ul></div></div></div></section><section className="lp-sec" id="tools"><div className="lp-wrap"><div className="lp-eyebrow"><b>{'04'}</b><i></i>{t('插件与工具')}</div><div className="lp-head2"><h2>{t('客户端、插件、MCP 与 Skills，')}<br /><em>{t('在同一处管理')}</em>{t('。')}</h2><p className="lp-lead" style={{ marginTop: '0' }}>{t('不用到每个客户端里各改一遍配置：分组生成连接方式，工具与扩展在应用里统一维护。')}</p></div><div className="lp-bento"><div className="lp-panel lp-big"><h3><svg className="lp-i" aria-hidden="true"><use href="#lp-i-term" /></svg>{t('客户端接入')}</h3><p>{t('管理 Claude Code、Codex 和 pi 的配置，并为分组生成连接方式。客户端用分组令牌连到本地代理。')}</p><pre className="lp-code lp-mono" aria-label={t('连接方式示意')}>
<span className="lp-c">{'# Claude Code'}</span>{'\n'}
<span className="lp-k">ANTHROPIC_BASE_URL</span>{'=http://127.0.0.1:9890\n'}
<span className="lp-k">ANTHROPIC_AUTH_TOKEN</span>{'=<'}{t('分组令牌')}{'>'}</pre><div className="lp-gl"><p className="lp-gl-cap">{t('分组与连接方式')}</p><div><b>{t('编码分组')}</b><span className="lp-tag lp-br">{'Claude Code'}</span><span className="lp-mono">{t('令牌 = 分组名')}</span><span className="lp-tag">{t('复制连接方式')}</span></div><div><b>{t('默认分组')}</b><span className="lp-tag lp-br">{'Codex'}</span><span className="lp-mono">{t('令牌 = 分组名')}</span><span className="lp-tag">{t('复制连接方式')}</span></div><div><b>{t('批处理')}</b><span className="lp-tag lp-br">{'pi'}</span><span className="lp-mono">{t('令牌 = 分组名')}</span><span className="lp-tag">{t('复制连接方式')}</span></div></div></div><div className="lp-tiles"><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-puzzle" /></svg></span><h3>{t('平台插件')}</h3><p>{t('内置平台包随程序安装；其余从插件市场装。插件包带签名，安装时验签；市场插件可逐包设置自动更新。')}</p></div><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-box" /></svg></span><h3>{'MCP Server'}</h3><p>{t('在应用里管理 MCP Server；网关也提供 HTTP MCP 入口，按分组令牌鉴权，仅限本机访问。')}</p></div><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-bolt" /></svg></span><h3>{'Skills'}</h3><p>{t('集中管理 Skills，和分组、客户端配置放在同一个应用里。')}</p></div><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-globe" /></svg></span><h3>{t('网页工具代执行')}</h3><p>{t('请求只带网页搜索 / 抓取工具、而上游平台不支持时，由网关代为执行并按官方格式应答。')}</p></div><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-bell" /></svg></span><h3>{t('通知')}</h3><p>{t('在应用里管理通知；首页与顶栏同源显示当前提醒，例如限频冷却。')}</p></div><div className="lp-tl"><span className="lp-ic"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-server" /></svg></span><h3>{t('headless 内核')}</h3><p>{t('可选运行无界面内核，管理接口默认只接受本机访问。')}</p></div></div></div></div></section><section className="lp-sec" id="privacy"><div className="lp-wrap"><div className="lp-eyebrow"><b>{'05'}</b><i></i>{t('本机与隐私')}</div><div className="lp-head2"><h2>{t('设置和日志留在')}<em>{t('你的电脑')}</em>{t('，')}<br />{t('转发去向由你指定。')}</h2><p className="lp-lead" style={{ marginTop: '0' }}>{t('AiDog 在本机运行代理，设置和数据库保存在本机。请求仍会发往你选择的上游平台，本地运行不代表请求只留在电脑上。')}</p></div><div className="lp-panel lp-path" role="img" aria-label={t('请求路径：客户端和 AiDog 在本机，转发到所选上游平台')}><div className="lp-local"><span className="lp-lt"><svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-lock" /></svg>{t('本机')}</span><div className="lp-nd2"><b>{t('客户端')}</b><small>{'Claude Code · Codex · pi'}</small></div><span className="lp-ar"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-arrow" /></svg></span><div className="lp-nd2 lp-me"><b>{'AiDog'}</b><small className="lp-mono">{'127.0.0.1:9890'}</small></div></div><span className="lp-ar lp-out"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-arrow" /></svg><small>{t('必要内容转发')}</small></span><div className="lp-nd2 lp-up"><b>{t('你选择的上游平台')}</b><small>{t('OpenAI · Anthropic · Gemini · 其他')}</small></div></div><div className="lp-tri3"><div><h3><svg className="lp-i" aria-hidden="true"><use href="#lp-i-server" /></svg>{t('保存在本机')}</h3><p>{t('平台配置、API Key、分组与设置、请求记录都存在本机数据库；管理接口只接受本机访问，不要把它转发到公网。')}</p></div><div><h3><svg className="lp-i" aria-hidden="true"><use href="#lp-i-list" /></svg>{t('你来控制记录')}</h3><p>{t('用户请求和上游请求两侧的原始内容可分别开关，并各自设保留天数（默认 7 / 7 天；整行记录默认 90 天）。关掉后状态、模型、用量仍会记。')}</p></div><div><h3><svg className="lp-i" aria-hidden="true"><use href="#lp-i-shield" /></svg>{t('转发前脱敏')}</h3><p>{t('入库的 Authorization 等敏感请求头替换为 [REDACTED]；脱敏中间件可在转发前替换敏感内容，只按本次请求的映射在响应里还原。')}</p></div></div></div></section><section className="lp-sec" id="start"><div className="lp-wrap"><div className="lp-eyebrow"><b>{'06'}</b><i></i>{t('开始使用')}</div><div className="lp-head2"><h2>{t('三步，从下载到')}<em>{t('第一个请求')}</em>{t('。')}</h2><p className="lp-lead" style={{ marginTop: '0' }}>{t('启动后本地代理默认监听 127.0.0.1:9890，不需要另外部署服务。')}</p></div><div className="lp-steps"><div><span className="lp-sn lp-disp">{'1'}</span><h3>{t('下载并启动')}</h3><p>{t('从 GitHub Releases 下载与系统相符的安装包；各系统的安装包、架构和要求以发布页为准。')}</p><Link href={href('/getting-started/installation')}>{t('安装指南')}{' '}<svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-arrow" /></svg></Link></div><div><span className="lp-sn lp-disp">{'2'}</span><h3>{t('添加平台，建分组')}</h3><p>{t('在「分组与平台」里填协议、Base URL 和上游 API Key，再把平台加进一个分组。')}</p><Link href={href('/getting-started/first-config')}>{t('首次配置')}{' '}<svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-arrow" /></svg></Link></div><div><span className="lp-sn lp-disp">{'3'}</span><h3>{t('连接客户端，验证')}</h3><p>{t('用分组生成的连接方式配置客户端，发一次请求，在代理日志里确认分组、平台、模型和结果。')}</p><Link href={href('/getting-started/first-request')}>{t('验证首个请求')}{' '}<svg className="lp-i lp-s" aria-hidden="true"><use href="#lp-i-arrow" /></svg></Link></div></div><div className="lp-final"><div><h3 className="lp-disp">{t('现在就把 AI 平台收进一个入口。')}</h3><p>{t('macOS 版下载；其他系统见发布页。')}</p></div><div className="lp-cta" style={{ margin: '0' }}><a className="lp-btn lp-pri" href="https://github.com/lazygophers/aidog/releases/latest"><svg className="lp-i" aria-hidden="true"><use href="#lp-i-dl" /></svg>{t('下载 macOS 版')}</a><Link className="lp-btn lp-ghost" href={href('/')}><svg className="lp-i" aria-hidden="true"><use href="#lp-i-book" /></svg>{t('查看文档')}</Link></div></div></div></section></main><footer className="lp-ft"><div className="lp-wrap"><div className="lp-fc"><a className="lp-brand" href="#top"><span className="lp-logo">{'A'}</span>{'AiDog'}</a><p>{t('在本机管理 AI 平台，并把客户端请求转发到你选择的平台。')}</p></div><div><h4>{t('文档')}</h4><Link href={href('/getting-started/installation')}>{t('安装指南')}</Link><Link href={href('/getting-started/first-config')}>{t('首次配置')}</Link><Link href={href('/core-concepts/groups-routing')}>{t('分组与路由')}</Link><Link href={href('/core-concepts/data-privacy')}>{t('数据与隐私')}</Link></div><div><h4>{t('项目')}</h4><a href="https://github.com/lazygophers/aidog">{'GitHub'}</a><a href="https://github.com/lazygophers/aidog/releases/latest">{t('下载最新版')}</a><a href="https://github.com/lazygophers/aidog/issues">{t('问题反馈')}</a></div><div><h4>{t('语言')}</h4><Link href="/">{'简体中文'}</Link><Link href="/en/">{'English'}</Link></div></div><div className="lp-wrap"><div className="lp-fb"><span>{t('AiDog 使用 GNU AGPL-3.0-or-later 许可。')}</span><span>{t('页面中的界面与数据均为示意。')}</span></div></div></footer>
    </div>
  );
}
