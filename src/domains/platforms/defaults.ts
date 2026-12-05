import type { Protocol, PlatformEndpoint, ModelSlot, ClientType, ClientVocabCategory, RateLimitRule } from "../../services/api";
import { getDefaultsJson, getClientTypesJson, getClientVocab, hasCustomQuotaScript } from "../../services/api";
import i18n from "../../locales";
import type { ProtocolOption } from "./constants";

/** raw 专有协议显示名（issue #282 棒 B，#258「动态协议在界面显示为插件协议」）：
 *  platform_type / endpoint protocol 落 "unknown" 的插件平台统一定名「插件协议」。
 *  复用既有 `plugins.pluginProtocol` 键（8 locale 全齐），不新增 key。 */
export function pluginProtocolLabel(): string {
  return i18n.t("plugins.pluginProtocol", "Plugin protocol");
}

/** 高峰/低峰时段倍率窗口（多窗口数组）。
 *  preset 给 per-protocol 默认；用户覆盖存 platform.extra.peak。
 *  absent / 空数组 = 无调整（multiplier 1.0）。
 *  多窗口 first-match wins（数组顺序，命中第一个即用其 multiplier；都不命中 = 1.0）。
 *  跨天窗口：end_hour < start_hour（半开 [start,end)，22→6 = 22:00-06:00 次日）。
 *  时段基准：timezone（IANA 名，缺省 = UTC，向后兼容）；hour/weekday/day_of_month
 *  均按该时区本地时刻解释。 */
export type TimeWindow = {
  /** 0-23（窗口时区本地），含起始 */
  start_hour: number;
  /** 0-23（窗口时区本地），不含结束；<start_hour 表跨天 */
  end_hour: number;
  /** >0；>1 加价 / <1 折扣 / =1 无意义（勿存） */
  multiplier: number;
  /** 窗口时区（IANA 名，如 "Asia/Shanghai"）；缺省 / undefined = UTC（向后兼容）。
   *  与 Rust `TimeWindow.timezone: Option<String>` 对称。 */
  timezone?: string;
  /** 可选；0=Sunday…6=Saturday；absent = 每天适用 */
  days_of_week?: number[];
  day_type?: "workday" | "holiday";
  holiday_calendar?: string;
  /** 分钟精度起点 (0-59)；缺省 = 0（仅 hour 精度，向后兼容旧数据）。
   *  与 Rust `TimeWindow.start_minute` 对称（serde Option，#[serde(default)]）。 */
  start_minute?: number;
  /** 分钟精度终点 (0-59)；缺省 = 0（仅 hour 精度，向后兼容旧数据）。
   *  与 Rust `TimeWindow.end_minute` 对称。 */
  end_minute?: number;
  /** 月内日过滤 (1-31)；缺省 = 不过滤；与 `days_of_week` 在 UI 层互斥
   *  （hit 层同时 Some 取 AND 兜底，正常不触发）。与 Rust `TimeWindow.days_of_month` 对称。 */
  days_of_month?: number[];
  /** model scope（model 维度过滤，PRD 07-09 D2）；缺省 / undefined = 全平台模型生效（向后兼容）。
   *  元素支持 `"glm-5.2*"` 后缀通配（覆盖 `glm-5.2` / `glm-5.2-turbo`），exact-first。
   *  与 Rust `TimeWindow.models: Option<Vec<String>>` 对称（跨层一致，见 cross-layer-rules.md）。 */
  models?: string[];
  /** 生效期起点（Unix 秒，PRD 07-09 D2 福利期自动切换）；缺省 / undefined = 立即可用。
   *  `epoch_sec < start_at` → 窗口尚未启用，跳过此窗口（first-match 继续后续）。
   *  与 Rust `TimeWindow.start_at: Option<i64>` 对称。 */
  start_at?: number;
  /** 生效期终点（Unix 秒，PRD 07-09 D2）；缺省 / undefined = 永久。
   *  `epoch_sec >= end_at` → 窗口已失效，跳过此窗口。
   *  与 Rust `TimeWindow.end_at: Option<i64>` 对称。 */
  end_at?: number;
};

/** defaults.json 运行时缓存：进程内只拉一次 Tauri command，5 函数共享。
 *  bundled/app-data 内容在会话内不变；同步链写入由后端覆盖下次进程启动。
 *  ponytail: 模块加载即发 invoke（Promise），5 函数 await 它 — 单次 RPC 共享，零状态机。 */
/** JSON 内 name 用的 8 locale BCP 47 标识（zh 用 script 子标签 zh-Hans）。 */
export type DefaultsLocale = "en-US" | "zh-Hans" | "ar-SA" | "fr-FR" | "de-DE" | "ru-RU" | "ja-JP" | "es-ES";

/** registry 内置限频策略（platform.json `rate_limit_policies` 一项；数字缺省 = 官方未公开 / 不限）。 */
export type RateLimitPolicy = {
  id: string;
  label: string;
  source_url: string;
  concurrency?: number;
  rpm?: number;
  rps?: number;
  tpm?: number;
  rules?: RateLimitRule[];
};

type DefaultsDoc = {
  last_updated?: number;
  protocols: Partial<Record<Protocol, {
    /** 该平台 platform.json 的 last_updated（Unix 秒）；限频策略导入时记作 source_last_updated。 */
    last_updated?: number;
    /** 内置限频策略（absent = 该平台无）。 */
    rate_limit_policies?: RateLimitPolicy[];
    /** 协议层 coding plan 套餐标记（真值源）：true = 整套协议走 coding 套餐（独立子域 / 配额计费）。
     *  与 endpoint 级 `coding_plan` flag 语义不同（端点路由级）；两者并存。
     *  absent = false（向后兼容）。与 Rust `gateway::coding_plan::default_is_coding_plan` 对称。 */
    is_coding_plan?: boolean;
    endpoints: { default?: PlatformEndpoint[] };    /** models 分支：default = 默认映射；
     *  peak = 高峰时段映射（PRD 07-11，命中平台 peak 任一窗口时启用，仅 glm_coding 等少数协议带）。
     *  absent peak = 无高峰切换（向后兼容，旧协议不受影响）。coding 套餐是独立协议，无 coding_plan 分支。 */
    models: { default?: Partial<Record<ModelSlot, string[]>>; peak?: Partial<Record<ModelSlot, string[]>> };
    model_list: { default?: string[] };
    name?: Partial<Record<DefaultsLocale, string>>;
    /** 平台使用风险提示（platform.json `usage_warning`，8 locale）；absent = 不提示。 */
    usage_warning?: Partial<Record<DefaultsLocale, string>>;
    /** 官方文档页 + 定价页 URL（registry `platform.json` 实为对象而非数组）。
     *  平台详情处以外链展示，供用户自行核对官方定价。 */
    source_urls?: { docs?: string; pricing?: string };
    /** 官网首页 URL（非文档页；前端平台详情处展示外链）。 */
    homepage?: string;
    /** simpleicons.org slug（Rust logo_sync 拼 https://cdn.simpleicons.org/<slug>）；空串走 favicon/clearbit fallback。 */
    logo_url?: string;
    /** 品牌色（hex，用于 PlatformRow / ProtocolLogo 等圆圈 fallback 背景）。
     *  派生层 getProtocolColorMap 从此字段派生；absent → 调用方回退 var(--accent)。 */
    color?: string;
    /** 协议搜索关键词（拼音/子串匹配用）；派生层 buildProtocolsFromPresets 透传到 ProtocolOption.keywords。 */
    keywords?: string[];
    /** 平台 API key 前缀（如 sk-ant- / sk-kimi- / tp- / ark-）；粘贴识别的 key 提取与平台直判据此数据驱动生成。 */
    key_prefixes?: string[];
    /** 智能识别兜底平台标记（如 newapi）：粘贴含可识别协议的 base_url 但未命中任何 hosts 时胜出。 */
    paste_fallback?: boolean;
    /** 平台 registry 默认节假日日历。用户可在 platform.extra.holiday_calendar 覆盖。 */
    holiday_calendar?: string;
    /** 高峰/低峰时段倍率（多窗口，UTC+0 基准）。
     *  preset 给 per-protocol 默认；用户覆盖存 platform.extra.peak。
     *  absent / 空数组 = 无调整（multiplier 1.0）。
     *  多窗口 first-match wins。跨天: end_hour < start_hour（半开 [start,end)）。 */
    peak?: TimeWindow[];
    /** 配额查询脚本变体（quota-scripts spec；absent = 该协议无配额查询）。 */
    quota_scripts?: QuotaScriptVariant[];
    /** 官方套餐档位的内置额度默认值（absent = 官方未公布数字，用户手填）。 */
    plan_quotas?: PlanQuotaTier[];
  }>>;
};

let docPromise: Promise<DefaultsDoc> | null = null;

// ─── quota_scripts（配额查询脚本变体，platform.json 顶层）───────────────
// 真值源 = registry platform.json 的 `quota_scripts` 数组（quota-scripts spec），
// 随 presets 文档整体透传到前端（getDefaultsJson / docPromise），无独立 RPC。

/** 脚本的用户参数声明（`quota_scripts[].requires` 一项）。label 8 locale（同平台 name 惯例）。 */
export type QuotaScriptRequire = {
  key: string;
  label?: Partial<Record<DefaultsLocale, string>>;
};

/** 脚本能力声明（`quota_scripts[].returns`）：能查什么。全 false/空 = 无可展示产出。 */
export type QuotaScriptReturns = {
  balance?: boolean;
  coding_plan?: boolean;
  mcp?: boolean;
  tiers?: string[];
};

/** platform.json 顶层 `quota_scripts` 一条：一个部署变体一份自包含 JS 脚本。 */
export type QuotaScriptVariant = {
  id: string;
  name?: Partial<Record<DefaultsLocale, string>>;
  requires?: QuotaScriptRequire[];
  returns?: QuotaScriptReturns;
  /** 脚本正文（表单不需要，索引不携带；读正文走后端物化列）。 */
  script?: string;
};

// ─── plan_quotas（官方套餐档位内置额度，platform.json 顶层）─────────────
// 真值源 = registry platform.json 的 `plan_quotas` 数组，随 presets 文档整体透传，无独立 RPC。
// 仅登记官方文档明确公布的数字；absent = 该平台无内置默认，表单留给用户手填。

/** 档位内一条内置限额（形状对齐 ManualBudget 的可配置子集）。 */
export type PlanQuotaBudget = {
  kind: "total" | "rolling" | "fixed" | "daily";
  unit: "usd" | "token" | "count";
  amount: number;
  window_hours?: number;
  window_unit?: "minute" | "hour" | "day" | "week" | "month";
};

/** `plan_quotas` 一条：一个官方套餐档位（如 Pro）+ 其额度条目 + 数字出处。 */
export type PlanQuotaTier = {
  id: string;
  /** 官方原文档位名（不译）。 */
  name: string;
  budgets: PlanQuotaBudget[];
  source_url: string;
};

/** 同步索引的单条目（不含脚本文本）：id + requires key 列表 + 是否有可展示能力。
 *  供 usePlatformQuota.platformWantsQuota / PlatformRow.quotaCapable 在渲染路径上
 *  同步判定（registry 未就绪时调用方回落旧启发式，见 quotaScriptIndexSync）。 */
export type QuotaScriptIndexEntry = {
  id: string;
  requires: string[];
  capable: boolean;
};

let quotaScriptIndex: Partial<Record<string, QuotaScriptIndexEntry[]>> | null = null;

/** 返回值是否有任何可展示产出（balance / coding plan / mcp / tiers）。 */
function variantCapable(returns: QuotaScriptReturns | undefined): boolean {
  if (!returns) return false;
  return !!(returns.balance || returns.coding_plan || returns.mcp || (returns.tiers?.length ?? 0) > 0);
}

/** 从 presets 文档构建同步索引（loadDoc 首次 resolve 后调用一次）。 */
function primeQuotaScriptIndex(doc: DefaultsDoc): void {
  const idx: Partial<Record<string, QuotaScriptIndexEntry[]>> = {};
  for (const proto of Object.keys(doc.protocols ?? {})) {
    const variants = doc.protocols[proto as Protocol]?.quota_scripts ?? [];
    if (variants.length === 0) continue;
    idx[proto] = variants
      .filter(v => typeof v?.id === "string")
      .map(v => ({
        id: v.id,
        requires: (v.requires ?? []).map(r => r.key),
        capable: variantCapable(v.returns),
      }));
  }
  quotaScriptIndex = idx;
}

/** 全量拉取一次 presets 文档（DB 优先、bundled 兜底）——不走 docPromise 缓存。
 *  匹配/识别路径（平台搜索词、粘贴识别）用：数据表即真值，用时直读，无代码侧缓存/判断。 */
async function fetchDoc(): Promise<DefaultsDoc> {
  return getDefaultsJson()
    .then((raw) => {
      try {
        const parsed = JSON.parse(raw) as DefaultsDoc;
        if (parsed && parsed.protocols) return parsed;
      } catch (e) {
        // fall through to empty
        console.warn("[defaults] parse defaults.json failed:", e);
      }
      return { protocols: {} } as DefaultsDoc;
    })
    .catch((e) => {
      console.warn("[defaults] get_defaults_json failed:", e);
      return { protocols: {} } as DefaultsDoc;
    });
}

async function loadDoc(): Promise<DefaultsDoc> {
  if (!docPromise) {
    docPromise = fetchDoc().then(doc => {
      primeQuotaScriptIndex(doc);
      return doc;
    });
  }
  return docPromise;
}

/** 确保 quota_scripts 同步索引已就绪（共享 docPromise 单次 RPC； Platforms 页 load 时
 *  与 platformApi.list 并行 await，保证渲染路径上 quotaScriptIndexSync 不再走回落分支）。 */
export async function ensureQuotaScriptIndex(): Promise<void> {
  await loadDoc();
}

/** quota_scripts 同步索引读取。`loaded=false` = registry 文档未就绪（调用方回落旧启发式）；
 *  `loaded=true` + 空数组 = 该协议无脚本（不可查配额，除非用户自定义脚本）。 */
export function quotaScriptIndexSync(protocol: string): { loaded: boolean; variants: QuotaScriptIndexEntry[] } {
  if (quotaScriptIndex === null) return { loaded: false, variants: [] };
  return { loaded: true, variants: quotaScriptIndex[protocol] ?? [] };
}

/** 该平台是否具备配额查询入口（quota-scripts T6：registry 有变体或带自定义脚本）。
 *  索引未就绪回落旧启发式（mock/claude_code 排除 —— 两协议本就无脚本，回落等价）。
 *  消费点：PlatformRow.quotaCapable（刷新按钮 / 余额区渲染门控）。
 *  manual 配额方式（quota-ia 票 03/07）恒 false：脚本侧整体不生效（刷新按钮隐藏、
 *  余额区不渲染冻结的 est_balance，卡片只走预算块）。 */
export function platformHasQuotaScript(p: { platform_type: string; extra?: string; quota_source?: string }): boolean {
  if (p.quota_source === "manual") return false;
  const idx = quotaScriptIndexSync(p.platform_type);
  if (!idx.loaded) return p.platform_type !== "mock" && p.platform_type !== "claude_code";
  return idx.variants.length > 0 || hasCustomQuotaScript(p.extra ?? "");
}

/** 注册表远程同步落库有变更时失效 docPromise（App 级 registry-updated 订阅调用）：
 *  下一次 getDefault* 调用重新走 get_defaults_json RPC 并重铺 quota 脚本索引，
 *  表单默认值 / 模型候选列不再吃应用启动时的快照。 */
export function invalidateDefaultsDoc(): void {
  docPromise = null;
}

/** 测试专用：清缓存让下一轮 loadDoc 重新走 mockIPC（生产代码禁调）。 */
export function __resetDefaultsCacheForTests(): void {
  docPromise = null;
}


/** 短路空响应：JSON 缺 protocol 时返默认值（保 4 函数向后兼容）。
 *  pickBranch 仅处理 `endpoints` / `model_list` 等不含 peak 分支的 section（单分支 default）。
 *  models section 含 peak 分支，走 `pickModelsBranch`（独立 fn 处理高峰维度）。 */
function pickBranch<T>(section: { default?: T } | undefined, fallback: T): T {
  return section?.default ?? fallback;
}

/** models section 专用 picker：两分支 default / peak（PRD 07-11）。
 *  优先级：isPeak=true 且有 peak → peak；否则 → default。peak 分支缺失自动回落 default（向后兼容）。 */
function pickModelsBranch<T>(
  section: { default?: T; peak?: T } | undefined,
  isPeak: boolean | undefined,
  fallback: T,
): T {
  if (!section) return fallback;
  if (isPeak && section.peak) return section.peak;
  return section.default ?? fallback;
}

/** endpoint 协议 → 默认客户端形态（registry 已不存 client_type 字段，缺省按此派生）。
 *  与 Rust `aidog_db::registry::derive_client_type` 对称（跨层一致）。
 *  anthropic → claude_code、openai 系 → codex_tui、其余（gemini / typesafe / 未知）→ default。
 *  仅例外平台在 preset endpoint 显式标注（如官方 claude_code 直连端点标 default 不模拟）。 */
export function clientTypeForProtocol(protocol: string): ClientType {
  if (isOpenAIFamilyProtocol(protocol)) return "codex_tui";
  return protocol === "anthropic" ? "claude_code" : "default";
}

/** OpenAI 系 wire 协议（与 Rust `Protocol::same_wire_family` 的 OpenAI 族一致：openai / openai_completions / openai_responses）。
 *  clientTypeForProtocol 与 embedding / rerank 槽位提示共用此单一真值。 */
export function isOpenAIFamilyProtocol(protocol: string): boolean {
  return protocol === "openai" || protocol === "openai_responses" || protocol === "openai_completions";
}

/** 根据端点协议返回推荐的默认客户端类型（clientTypeForProtocol 的旧名别名，保留调用方兼容）。 */
export const defaultClientForProtocol = clientTypeForProtocol;

/** 根据 ProtocolOption 生成默认端点
 *  数据来源：registry（`src-tauri/defaults/registry/`，经 get_defaults_json 合并回传；无 app data 覆盖链）。
 *  registry 不存冗余 client_type：缺省按 endpoint protocol 派生（clientTypeForProtocol），
 *  仅例外平台显式标注。 */
export async function getDefaultEndpoints(protocol: Protocol): Promise<PlatformEndpoint[]> {
  const doc = await loadDoc();
  const entry = doc.protocols[protocol];
  if (!entry) return [];
  const list = pickBranch<PlatformEndpoint[]>(entry.endpoints, []);
  // 浅拷贝（保旧行为：调用方 mutate 不污染源）+ 缺省 client_type 补派生值
  return list.map((ep) => ({ ...ep, client_type: ep.client_type ?? clientTypeForProtocol(ep.protocol) }));
}

/** 主流平台预设默认模型（按 PlatformModels 槽位语义归类）。
 *  与 getDefaultEndpoints 同址同模式：从 defaults.json 读，落 CreatePlatform.models。
 *
 *  `isPeak`（PRD 07-11）：true 且 preset 含 `models.peak` 分支时返回 peak 映射；否则返 default。
 *  caller 应传 `isCurrentlyPeak(platform.extra.peak ?? (await getDefaultPeak(protocol)), Date.now())`。
 *  缺省 false（向后兼容：旧 caller 无 peak 切换）。 */
export async function getDefaultModels(
  protocol: Protocol,
  isPeak?: boolean,
): Promise<Partial<Record<ModelSlot, string[]>>> {
  const doc = await loadDoc();
  const entry = doc.protocols[protocol];
  if (!entry) return {};
  return { ...pickModelsBranch<Partial<Record<ModelSlot, string[]>>>(entry.models, isPeak, {}) };
}

/** 平台内置候选模型列表（供模型槽位下拉冷启动兜底）。 */
export async function getDefaultModelList(protocol: Protocol): Promise<string[]> {
  const doc = await loadDoc();
  const entry = doc.protocols[protocol];
  if (!entry) return [];
  const list = pickBranch<string[]>(entry.model_list, []);
  return [...list];
}

export async function getDefaultHolidayCalendar(protocol: Protocol): Promise<string | undefined> {
  return (await loadDoc()).protocols[protocol]?.holiday_calendar;
}

/** preset 该协议的 peak 默认（用户覆盖存 platform.extra.peak；absent/空 = 1.0 无调整）。
 *  deep copy 防 mutate 污染 docPromise 缓存。 */
export async function getDefaultPeak(protocol: Protocol): Promise<TimeWindow[]> {
  const doc = await loadDoc();
  const list = doc.protocols[protocol]?.peak ?? [];
  return list.map(w => ({
    ...w,
    days_of_week: w.days_of_week ? [...w.days_of_week] : undefined,
    days_of_month: w.days_of_month ? [...w.days_of_month] : undefined,
    models: w.models ? [...w.models] : undefined,
  }));
}

/** 该协议的内置限频策略 + 该平台条目的 last_updated（deep copy，防污染缓存）。无 → policies=[]。 */
export async function getDefaultRateLimitPolicies(protocol: Protocol): Promise<{ policies: RateLimitPolicy[]; lastUpdated: number }> {
  const e = (await loadDoc()).protocols[protocol];
  return { policies: structuredClone(e?.rate_limit_policies ?? []), lastUpdated: e?.last_updated ?? 0 };
}

/** 该协议的配额查询脚本变体列表（registry `quota_scripts`，DB 同步值优先）。
 *  deep copy（requires 数组）防 mutate 污染 docPromise 缓存。无脚本 → []。 */
export async function getDefaultQuotaScripts(protocol: Protocol): Promise<QuotaScriptVariant[]> {
  const doc = await loadDoc();
  const list = doc.protocols[protocol]?.quota_scripts ?? [];
  return list
    .filter(v => typeof v?.id === "string")
    .map(v => ({
      ...v,
      requires: (v.requires ?? []).map(r => ({ ...r })),
      returns: v.returns ? { ...v.returns, tiers: v.returns.tiers ? [...v.returns.tiers] : undefined } : undefined,
    }));
}

/** 该协议的官方套餐档位内置额度（registry `plan_quotas`，DB 同步值优先）。
 *  deep copy（budgets 数组）防 mutate 污染 docPromise 缓存。无内置数字 → []。 */
export async function getDefaultPlanQuotas(protocol: Protocol): Promise<PlanQuotaTier[]> {
  const doc = await loadDoc();
  const list = doc.protocols[protocol]?.plan_quotas ?? [];
  return list
    .filter(tier => typeof tier?.id === "string" && Array.isArray(tier.budgets))
    .map(tier => ({ ...tier, budgets: tier.budgets.map(b => ({ ...b })) }));
}

/** 变体展示名（三层回落同 resolveName：label[locale] → en-US → 变体 id）。 */
export function quotaVariantLabel(
  name: Partial<Record<DefaultsLocale, string>> | undefined,
  id: string,
  locale?: string,
): string {
  return resolveName(name, id, locale);
}

/** i18next locale → registry `name` 的 locale key。变体（`zh`/`zh-CN`/`ja`）归一到 8 key 之一，
 *  未知语言归 en-US。与 Rust `aidog_i18n::Lang::from_locale(..).locale_key()` 对称（跨层一致）。 */
export function normalizeDefaultsLocale(locale?: string): DefaultsLocale {
  switch ((locale ?? "").trim().toLowerCase().replace(/_/g, "-")) {
    case "zh": case "zh-cn": case "zh-hans": return "zh-Hans";
    case "ja": case "ja-jp": return "ja-JP";
    case "fr": case "fr-fr": return "fr-FR";
    case "de": case "de-de": return "de-DE";
    case "ru": case "ru-ru": return "ru-RU";
    case "ar": case "ar-sa": return "ar-SA";
    case "es": case "es-es": return "es-ES";
    default: return "en-US";
  }
}

/** 平台展示名三层回落唯一实现：`name[locale]` → `name["en-US"]` → 协议 code。
 *  空白值视同缺失。UI 与其余派生函数一律走这里，禁各写一份回落分支
 *  平台展示名只在前端渲染，Rust 侧无消费方（同名函数为死代码，已随票 13-L 删除）。 */
function resolveName(
  name: Partial<Record<DefaultsLocale, string>> | undefined,
  code: string,
  locale?: string,
): string {
  const pick = (l: DefaultsLocale): string | undefined => {
    const v = name?.[l];
    return v && v.trim() ? v : undefined;
  };
  return pick(normalizeDefaultsLocale(locale)) ?? pick("en-US") ?? code;
}

/** 派生协议本地化显示名（三层回落见 resolveName）。
 *  调用方: SearchableProtocolSelect 渲染 + 拼音搜索 + Sub2ApiImport option。
 *  ponytail: 复用 docPromise 单次 RPC，纯函数式派生，零状态机。 */
export async function getProtocolLabel(protocol: Protocol, locale?: string): Promise<string> {
  if (protocol === "unknown") return pluginProtocolLabel();
  const doc = await loadDoc();
  return resolveName(doc.protocols[protocol]?.name, protocol, locale);
}

/** 取平台使用风险提示（本地化，三层回落同 resolveName）；未配置返空串 → 前端不渲染警示条。 */
export async function getProtocolUsageWarning(protocol: Protocol, locale?: string): Promise<string> {
  const w = (await loadDoc()).protocols[protocol]?.usage_warning;
  const pick = (l: DefaultsLocale) => w?.[l]?.trim() || undefined;
  return pick(normalizeDefaultsLocale(locale)) ?? pick("en-US") ?? "";
}

/** 取 protocol 官网首页 URL（平台详情处展示外链；未配置返空串）。 */
export async function getProtocolHomepage(protocol: Protocol): Promise<string> {
  const doc = await loadDoc();
  return doc.protocols[protocol]?.homepage ?? "";
}

/** 取 protocol 官方文档 / 定价页外链（平台详情处展示，供用户核对官方定价）。
 *  registry 里 `source_urls` 是对象 `{docs, pricing}`；缺任一项返空串，两项皆缺 → 两空串。 */
export async function getProtocolSourceUrls(protocol: Protocol): Promise<{ docs: string; pricing: string }> {
  const doc = await loadDoc();
  const su = doc.protocols[protocol]?.source_urls;
  return { docs: su?.docs ?? "", pricing: su?.pricing ?? "" };
}

/** 协议是否标记为 coding plan 套餐（数据驱动真值源，非硬编码协议键名）。
 *  PlatformRow「Coding Plan」徽标据此判断；3 协议 glm_coding / bailian_coding /
 *  compshare_coding 的 JSON 条目标 `is_coding_plan: true`，其他 absent = false（向后兼容）。
 *  与 Rust `gateway::coding_plan::default_is_coding_plan` 对称（跨层一致）。 */
export async function isCodingPlanProtocol(protocol: Protocol): Promise<boolean> {
  const doc = await loadDoc();
  return doc.protocols[protocol]?.is_coding_plan ?? false;
}

/** 批量取协议 label（一次 RPC 拉全表后内存过滤，避免 N 次 await）。
 *  coding 套餐协议是独立 value，name 各自带（无共用 name 后缀机制）。 */
export async function getProtocolLabelMap(locale?: string): Promise<Record<Protocol, string>> {
  const doc = await loadDoc();
  const out = {} as Record<Protocol, string>;
  for (const proto of Object.keys(doc.protocols) as Protocol[]) {
    out[proto] = resolveName(doc.protocols[proto]?.name, proto, locale);
  }
  // raw 专有协议（#282 棒 B）：registry 无 unknown 条目，徽标查表处显式补「插件协议」。
  out.unknown = pluginProtocolLabel();
  return out;
}

/** 协议搜索词全集映射（value → name 全 8 locale + label + keywords），供平台列表/筛选搜索跨语言匹配。
 *  与 buildProtocolsFromPresets 的 searchTerms 同源派生；UI 语言无关（中文词条任何 locale 下都可搜）。
 *  fetchDoc 直读数据表（无缓存）——配置文件即真值，拼音/首字母等形式已在 keywords 数据里。 */
export async function getProtocolSearchTermsMap(): Promise<Partial<Record<Protocol, string[]>>> {
  const doc = await fetchDoc();
  const out: Partial<Record<Protocol, string[]>> = {};
  for (const proto of Object.keys(doc.protocols) as Protocol[]) {
    const entry = doc.protocols[proto];
    if (!entry) continue;
    out[proto] = [
      ...new Set([
        ...Object.values(entry.name ?? {}).filter((v): v is string => !!v && !!v.trim()),
        resolveName(entry.name, proto),
        ...(entry.keywords ?? []),
      ]),
    ];
  }
  return out;
}

/** 从 getDefaultEndpoints 派生 URL 子串（host + path），供智能识别 base_url 优先匹配。
 *  取 host+pathname（非仅 hostname）：同 host 分裂（如 glm open.bigmodel.cn 普通 /api/paas/v4 vs
 *  coding /api/coding/paas/v4，独立协议 glm_coding 各自带端点）靠 path 子串区分；不同 host（xiaomi_mimo token-plan-cn vs api）靠 host 区分。
 *  matchPlatform 最长串胜出 → 最特异 preset 命中。单一事实源：base_url 改动只动 getDefaultEndpoints。
 *
 *  注：buildProtocolsFromPresets 内联本逻辑（hosts 直接写入 ProtocolOption.hosts），
 *  无独立 inject 步骤（旧 PROTOCOLS 模块级常量已删除）。 */
function deriveProtocolHosts(eps: PlatformEndpoint[]): string[] {
  const hosts = new Set<string>();
  for (const ep of eps) {
    try {
      const u = new URL(ep.base_url);
      const host = u.host.replace(/^www\./, "").toLowerCase();
      // host + path（去尾斜杠），path 为空则仅 host。含 path 让同 host 分裂可区分。
      const path = u.pathname.replace(/\/+$/, "").toLowerCase();
      const sub = path && path !== "/" ? host + path : host;
      if (host) hosts.add(sub);
    } catch { /* 非法 URL 跳过 */ }
  }
  return [...hosts];
}

/** 派生 ProtocolOption 列表（替代旧模块级 PROTOCOLS 硬编码常量）。
 *  loadDoc → 每 key 派生 {value, label, codingPlan, keywords, hosts, keyPrefixes}。
 *  - label: name[locale] || name["en-US"] || key（三级回退链）；
 *  - codingPlan: is_coding_plan || false（coding 套餐协议独立标记）；
 *  - keywords: keywords || []；
 *  - hosts: 派生自 endpoints（host+path 子串），并入旧 injectProtocolHosts 逻辑；
 *  - keyPrefixes: key_prefixes || []。
 *  调用方：SearchableProtocolSelect / Sub2ApiImport / PlatformEditForm / ccswitchMatch 等。
 *  ponytail: 复用 docPromise 单次 RPC，纯函数式派生，零状态机。 */
export async function buildProtocolsFromPresets(locale?: string): Promise<ProtocolOption[]> {
  // fetchDoc 直读数据表（无缓存）——搜索/粘贴识别的匹配目标全部来自配置数据
  const doc = await fetchDoc();
  const out: ProtocolOption[] = [];
  for (const proto of Object.keys(doc.protocols) as Protocol[]) {
    const entry = doc.protocols[proto];
    if (!entry) continue;
    const label = resolveName(entry.name, proto, locale);
    const codingPlan = !!entry.is_coding_plan;
    // hosts: 派生自 default 分支端点（coding 套餐协议自带独立 endpoints）
    const epsAll = [...(entry.endpoints?.default ?? [])];
    const hosts = deriveProtocolHosts(epsAll);
    // 搜索词全集：name 全 8 locale + label + keywords（跨语言搜索用，UI 语言无关）
    const keywords = entry.keywords ?? [];
    const searchTerms = [
      ...new Set([
        ...Object.values(entry.name ?? {}).filter((v): v is string => !!v && !!v.trim()),
        label,
        ...keywords,
      ]),
    ];
    out.push({
      value: proto,
      label,
      codingPlan,
      keywords,
      searchTerms,
      ...(hosts.length ? { hosts } : {}),
      ...(entry.key_prefixes?.length ? { keyPrefixes: entry.key_prefixes } : {}),
      ...(entry.paste_fallback ? { pasteFallback: true } : {}),
    });
  }
  return out;
}

/** 派生协议品牌色映射（替代旧模块级 PROTOCOL_COLORS 硬编码常量）。
 *  loadDoc → 每 key color 字段；absent 不写入（调用方回退 var(--accent)）。
 *  调用方：ProtocolLogo / PlatformRow / PlatformListView / PlatformEditForm。 */
export async function getProtocolColorMap(): Promise<Partial<Record<Protocol, string>>> {
  const doc = await loadDoc();
  const out: Partial<Record<Protocol, string>> = {};
  for (const proto of Object.keys(doc.protocols) as Protocol[]) {
    const color = doc.protocols[proto]?.color;
    if (color) out[proto] = color;
  }
  return out;
}

// ─── Client Types 派生层（出站模拟下拉）─────────────────────────────────────

/** `get_client_types_json` 只用来回答「哪些词表码有出站模拟定义」；显示名/分组一律来自
 *  词表 command `get_client_vocab` + `flow.client.<code>`（与白名单多选同源同名）。 */
type ClientTypesDoc = { client_types: Array<{ value: ClientType }> };

let clientTypesDocPromise: Promise<ClientTypesDoc> | null = null;
let clientVocabPromise: Promise<ClientVocabCategory[]> | null = null;

async function loadClientTypesDoc(): Promise<ClientTypesDoc> {
  if (!clientTypesDocPromise) {
    clientTypesDocPromise = getClientTypesJson()
      .then((raw) => {
        try {
          const parsed = JSON.parse(raw) as ClientTypesDoc;
          if (parsed && Array.isArray(parsed.client_types)) return parsed;
        } catch (e) {
          console.warn("[client-types] parse client-types.json failed:", e);
        }
        return { client_types: [] } as ClientTypesDoc;
      })
      .catch((e) => {
        console.warn("[client-types] get_client_types_json failed:", e);
        return { client_types: [] } as ClientTypesDoc;
      });
  }
  return clientTypesDocPromise;
}

function loadClientVocab(): Promise<ClientVocabCategory[]> {
  if (!clientVocabPromise) {
    clientVocabPromise = getClientVocab().catch((e) => {
      console.warn("[client-types] get_client_vocab failed:", e);
      return [] as ClientVocabCategory[];
    });
  }
  return clientVocabPromise;
}

/** 测试专用：清缓存让下一轮重新走 mockIPC（生产代码禁调）。 */
export function __resetClientTypesCacheForTests(): void {
  clientTypesDocPromise = null;
  clientVocabPromise = null;
}

type ClientT = (key: string, fallback: string) => string;
const identityT: ClientT = (_k, fb) => fb;

/** 出站模拟下拉选项：词表（大类 → 变体）∩ 有出站定义的码，外加置顶 `default`。
 *  - 有变体的大类（Claude Code / Codex / pi）：组名 = 大类显示名；大类本身可识别且有定义时也列入。
 *  - 无变体的独立 AI 客户端：并入统一组 `platform.clientTypeGroupOthers`。
 *  - label = `t(nameKey)`，即白名单多选使用的同一 `flow.client.<code>` 文案。 */
export async function buildClientTypesFromPresets(t: ClientT = identityT): Promise<Array<{ value: ClientType; group: string; label: string }>> {
  const [doc, vocab] = await Promise.all([loadClientTypesDoc(), loadClientVocab()]);
  const defined = new Set<string>(doc.client_types.map((e) => e.value));
  const out: Array<{ value: ClientType; group: string; label: string }> = [];
  if (defined.has("default")) out.push({ value: "default", group: "", label: "Default" });
  const others = t("platform.clientTypeGroupOthers", "Other clients");
  for (const c of vocab) {
    const group = c.variants.length > 0 ? t(c.nameKey, c.code) : others;
    if (c.matchable && defined.has(c.code)) out.push({ value: c.code as ClientType, group, label: t(c.nameKey, c.code) });
    for (const v of c.variants) {
      if (defined.has(v.code)) out.push({ value: v.code as ClientType, group, label: t(v.nameKey, v.code) });
    }
  }
  return out;
}
