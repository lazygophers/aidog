import * as path from 'node:path';
import { defineConfig } from '@rspress/core';

export default defineConfig({
  base: process.env.NODE_ENV === 'production' ? '/aidog/' : '/',
  root: path.join(__dirname, 'docs'),
  title: 'aidog',
  description: 'aidog AI API 聚合、路由与用量管理文档。',
  lang: 'zh',
  route: { localeRedirect: 'only-default-lang' },
  icon: '/aidog-logo.svg',
  logo: '/aidog-logo-a.svg',
  logoText: 'AiDog',
  search: {
    mode: 'local',
    codeBlocks: true,
  },
  llms: true,
  // @rspress/core 自带的 react-router development 构建里有 `import.meta.hot`，
  // rspack 解析时每编译一个页面就重复告警一次。上游依赖代码，与本站文档无关。
  builderConfig: {
    tools: {
      rspack: {
        ignoreWarnings: [/Accessing unknown `import\.meta` property/],
      },
    },
  },
  i18nSource: {
    searchPlaceholderText: { zh: '搜索文档', en: 'Search docs' },
    outlineTitle: { zh: '本页内容', en: 'On this page' },
  },
  locales: [
    {
      lang: 'zh',
      label: '简体中文',
      title: 'aidog',
      description: 'aidog AI API 聚合、路由与用量管理文档。',
    },
    {
      lang: 'en',
      label: 'English',
      title: 'aidog',
      description:
        'Documentation for aidog AI API aggregation, routing, and usage management.',
    },
  ],
  themeConfig: {
    search: true,
    llmsUI: true,
    socialLinks: [
      {
        icon: 'github',
        mode: 'link',
        content: 'https://github.com/lazygophers/aidog',
      },
    ],
  },
});
