# 加平台 / 改平台 — 全文件触点地图

校对于 2026-10-02。**以文件与符号名为准**。

图例：✅ 必须 / ⬜ 可选 / 🔺 仅加新 wire 协议时

---

## A. 路径 1 — 普通平台（3 必须）

| # | 触点 | 位置 | 改什么 | 漏改后果 |
|---|---|---|---|---|
| ① | registry platform.json | `src-tauri/defaults/registry/platforms/<code>/platform.json` | endpoints / models / model_list / 品牌字段（name 8 locale / logo_url / color / homepage / keywords / source_urls）+ 可选 key_prefixes / peak / quota_* | 选不到 / 无预填 / check-registry 红 |
| ① | registry 模型文件 | `src-tauri/defaults/registry/platforms/<code>/models/<model>.json` | 每模型一条：model_id / canonical_model / **supported_protocols 必填** / price | check-registry 红 |
| ① | index.json 登记 | `src-tauri/defaults/registry/index.json` | platforms 数组加 `{code, platform_file, models_dir, models[]}` | 远程同步永远拉不到该平台 |
| ① | 盖戳 | `node scripts/bump-registry-last-updated.mjs` | 所有改过的 json 重盖 last_updated（输出数字 > 0 才算盖了） | 远程同步按内容比较跳过 |
| ② | Go Protocol 词表 | `internal/platform/protocol.go` 的 `protocols` | 加 `<code>` | 该平台解析为 unknown，不参与路由 |
| ③ | TS `Protocol` 联合类型 | `src/services/api/types/manual.ts`（`export type Protocol =`） | 加 `\| "<code>"`，与 ② 逐字一致 | 无编译强制；TS 类型失效 |

> 前端 .ts/.tsx、convert、proxy、router、db 全部 **0 触点**：下拉（`defaults.ts::buildProtocolsFromPresets`）、显示名（`getProtocolLabelMap`）、品牌色（`getProtocolColorMap`）、端点（`getDefaultEndpoints`）、默认模型（`getDefaultModels`）全从 presets 文档派生。

### 可选

| 触点 | 位置 | 何时改 |
|---|---|---|
| 厂商直连端点锁死 | `internal/platform/registry.go` 的 `endpointsLocked` ↔ `src/domains/platforms/constants.ts::ENDPOINTS_LOCKED_PROTOCOLS`（**同集双写**，`check-protocol-sync.mjs` 校验） | 官方端点固定、禁用户改端点的平台 |
| per-platform wire 微调 | `internal/adapter` 或 `internal/convert` 加分支 | 该平台请求/响应需特调；多数新平台不需要 |
| 余额 / 配额脚本 | platform.json `quota_url_match` + `quota_scripts` | 平台有上游查询 API（见 quota-coding-plan.md） |
| key 前缀识别 | platform.json `key_prefixes` | 平台 API key 有专属前缀（如 sk-ant-） |

---

## B. 加词表项后的分支

Go 侧 switch 有缺省分支，编译器不指路，逐项核对。

| 分支 / 派生 | 位置 | 加平台后 |
|---|---|---|
| 协议转换 | `internal/convert`（按 wire 协议分派） | 不补（平台类型不参与 wire 转换） |
| coding plan 请求体字段 | `internal/adapter/adapter.go::CodingPlanFields` | 仅注特殊 body 字段才补 |
| 客户端形态缺省 | `internal/platform/registry.go::ClientTypeFor` ↔ `src/domains/platforms/defaults.ts::clientTypeForProtocol` | 不补（跨层对称，禁单侧改） |
| 端点锁死 | `registry.go::endpointsLocked` ↔ `constants.ts` | 仅厂商直连（见 A 可选） |

---

## C. 路径 2 — 加新 wire 协议（A 全部 + 以下）

| # | 触点 | 位置 |
|---|---|---|
| 1 | 入站解析与出站构造 | `internal/convert/parse.go` / `outbound.go` |
| 2 | 应答与 SSE | `internal/convert/response.go` / `sse.go` |
| 3 | Protocol 词表 | `internal/platform/protocol.go` |
| 4 | wire 鉴权头 | `internal/proxy/forward.go::upstreamRequest` |
| 5 | 端点协议选项 + 显示名 | `src/domains/platforms/constants.ts` 的 `ENDPOINT_PROTOCOLS` + `PROTOCOL_LABELS`（两处同集） |
| 6 | 客户端形态缺省 | `ClientTypeFor` ↔ `defaults.ts::clientTypeForProtocol` |
| 7 | model schema 词表 | `src-tauri/defaults/registry/schema/` + `scripts/check-registry.mjs`（supported_protocols 词表两处对称） |

---

## D. coding plan / client_type

| 触点 | 位置 | 说明 |
|---|---|---|
| 独立协议标记 | platform.json 顶层 `is_coding_plan: true`（coding 套餐一律独立 code，**无 JSON 分支**） | `internal/router/order.go` 排序 + 前端徽标派生 |
| coding plan 请求体字段 | `internal/adapter/adapter.go::CodingPlanFields` | 仅特殊字段平台 |
| coding endpoint `client_type` | platform.json endpoints 内显式标注 | 🔴 匹配上游身份白名单（Kimi coding 只接 claude_code） |
| 客户端形态（全新身份才动） | `internal/rest/client_types.json` 与 `internal/proxy/client_types.json` + 指纹头 | 重活，先确认现有形态都不匹配 |

---

## E. 余额 / 配额查询（数据驱动，非代码）

| 触点 | 位置 | 改什么 |
|---|---|---|
| base_url 分派关键词 | platform.json `quota_url_match`（小写子串数组） | 数据驱动，禁代码硬编码（memory `no-hardcoded-platform-words`） |
| 查询脚本 | platform.json `quota_scripts`（变体数组，JS 语法，`http.get` / `ctx.apiKey`） | 返回 `{success, error, balance?, coding_plan?}`；模板见 quota-coding-plan.md |
| 执行 / 物化回落链 | `internal/quota/quota.go` + `internal/platform/registry.go::materializeQuotaScript` | 0 触点（已泛化） |
| 特例（唯一在代码里的） | `internal/quota/quota.go::QueryNewAPI` / `QueryDevin` | 一般不新增 |
| 价格 | registry `models/*.json` 的 `price` 子树（`internal/billing/price.go::Resolve` 消费） | 缺价走 fallback，非 0 |

---

## F. 0 触点（别误改）

| 不该改的 | 原因 |
|---|---|
| 前端预设常量（Platforms.tsx / defaults.ts / constants.ts 的平台列表） | 全部数据驱动派生，不存在硬编码预设 |
| `internal/platform/registry.go` 预设读取 | 数据来自插件包与镜像表，无需改代码 |
| 后端平台种子代码 | 不存在 |
| 平台专属 adapter 目录 | 不存在；新平台不建 |
| PricingTab / 定价 UI | 定价按模型条目键，与平台无关 |
