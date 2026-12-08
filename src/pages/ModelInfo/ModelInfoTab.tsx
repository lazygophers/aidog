// 「模型信息」页（原 PricingTab 位置）：兜底单价设置 + 模型维度 / 平台维度双 tab 列表 + 详情弹窗。
// 远程同步已删（2026-10-21 registry 只读内置）：registry-updated 事件现由启动灌种 emit。
//
// 数据源：`model_info_snapshot` 一次 RPC 拿全（聚合行 + 平台预设），前端不做二次拼装、不分页请求；
// 平台展示名 / logo 走 registry 读取层（getProtocolLabelMap / ProtocolLogo），UI 不再写回落分支。

import { useCallback, useEffect, useMemo, useState } from "react";
import { useTranslation } from "react-i18next";
import {
  modelInfoApi,
  priceSyncApi,
  onRegistryUpdated,
  type ModelEntry,
  type ModelEntryGroup,
  type ModelInfoSnapshot,
  type PriceSyncSettings,
  type Protocol,
} from "../../services/api";
import { useProtocolLabelMap } from "../../domains/platforms/useProtocolMeta";
import { ProtocolLogo } from "../../domains/platforms/ProtocolLogo";
import { F } from "../../domains/shared/tokens";
import { useReveal } from "../../components/shared";
import { IconClose } from "../../components/icons";
import { Badge } from "@/components/ui/badge";
import { StPageHead, StRow, StSec } from "../../components/settings/st";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { usePageTab } from "../../utils/pageTabs";
import { ModelDetailDialog } from "./ModelDetailDialog";
import { CostSimulator } from "./CostSimulator";
import { CAPABILITIES, CapabilityBadges, capabilityLabel } from "./CapabilityBadges";
import { PAGE_SIZE_OPTIONS, Pagination } from "./Pagination";
import { ModelNameCell } from "./ModelName";
import { fmtPricePerM, fmtTokens, parsePriceData } from "./priceData";
import { useDisplayCurrency } from "../../utils/displayCurrency";

// radix Select 的 SelectItem value="" 会抛错 → __none__ 哨兵映射回「不筛选」
const NONE = "__none__";

const DEFAULT_SYNC_SETTINGS: PriceSyncSettings = {
  registry_last_updated: 0,
  fallback_input_price: 3.0,
  fallback_output_price: 3.0,
};

export function ModelInfoTab() {
  const pageTab = usePageTab("settings/pricing");
  const { t, i18n } = useTranslation();
  const [snapshot, setSnapshot] = useState<ModelInfoSnapshot | null>(null);
  const labelMap = useProtocolLabelMap(i18n.language);
  const [loading, setLoading] = useState(true);
  const [message, setMessage] = useState("");
  const [settings, setSettings] = useState<PriceSyncSettings>(DEFAULT_SYNC_SETTINGS);

  // ── 筛选 / 分页 / 选中 ──
  const [query, setQuery] = useState("");
  const [platformFilter, setPlatformFilter] = useState("");
  const [capabilityFilter, setCapabilityFilter] = useState("");
  const [officialOnly, setOfficialOnly] = useState(false);
  const [pageSize, setPageSize] = useState(50);
  const [page, setPage] = useState(1);
  const [jumpPage, setJumpPage] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [activePlatform, setActivePlatform] = useState<string | null>(null);

  const filterCard = useReveal<HTMLDivElement>(80);

  const load = useCallback(async (silent = false) => {
    if (!silent) setLoading(true);
    try {
      const snap = await modelInfoApi.snapshot();
      setSnapshot(snap);
    } catch (e) {
      console.error(e);
      if (!silent) setMessage(String(e));
    }
    if (!silent) setLoading(false);
  }, []);

  useEffect(() => { load(); }, [load]);

  // 启动灌种落库有变更（Rust emit "registry-updated"）→ 静默重拉 snapshot：
  // 停留本页也能看到新数据，不闪 loading、不清筛选。
  useEffect(() => onRegistryUpdated(() => { load(true); }), [load]);

  useEffect(() => {
    priceSyncApi.get().then(setSettings).catch(() => { /* 用默认值 */ });
  }, []);


  const groups = useMemo(() => snapshot?.groups ?? [], [snapshot]);

  /** platform_code → 该平台全部模型条目（平台维度 tab 的数据源，由聚合行反向展开）。 */
  const byPlatform = useMemo(() => {
    const m = new Map<string, ModelEntry[]>();
    for (const g of groups) {
      for (const e of g.entries) {
        const list = m.get(e.platform_code);
        if (list) list.push(e);
        else m.set(e.platform_code, [e]);
      }
    }
    for (const list of m.values()) list.sort((a, b) => a.model_id.localeCompare(b.model_id));
    return m;
  }, [groups]);

  /** `index.json` 的 pricing_only 来源（litellm / meta / mistral）：只提供比价条目，
   *  没有 platform.json，用户在平台页根本选不到，不能出现在平台筛选与平台维度列表里。 */
  const pricingOnly = useMemo(
    () => new Set(snapshot?.pricing_only ?? []),
    [snapshot],
  );

  const platformCodes = useMemo(
    () => [...byPlatform.keys()]
      .filter(code => !pricingOnly.has(code))
      .sort((a, b) => (labelMap[a] ?? a).localeCompare(labelMap[b] ?? b)),
    [byPlatform, labelMap, pricingOnly],
  );

  const hasFilter = !!(query.trim() || platformFilter || capabilityFilter || officialOnly);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    return groups.filter(g => {
      if (platformFilter && !g.entries.some(e => e.platform_code === platformFilter)) return false;
      if (capabilityFilter && !g.entries.some(e => e.capabilities.includes(capabilityFilter))) return false;
      if (officialOnly && !g.entries.some(e => e.official)) return false;
      if (!q) return true;
      if (g.display_name.toLowerCase().includes(q)) return true;
      if (g.canonical_model.toLowerCase().includes(q)) return true;
      return g.entries.some(e => e.model_id.toLowerCase().includes(q));
    });
  }, [groups, query, platformFilter, capabilityFilter, officialOnly]);

  useEffect(() => { setPage(1); }, [query, platformFilter, capabilityFilter, officialOnly, pageSize]);

  const totalPages = Math.max(1, Math.ceil(filtered.length / pageSize));
  const currentPage = Math.min(page, totalPages);
  const pageRows = useMemo(
    () => filtered.slice((currentPage - 1) * pageSize, currentPage * pageSize),
    [filtered, currentPage, pageSize],
  );

  const selectedGroup = useMemo(
    () => groups.find(g => g.canonical_model === selected) ?? null,
    [groups, selected],
  );

  const updateSettings = async (partial: Partial<PriceSyncSettings>) => {
    const next = { ...settings, ...partial };
    setSettings(next);
    try {
      await priceSyncApi.set(next);
    } catch (e) { setMessage(String(e)); }
  };

  const clearFilter = () => {
    setQuery("");
    setPlatformFilter("");
    setCapabilityFilter("");
    setOfficialOnly(false);
  };

  const handleJumpPage = () => {
    const p = parseInt(jumpPage, 10);
    if (p >= 1 && p <= totalPages) { setPage(p); setJumpPage(""); }
  };

  return (
    <div data-testid="model-info">
      <StPageHead
        title={t("appSettings.modelInfoTab")}
        sub={t("st.pricing.sub", "Built-in read-only model and price catalog, used for cost estimates and routing; it updates with the app and installed platform plugins, with no remote sync.")}
      />
      <StSec id="fallback" first title={t("modelInfo.fallback")} sub={t("st.pricing.fallbackDesc", "Used to estimate cost when a platform has no entry for a model; entries priced at 0 and not marked free fall back too.")}>
        <StRow title={t("st.pricing.fallbackRow", "Fallback price $ / M tokens")}>
          <Input
            type="number" min={0} step={0.1}
            value={settings.fallback_input_price}
            aria-label={t("modelInfo.input")}
            onChange={(e) => updateSettings({ fallback_input_price: Math.max(0, Number(e.target.value)) })}
            style={{ width: 96 }}
          />
          <span className="st-hint">{t("modelInfo.input")}</span>
          <Input
            type="number" min={0} step={0.1}
            value={settings.fallback_output_price}
            aria-label={t("modelInfo.output")}
            onChange={(e) => updateSettings({ fallback_output_price: Math.max(0, Number(e.target.value)) })}
            style={{ width: 96 }}
          />
          <span className="st-hint">{t("modelInfo.output")}</span>
        </StRow>
      </StSec>

      <StSec id="catalog" title={t("st.pricing.catalog", "Model catalog")}>
      {/* 筛选栏（两个 tab 共用；平台维度下平台下拉退化为左侧平台列表的选中态） */}
      <div ref={filterCard.ref} style={{ display: "flex", flexWrap: "wrap", gap: 10, alignItems: "center", margin: "6px 0 10px" }}>
        <Input
          placeholder={t("modelInfo.searchPlaceholder")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          style={{ flex: "1 1 180px" }}
        />
        <Select value={platformFilter || NONE} onValueChange={(v) => setPlatformFilter(v === NONE ? "" : v)}>
          <SelectTrigger style={{ width: 170 }}>
            <SelectValue placeholder={t("modelInfo.allPlatforms")} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NONE}>{t("modelInfo.allPlatforms")}</SelectItem>
            {platformCodes.map(code => (
              <SelectItem key={code} value={code}>{labelMap[code] ?? code}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={capabilityFilter || NONE} onValueChange={(v) => setCapabilityFilter(v === NONE ? "" : v)}>
          <SelectTrigger style={{ width: 150 }}>
            <SelectValue placeholder={t("modelInfo.allCapabilities")} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={NONE}>{t("modelInfo.allCapabilities")}</SelectItem>
            {CAPABILITIES.map(c => (
              <SelectItem key={c} value={c}>{capabilityLabel(t, c)}</SelectItem>
            ))}
          </SelectContent>
        </Select>
        <label style={{ display: "inline-flex", alignItems: "center", gap: 6, fontSize: 14 }}>
          <Switch checked={officialOnly} onCheckedChange={setOfficialOnly} />
          {t("modelInfo.officialOnly")}
        </label>
        {hasFilter && (
          <Button variant="ghost" size="sm" onClick={clearFilter}>
            <span style={{ display: "inline-flex", alignItems: "center", gap: 4 }}><IconClose size={11} /> {t("modelInfo.clearFilter")}</span>
          </Button>
        )}
      </div>

      {loading ? (
        <div className="text-secondary" style={{ padding: 20 }}>{t("status.loading")}</div>
      ) : groups.length === 0 ? (
        <div className="st-empty" style={{ textAlign: "center" }}>{t("modelInfo.empty")}</div>
      ) : (
        <Tabs value={pageTab.tab} onValueChange={(v) => pageTab.setTab(v)}>
          <TabsList>
            <TabsTrigger value="models">{t("modelInfo.tabModels")}</TabsTrigger>
            <TabsTrigger value="platforms">{t("modelInfo.tabPlatforms")}</TabsTrigger>
            <TabsTrigger value="simulator">{t("simulator.tab")}</TabsTrigger>
          </TabsList>

          <TabsContent value="models">
            <div style={{ display: "flex", flexDirection: "column", gap: 12 }}>
              <div className="st-tw">
                <Table style={{ fontSize: F.small }}>
                  <TableHeader>
                    <TableRow>
                      <Th>{t("modelInfo.colModel")}</Th>
                      <Th>{t("modelInfo.colPlatform")}</Th>
                      <Th>{t("modelInfo.colCapabilities")}</Th>
                      <Th>{t("modelInfo.colContext")}</Th>
                      <Th>{t("modelInfo.colInput")}</Th>
                      <Th>{t("modelInfo.colOutput")}</Th>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {pageRows.map(g => (
                      <ModelRow
                        key={g.canonical_model}
                        group={g}
                        labelMap={labelMap}
                        onOpen={() => setSelected(g.canonical_model)}
                      />
                    ))}
                  </TableBody>
                </Table>
              </div>
              <Pagination
                currentPage={currentPage}
                totalPages={totalPages}
                total={filtered.length}
                pageSize={pageSize}
                pageSizeOptions={PAGE_SIZE_OPTIONS}
                jumpPage={jumpPage}
                onJumpPageChange={setJumpPage}
                onJump={handleJumpPage}
                onPageSizeChange={ps => { setPageSize(ps); setPage(1); }}
                onPageChange={setPage}
              />
            </div>
          </TabsContent>

          <TabsContent value="platforms">
            <PlatformPane
              platformCodes={platformCodes}
              byPlatform={byPlatform}
              labelMap={labelMap}
              active={activePlatform}
              onSelect={setActivePlatform}
              query={query}
            />
          </TabsContent>

          <TabsContent value="simulator">
            <CostSimulator groups={groups} labelMap={labelMap} />
          </TabsContent>
        </Tabs>
      )}

      </StSec>

      <ModelDetailDialog group={selectedGroup} labelMap={labelMap} pricingOnly={pricingOnly} onClose={() => setSelected(null)} />

      {message && <div className="st-hint">{message}</div>}
    </div>
  );
}

/** 模型维度一行：统一模型名 + 代表条目（primary_platform）的能力/上下文/价格。 */
function ModelRow({ group, labelMap, onOpen }: {
  group: ModelEntryGroup;
  labelMap: Record<string, string>;
  onOpen: () => void;
}) {
  useDisplayCurrency();
  const { t } = useTranslation();
  const primary = group.entries.find(e => e.platform_code === group.primary_platform) ?? group.entries[0];
  const price = parsePriceData(primary?.price_data ?? "");
  const extra = group.entries.length - 1;

  return (
    <TableRow
      
      style={{ cursor: "pointer" }}
      onClick={onOpen}
      title={group.canonical_model}
    >
      <Td>
        <ModelNameCell canonicalModel={group.canonical_model} />
      </Td>
      <Td>
        <span style={{ display: "inline-flex", alignItems: "center", gap: 6 }}>
          {primary && <ProtocolLogo protocol={primary.platform_code as Protocol} size={16} />}
          <span style={{ fontSize: F.small }}>
            {primary ? (labelMap[primary.platform_code] ?? primary.platform_code) : "-"}
          </span>
          {primary?.official && (
            <Badge variant="secondary" style={{ fontSize: 14, padding: "1px 5px", border: "none" }}>
              {t("modelInfo.official")}
            </Badge>
          )}
          {extra > 0 && (
            <span className="text-tertiary" style={{ fontSize: 14 }}>
              {t("modelInfo.morePlatforms").replace("{count}", String(extra))}
            </span>
          )}
        </span>
      </Td>
      <Td><CapabilityBadges capabilities={primary?.capabilities ?? []} /></Td>
      <Td><span className="text-secondary" style={{ fontSize: F.small }}>{fmtTokens(primary?.context_window)}</span></Td>
      <Td>{fmtPricePerM(price.input, price.currency)}</Td>
      <Td>{fmtPricePerM(price.output, price.currency)}</Td>
    </TableRow>
  );
}

/** 平台维度：左侧平台清单（logo + 名称 + 模型数），右侧该平台全部模型条目。 */
function PlatformPane({ platformCodes, byPlatform, labelMap, active, onSelect, query }: {
  platformCodes: string[];
  byPlatform: Map<string, ModelEntry[]>;
  labelMap: Record<string, string>;
  active: string | null;
  onSelect: (code: string) => void;
  query: string;
}) {
  const { t } = useTranslation();
  const q = query.trim().toLowerCase();
  const visibleCodes = q
    ? platformCodes.filter(c => c.includes(q) || (labelMap[c] ?? "").toLowerCase().includes(q))
    : platformCodes;
  const current = active && byPlatform.has(active) ? active : null;
  const entries = current ? (byPlatform.get(current) ?? []) : [];

  return (
    <div style={{ display: "flex", gap: 12, alignItems: "flex-start", flexWrap: "wrap" }}>
      <div style={{ flex: "0 0 220px", maxHeight: 520, overflow: "auto", padding: 6, borderInlineEnd: "1px solid var(--border)" }}>
        {visibleCodes.map(code => (
          <button
            key={code}
            onClick={() => onSelect(code)}
            style={{
              width: "100%", display: "flex", alignItems: "center", gap: 8, padding: "6px 8px",
              background: code === current ? "var(--accent-subtle)" : "transparent",
              border: "none", borderRadius: "var(--radius-sm)", cursor: "pointer",
              // 选中态只靠 13% 透明的 accent-subtle 底色，浅色模式下几乎看不出选了哪一项；
              // 补一条 accent 竖线 + 文字提权，两种模式下都能一眼定位。
              boxShadow: code === current ? "inset 2px 0 0 var(--accent)" : "none",
              color: code === current ? "var(--accent)" : "inherit",
              fontWeight: code === current ? 600 : 400,
              textAlign: "start",
            }}
          >
            <ProtocolLogo protocol={code as Protocol} size={16} />
            <span style={{ fontSize: F.small, flex: 1, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {labelMap[code] ?? code}
            </span>
            <span className="text-tertiary" style={{ fontSize: 14 }}>{byPlatform.get(code)?.length ?? 0}</span>
          </button>
        ))}
      </div>

      <div className="st-tw" style={{ flex: "1 1 420px" }}>
        {current === null ? (
          <div className="text-tertiary" style={{ padding: 30, textAlign: "center", fontSize: F.hint }}>
            {t("modelInfo.selectPlatform")}
          </div>
        ) : (
          <Table style={{ fontSize: F.small }}>
            <TableHeader>
              <TableRow>
                <Th>{t("modelInfo.colModel")}</Th>
                <Th>{t("modelInfo.colCapabilities")}</Th>
                <Th>{t("modelInfo.colContext")}</Th>
                <Th>{t("modelInfo.colInput")}</Th>
                <Th>{t("modelInfo.colOutput")}</Th>
              </TableRow>
            </TableHeader>
            <TableBody>
              {entries.map(e => {
                const price = parsePriceData(e.price_data);
                return (
                  <TableRow key={e.model_id} >
                    <Td>
                      <ModelNameCell canonicalModel={e.canonical_model} />
                    </Td>
                    <Td><CapabilityBadges capabilities={e.capabilities} /></Td>
                    <Td><span className="text-secondary" style={{ fontSize: F.small }}>{fmtTokens(e.context_window)}</span></Td>
                    <Td>{fmtPricePerM(price.input, price.currency)}</Td>
                    <Td>{fmtPricePerM(price.output, price.currency)}</Td>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </div>
    </div>
  );
}

function Th({ children }: { children: React.ReactNode }) {
  return (
    <TableHead style={{
      padding: "8px 12px", fontWeight: 600,
      color: "var(--text-secondary)", whiteSpace: "nowrap", fontSize: 14, height: "auto",
    }}>
      {children}
    </TableHead>
  );
}

function Td({ children }: { children: React.ReactNode }) {
  return <TableCell style={{ padding: "8px 12px", whiteSpace: "nowrap" }}>{children}</TableCell>;
}
