// ── 统一数值 / 成本 / 百分比 格式化工具 ──
// 收敛 Groups / Stats / Logs 等页面原本各自重复定义的 formatter，保证显示一致、修复传播。
// formatMoney 读 displayCurrency store 的当前币种，其余为纯函数。

import i18next from "i18next";
import { getDisplayCurrency } from "./displayCurrency";

/**
 * 大数字缩写：1_200_000 → "1.2M"，3_500 → "3.5K"，整数原样，带小数则保留 1 位。
 *
 * 合并自 Stats.tsx `formatNumber`（最完善版，含 `n % 1` 小数判断）。
 * Groups.tsx `fmtTk`（非整数 < 1000 时原样输出 `${n}`）行为统一为此版（更一致）。
 */
export function formatNumber(n: number): string {
  if (n >= 1_000_000_000) return (n / 1_000_000_000).toFixed(3) + " B";
  if (n >= 1_000_000) return (n / 1_000_000).toFixed(1) + "M";
  if (n >= 1_000) return (n / 1_000).toFixed(1) + "K";
  return n.toFixed(n % 1 === 0 ? 0 : 1);
}

/** 完整整数带千分位：1000 → "1,000"（计数类不压缩成 1.0K）。 */
export function formatInteger(n: number): string {
  return n.toLocaleString("en-US");
}

/**
 * 字节数人读化：`0` → "0 B"，1536 → "1.5 KB"，7.4e9 → "6.9 GB"。
 *
 * 1024 进制（与 macOS 活动监视器一致的 KB/MB/GB 标签写法），保留 1 位小数，
 * B 档不带小数。负数 / NaN 归 "0 B"（预估值不可能为负，防御性归零而非显示 "NaN B"）。
 */
export function formatBytes(n: number): string {
  if (!(n > 0)) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = n;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i += 1;
  }
  return `${i === 0 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

/** 整数部分加千分位逗号（仅 0 位小数币种用，其余币种与旧 formatCost 逐字一致）。 */
function groupThousands(s: string): string {
  const [int, frac] = s.split(".");
  const g = int.replace(/\B(?=(\d{3})+$)/g, ",");
  return frac === undefined ? g : `${g}.${frac}`;
}

/**
 * 金额格式化（已是目标币种的数值，不换算），符号前置，按量级选精度（与 Rust `currency::format_money` 同规则）：
 * 非正 / NaN → "0"；>= 1 → `decimals` 位（0 位币种加千分位）；>= 0.01 → 3 位；
 * 更小 → 2 位有效数字定点（小数位下限 5 上限 12，不用科学记数，非零绝不舍成 0）。
 * 用于原币种金额（不随显示币种换算），如 ACU、手填 CNY 原价。
 */
export function formatAmount(n: number, symbol: string, decimals = 2): string {
  let body: string;
  if (!(n > 0)) body = "0";
  else if (n >= 1) body = decimals === 0 ? groupThousands(n.toFixed(0)) : n.toFixed(decimals);
  else if (n >= 0.01) body = n.toFixed(3);
  else body = n.toFixed(Math.min(12, Math.max(5, -Math.floor(Math.log10(n)) + 1)));
  return rtlIsolate(symbol + body);
}

/**
 * RTL（html[dir=rtl]，ar-SA）下用 U+2066 LRI … U+2069 PDI 包住金额串，防符号 / 小数点被 bidi 重排；
 * LTR 原样返回（USD 逐字回归不受影响）。选 (a) 字符隔离而非 <bdi> 组件：formatAmount/formatMoney 的
 * 返回值有 40+ 处字符串消费点（title、图表标签、模板拼接），单点改动全覆盖。
 */
export function rtlIsolate(s: string): string {
  return typeof document !== "undefined" && document.documentElement.dir === "rtl" ? `\u2066${s}\u2069` : s;
}

/**
 * USD 金额 → 当前显示币种字符串：读 displayCurrency store 的符号 / 小数位 / 汇率换算后格式化。
 * 默认 USD 时与旧 `"$" + formatCost(n)` 逐字一致。组件需配合 `useDisplayCurrency()` 才会随币种变化重渲染。
 */
export function formatMoney(usd: number): string {
  const c = getDisplayCurrency();
  return formatAmount(usd * c.rate, c.symbol, c.decimals);
}

/**
 * 延迟格式化（ms → 人读单位）：<1s 用 ms，<1min 用秒（1 位小数），其余用分钟（1 位小数）。
 * 散点图轴 / tooltip 用（chart-engine T10）。
 */
export function formatDurationMs(ms: number): string {
  const abs = Math.abs(ms);
  if (abs < 1000) return `${Math.round(ms)} ms`;
  if (abs < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  return `${(ms / 60_000).toFixed(1)} min`;
}

/** 已运行时长：<1min 秒，<1h 分，<1d 时+分，其余 天+时（向下取整，不进位）。 */
export function formatUptimeMs(ms: number): string {
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ${m % 60}m`;
  return `${Math.floor(h / 24)}d ${h % 24}h`;
}

/**
 * 百分比格式化：值已是 0–100 的百分数，保留 `digits` 位（默认 1）。
 * 例：formatPercent(98.7) → "98.7%"，formatPercent(98.7, 0) → "99%"。
 */
export function formatPercent(n: number, digits = 1): string {
  return n.toFixed(digits) + "%";
}

/**
 * 由请求计数推导成功率（百分数，0–100）。total 为 0 时返回 0。
 */
export function successRate(successCount: number, totalRequests: number): number {
  if (totalRequests <= 0) return 0;
  return (successCount / totalRequests) * 100;
}

/**
 * token 求和：把多个 token 维度（输入 / 输出 / 缓存等）相加，忽略 undefined / NaN。
 */
export function sumTokens(...parts: Array<number | undefined | null>): number {
  return parts.reduce<number>((acc, p) => acc + (typeof p === "number" && !Number.isNaN(p) ? p : 0), 0);
}

/**
 * ISO 时间戳 / 毫秒戳 → 本地化日期时间字符串（如 "2026/06/26 下午2:30:00"）。
 * 收敛 Skills / Platforms 等页面原本各自 `new Date(x).toLocaleString()` 的内联调用。
 * 输入无效（空 / 非日期字符串 / NaN）→ null（调用方按 null 处理「不显示」）。
 *
 * 注：toLocaleString() 不带参数走运行时默认 locale，跨平台/跨 locale 一致性依赖浏览器实现，
 * 桌面应用场景下足够（macOS WKWebView 走系统 locale）。未来如需强制 locale 可加第二参数。
 */
export function formatDateTime(input: string | number | null | undefined): string | null {
  if (input === null || input === undefined || input === "") return null;
  const d = typeof input === "number" ? new Date(input) : new Date(input);
  if (Number.isNaN(d.getTime())) return null;
  return d.toLocaleString();
}

/**
 * ISO 时间戳 / 毫秒戳 → 本地化相对时间（如 "3 天前" / "3 days ago" / "قبل ٣ أيام"），走 Intl.RelativeTimeFormat。
 * 用于卡片次要信息行紧凑展示（绝对时间走 formatDateTime，相对时间更易扫读）。
 * `locale` 缺省取全局 i18next 当前语言（组件内可传 `i18n.language`）。
 * 输入无效 → null。差值 < 60 秒 → 「现在」（en "now"）；未来时间（> 当前）同样兜底为「现在」（防倒计时 UI）。
 *
 * 粒度：分 / 时 / 天 / 月（30 天）/ 年（365 天），取最大整数单位。
 */
export function formatRelativeTime(input: string | number | null | undefined, locale: string | undefined = i18next.language): string | null {
  if (input === null || input === undefined || input === "") return null;
  const d = typeof input === "number" ? new Date(input) : new Date(input);
  if (Number.isNaN(d.getTime())) return null;
  // 未来时间兜底为「现在」（避免显示负数或倒计时）。
  const past = Math.max(0, Date.now() - d.getTime());
  const sec = Math.floor(past / 1000);
  if (sec < 60) return new Intl.RelativeTimeFormat(locale, { numeric: "auto" }).format(0, "second");
  const rtf = new Intl.RelativeTimeFormat(locale, { numeric: "always" });
  const min = Math.floor(sec / 60);
  if (min < 60) return rtf.format(-min, "minute");
  const hr = Math.floor(min / 60);
  if (hr < 24) return rtf.format(-hr, "hour");
  const day = Math.floor(hr / 24);
  if (day < 30) return rtf.format(-day, "day");
  // 按天数（而非 month < 12）判断是否进位到「年」：30 天/月与 365 天/年不整除，
  // 用 month < 12 会让 360–364 天落进 year 分支算出 floor(364/365)=0 → "0 年前"。
  if (day < 365) return rtf.format(-Math.floor(day / 30), "month");
  return rtf.format(-Math.floor(day / 365), "year");
}

/**
 * 数字补零到 2 位：7 → "07"，12 → "12"。
 * 用于日期时间格式化（时/分/秒/月/日）。
 * 合并自 formSections.tsx（两处）、ScheduledBackupSection.tsx、ModelsMatrixSection.tsx 的 pad/pad2 实现。
 */
export function pad(n: number): string {
  return String(n).padStart(2, "0");
}

/** 毫秒戳 → 本地时钟 24 小时制 "HH:MM:SS"（如 "14:03:21"）。 */
export function formatClockTime(ms: number): string {
  const d = new Date(ms);
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

/**
 * 数值限制：将 value 限制在 [min, max] 区间内。
 * 例：clamp(15, 1, 10) → 10，clamp(-5, 0, 100) → 0，clamp(50, 0, 100) → 50。
 * 合并自 popover.tsx / usageColor.ts 各自的 clamp 实现。
 */
export function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

/** 已运行时长：≥1 天「2d 4h」，≥1 小时「3h 25m」，其余「N m」（至少 1m）。 */
export function formatUptime(ms: number): string {
  const mins = Math.max(1, Math.floor(ms / 60000));
  const d = Math.floor(mins / 1440);
  const h = Math.floor((mins % 1440) / 60);
  const m = mins % 60;
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  return `${m}m`;
}
