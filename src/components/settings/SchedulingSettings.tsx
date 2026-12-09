// ─── Scheduling & Circuit Breaker Global Defaults UI ────────
// 全局调度策略 + 熔断默认设置面板（AppSettings「调度熔断」tab）。
// Platform 的 breaker_* 字段为 0 时继承本面板默认值；Group routing_mode 覆盖 default_routing_mode。
// 消费 GA 冻结的 services/api.ts 契约（schedulingApi / SchedulingBreakerSettings），只读不改。

import { useState, useEffect } from "react";
import { useTranslation } from "react-i18next";
import {
  schedulingApi,
  type SchedulingBreakerSettings,
  type RoutingMode,
} from "../../services/api";
import { routingModeLabel } from "../../domains/groups/routing";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { routingModeDesc } from "../../domains/groups/routing";
import { StNote, StPageHead, StRow, StSec } from "./st";

/** 设计稿顺序（两列行优先）：故障转移 / 健康感知 / 负载均衡 / 会话粘性 / 严格轮换 / 用量最少 / 余额最多 / 智能模式。 */
const MODE_ORDER: RoutingMode[] = ["failover", "health_aware", "load_balance", "sticky", "rotate", "usage", "pace", "smart"];

const DEFAULT_SETTINGS: SchedulingBreakerSettings = {
  default_routing_mode: "health_aware",
  breaker_failure_threshold: 5,
  breaker_half_open_max: 2,
  enabled: true,
  cache_affinity: false,
};

export function SchedulingSettingsTab() {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<SchedulingBreakerSettings>(DEFAULT_SETTINGS);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    (async () => {
      try {
        setSettings(await schedulingApi.getSettings());
      } catch (e) {
        console.error("get scheduling settings failed", e);
        setSettings(DEFAULT_SETTINGS);
      } finally {
        setLoading(false);
      }
    })();
  }, []);

  const persist = async (next: SchedulingBreakerSettings) => {
    setSettings(next);
    setError("");
    try {
      await schedulingApi.setSettings(next);
    } catch (e) {
      console.error("set scheduling settings failed", e);
      setError(String(e));
    }
  };

  const toggleEnabled = () => persist({ ...settings, enabled: !settings.enabled });
  const toggleCacheAffinity = () => persist({ ...settings, cache_affinity: !settings.cache_affinity });

  // 数字字段：钳为 ≥ 0 的整数后持久化（空 → 0）。
  const setNum = (key: "breaker_failure_threshold" | "breaker_half_open_max", v: string) =>
    persist({ ...settings, [key]: Math.max(0, Math.floor(Number(v) || 0)) });

  if (loading) {
    return (
      <div className="text-secondary" style={{ padding: 20 }}>
        {t("status.loading", "Loading...")}
      </div>
    );
  }

  return (
    <div data-testid="scheduling-settings">
      <StPageHead
        title={t("appSettings.schedulingTab")}
        sub={t("st.sched.sub", "Global default routing strategy and breaker thresholds. Groups and platforms can override them.")}
      />
      <StSec id="breaker" first title={t("st.sched.breaker", "Breaker and affinity")}>
        <StRow title={t("scheduling.masterToggle", "Circuit breaker master switch")} desc={t("scheduling.masterToggleDesc", "When off, the breaker is bypassed: failing platforms are no longer temporarily removed.")}>
          <Switch checked={settings.enabled} onCheckedChange={toggleEnabled} />
        </StRow>
        <StRow title={t("scheduling.cacheAffinity", "Cache affinity")} desc={t("scheduling.cacheAffinityDesc", "Keep conversations pinned to the platform that served them while cache hits continue; unbinds after two consecutive cache-less responses")}>
          <Switch checked={settings.cache_affinity} onCheckedChange={toggleCacheAffinity} />
        </StRow>
      </StSec>

      <StSec id="routing" title={t("scheduling.defaultRoutingMode", "Default routing mode")} sub={t("scheduling.defaultRoutingModeDesc", "Global default strategy used when a group does not specify its own.")}>
        <div className="st-cards c2" role="radiogroup" aria-label={t("scheduling.defaultRoutingMode", "Default routing mode")}>
          {MODE_ORDER.map((m) => (
            <button
              key={m}
              type="button"
              role="radio"
              aria-checked={settings.default_routing_mode === m}
              className={`st-opt${settings.default_routing_mode === m ? " on" : ""}`}
              data-testid={`routing-mode-${m}`}
              onClick={() => persist({ ...settings, default_routing_mode: m as RoutingMode })}
            >
              <b>{routingModeLabel(t, m)}<span className="rd0" /></b>
              <small>{routingModeDesc(t, m)}</small>
            </button>
          ))}
        </div>
      </StSec>

      <StSec id="breaker-defaults" title={t("scheduling.breakerDefaults", "Global breaker defaults")} sub={t("scheduling.breakerDefaultsDesc", "Default breaker thresholds used when a platform does not override them (empty / 0).")}>
        <div style={{ opacity: settings.enabled ? 1 : 0.55 }}>
          <StRow title={t("platform.breakerFailureThreshold", "Failure threshold")}>
            <Input type="number" min={0} style={{ width: 96 }} value={settings.breaker_failure_threshold} onChange={(e) => setNum("breaker_failure_threshold", e.target.value)} />
          </StRow>
          <StRow title={t("platform.breakerHalfOpenMax", "Half-open probes")}>
            <Input type="number" min={0} style={{ width: 96 }} value={settings.breaker_half_open_max} onChange={(e) => setNum("breaker_half_open_max", e.target.value)} />
          </StRow>
        </div>
      </StSec>

      {error && <StNote kind="e"><span style={{ wordBreak: "break-all" }}>{error}</span></StNote>}
    </div>
  );
}
