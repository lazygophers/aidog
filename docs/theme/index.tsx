// Learn how to customize the theme: https://rspress.rs/guide/basic/custom-theme
// 先导出默认主题（其样式先载入），自定义样式随后载入，同等特异性下覆盖默认值。
export * from '@rspress/core/theme-original';

import { useLang, useLocation, useNav, usePage } from '@rspress/core/runtime';
import { Layout as BaseLayout, Link } from '@rspress/core/theme-original';
import '@fontsource-variable/geist';
import '@fontsource-variable/bricolage-grotesque';
import '@fontsource-variable/geist-mono';
import './tokens.css';
import './index.css';

/** 正文页面包屑：文档 › 当前顶栏分区 › 页面标题（L-文档站 设计）。 */
function Breadcrumb() {
  const en = useLang() === 'en';
  const { pathname } = useLocation();
  const nav = useNav();
  const { page } = usePage();
  const section = nav.find(
    (n) =>
      'activeMatch' in n &&
      typeof n.activeMatch === 'string' &&
      pathname.includes(n.activeMatch),
  );
  if (!section || !('text' in section)) return null;
  return (
    <nav className="ah-crumb" aria-label="breadcrumb">
      <Link href={(en ? '/en' : '') + '/docs/'}>{en ? 'Docs' : '文档'}</Link>
      <span aria-hidden="true">›</span>
      <span>{String(section.text)}</span>
      <span aria-hidden="true">›</span>
      <span>{page.title}</span>
    </nav>
  );
}

export function Layout() {
  return <BaseLayout beforeDocContent={<Breadcrumb />} />;
}
