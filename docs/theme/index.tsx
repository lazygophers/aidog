// Learn how to customize the theme: https://rspress.rs/guide/basic/custom-theme
// 先导出默认主题（其样式先载入），自定义样式随后载入，同等特异性下覆盖默认值。
export * from '@rspress/core/theme-original';

import '@fontsource-variable/geist';
import '@fontsource-variable/bricolage-grotesque';
import '@fontsource-variable/geist-mono';
import './tokens.css';
import './index.css';
