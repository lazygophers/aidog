// formSectionsEndpoints — 编辑页 Endpoints 大分区，从 formSections.tsx 拆出控制行数。
// ponytail: ModelsSection 已被 ModelsMatrixSection 取代（PRD 07-09 合并矩阵 card）。
import type { TFunction } from "i18next";
import { useTranslation } from "react-i18next";
import {
  type Protocol, type ClientType,
} from "../../services/api";
import {
  ENDPOINT_PROTOCOLS,
  ENDPOINTS_LOCKED_PROTOCOLS,
  defaultClientForProtocol,
} from "../../domains/platforms";
import { useClientTypeOptions } from "../../domains/platforms/useProtocolMeta";
import { FormSection, draftSetter } from "./formSections";
import type { PlatformDraft } from "../../domains/platforms/platformDraft";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue,
} from "@/components/ui/select";

export function EndpointsSection({ draft, patch, protocol, t }: {
  draft: PlatformDraft;
  patch: (p: Partial<PlatformDraft>) => void;
  /** 平台主协议：厂商直连平台（ENDPOINTS_LOCKED_PROTOCOLS）端点锁死只读 */
  protocol: Protocol;
  t: TFunction;
}) {
  const endpoints = draft.endpoints;
  const setEndpoints = draftSetter(draft, patch, "endpoints");
  const { i18n } = useTranslation();
  const locked = ENDPOINTS_LOCKED_PROTOCOLS.has(protocol);
  // CLIENT_TYPES 删除（JSON 派生）：共享 hook（useClientTypeOptions）— useState 空初始
  // + cancelled flag + locale key，切语言重拉派生层。选项 = 词表（get_client_vocab）∩
  // 有出站定义的码（get_client_types_json），封装在 buildClientTypesFromPresets 内。
  const clientTypeOptions = useClientTypeOptions(i18n.language, (k, fb) => t(k, fb));

  return (
    <FormSection
      title={t("platform.endpoints", "Protocol Endpoints")}
      desc={locked
        ? t("platform.endpointsLockedHint", "Vendor platform endpoints are built-in and cannot be modified")
        : t("platform.endpointsHint", "Additional protocols this platform supports with different base URLs")}
      action={locked ? undefined : (
        <Button
          variant="ghost"
          size="sm"
          style={{ fontSize: 14, gap: 4, padding: "4px 10px", color: "var(--accent)" }}
          onClick={() => {
            setEndpoints([...endpoints, { protocol: "openai" as Protocol, base_url: "", client_type: defaultClientForProtocol("openai"), coding_plan: false }]);
          }}
        >
          + {t("platform.addEndpoint", "Add Endpoint")}
        </Button>
      )}
    >
      {endpoints.length === 0 && (
        <div style={{ fontSize: 14, color: "var(--text-tertiary)", padding: "4px 0", fontStyle: "italic" }}>
          {t("platform.noEndpoints", "No additional endpoints")}
        </div>
      )}
      {endpoints.map((ep, idx) => (
        <div key={idx} className="pe-endpoint">
          <Select
            value={ep.protocol}
            onValueChange={(newProto) => {
              const ct = defaultClientForProtocol(newProto as Protocol);
              setEndpoints((prev) => {
                const next = [...prev];
                next[idx] = { ...next[idx], protocol: newProto as Protocol, client_type: ct };
                return next;
              });
            }}
          >
            <SelectTrigger className="input" data-testid={`pe-ep-protocol-${idx}`} aria-label={t("platform.protocol", "Protocol")} style={{ width: 120, flexShrink: 0 }} disabled={locked}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {ENDPOINT_PROTOCOLS.map((p) => (
                <SelectItem key={p.value} value={p.value}>{p.label}</SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Input
            className="input"
            aria-label="Endpoint Base URL"
            placeholder="Endpoint Base URL"
            value={ep.base_url}
            disabled={locked}
            onChange={(e) => {
              const next = [...endpoints];
              next[idx] = { ...next[idx], base_url: e.target.value };
              setEndpoints(next);
            }}
          />
          <Select
            value={ep.client_type || "default"}
            onValueChange={(v) => {
              const next = [...endpoints];
              next[idx] = { ...next[idx], client_type: v as ClientType };
              setEndpoints(next);
            }}
          >
            <SelectTrigger className="input" data-testid={`pe-ep-client-${idx}`} aria-label={t("platform.clientType", "Client Type")} style={{ width: 140, flexShrink: 0 }} title={t("platform.clientType", "Client Type")} disabled={locked}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {/* 默认条目（group === ""）：单独置顶，沿用 platform.mockDefault i18n 文案 */}
              {clientTypeOptions
                .filter((c) => c.group === "")
                .map((c) => (
                  <SelectItem key={c.value} value={c.value}>
                    {t("platform.mockDefault", c.label)}
                  </SelectItem>
                ))}
              {/* 分组条目：按 group SelectGroup 聚合（Claude Code / Codex / IDE） */}
              {Object.entries(
                clientTypeOptions
                  .filter((c) => c.group !== "")
                  .reduce<Record<string, typeof clientTypeOptions>>((acc, c) => {
                    (acc[c.group] ||= []).push(c);
                    return acc;
                  }, {}),
              ).map(([group, items]) => (
                <SelectGroup key={group}>
                  <SelectLabel>{group}</SelectLabel>
                  {items.map((c) => (
                    <SelectItem key={c.value} value={c.value}>{c.label}</SelectItem>
                  ))}
                </SelectGroup>
              ))}
            </SelectContent>
          </Select>
          {/* Coding Plan 开关 */}
          <Button
            variant="ghost"
            size="icon"
            disabled={locked}
            style={{
              flexShrink: 0,
              width: 28, height: 28, minWidth: 28,
              padding: 0,
              fontSize: 14, fontWeight: 700,
              color: ep.coding_plan ? "var(--color-success)" : "var(--text-tertiary)",
              background: ep.coding_plan ? "color-mix(in srgb, var(--color-success) 8%, transparent)" : "transparent",
              border: `1px solid ${ep.coding_plan ? "color-mix(in srgb, var(--color-success) 25%, transparent)" : "var(--border)"}`,
              borderRadius: "var(--radius-sm)",
            }}
            title={ep.coding_plan ? "Coding Plan ON" : "Coding Plan"}
            onClick={() => {
              const next = [...endpoints];
              next[idx] = { ...next[idx], coding_plan: !next[idx].coding_plan };
              setEndpoints(next);
            }}
          >
            C
          </Button>
          {!locked && (
          <Button
            variant="ghost"
            size="icon"
            className="btn-danger"
            style={{ flexShrink: 0, color: "var(--color-danger)" }}
            onClick={() => setEndpoints(endpoints.filter((_, i) => i !== idx))}
          >
            <svg width="14" height="14" viewBox="0 0 14 14" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M2 4h10M5 4V2h4v2M4 4v8a1 1 0 001 1h4a1 1 0 001-1V4" />
            </svg>
          </Button>
          )}
        </div>
      ))}
    </FormSection>
  );
}
