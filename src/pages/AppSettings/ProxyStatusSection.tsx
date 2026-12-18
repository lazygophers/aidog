import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { formatInteger, formatUptimeMs } from "../../utils/formatters";
import type { SystemSettings } from "./useSystemSettings";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent,
  AlertDialogDescription, AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Square } from "lucide-react";
import { RotateCw } from "lucide-react";
import { StBig, StField, StNote, StRow, StSec } from "../../components/settings/st";

/**
 * 代理服务区块：状态读数、端口与启停、随应用启动、局域网访问。
 * 「已运行」取 proxy_status_detail.started_at_ms，「今日请求」取今日 stats overview；取不到显示「—」。
 */
export function ProxyStatusSection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const [now, setNow] = useState(() => Date.now());
  const [stopConfirm, setStopConfirm] = useState(false);
  useEffect(() => { const id = setInterval(() => setNow(Date.now()), 30_000); return () => clearInterval(id); }, []);
  const {
    running, proxyPort, setProxyPort,
    handleProxyStart, handleProxyStop, handleProxyRestart, proxyStartError,
    autostart, bindLan, handleAutostartChange, handleBindLanChange,
  } = s;

  return (
    <StSec
      id="proxy"
      first
      title={t("st.system.proxy", "Proxy service")}
      sub={t("st.system.proxyDesc", "Listens on this machine; clients connect with a group token.")}
      right={!running ? (
        <Button size="sm" variant="default" onClick={handleProxyStart}>{t("proxy.start")}</Button>
      ) : (
        <Button size="sm" variant="outline" data-testid="proxy-stop" onClick={() => setStopConfirm(true)}><Square size={14} aria-hidden />{t("proxy.stop")}</Button>
      )}
    >
      <StBig
        testId="proxy-readout"
        items={[
          { key: "state", label: t("st.system.state", "Status"), value: (<><span className={`status-dot ${running ? "status-dot-active" : "status-dot-inactive"}`} />{running ? t("st.system.running", "Running") : t("proxy.stopped")}</>) },
          { key: "addr", label: t("st.system.listen", "Listen address"), value: <span>{running ? `127.0.0.1:${proxyPort}` : "—"}</span>, small: true },
          { key: "uptime", testId: "proxy-uptime", label: t("st.system.uptime", "Uptime"), value: running && s.startedAtMs ? formatUptimeMs(now - s.startedAtMs) : "—" },
          { key: "today", testId: "proxy-today", label: t("st.system.todayReq", "Requests today"), value: s.todayRequests != null ? formatInteger(s.todayRequests) : "—" },
        ]}
      />
      <StRow title={t("proxy.port")} desc={t("st.system.portDesc", "Editable while the proxy is stopped; the proxy keeps this port after a restart.")}>
        <Input type="number" min={1} max={65535} data-testid="proxy-port-input-main" aria-label={t("proxy.port")} value={proxyPort} onChange={(e) => setProxyPort(Number(e.target.value))} style={{ width: 96, textAlign: "end" }} />
        <Button size="sm" variant="outline" data-testid="proxy-restart" onClick={handleProxyRestart}><RotateCw size={14} aria-hidden />{t("st.system.restart", "Restart proxy")}</Button>
      </StRow>
      {proxyStartError && (
        <StNote kind="e" testId="proxy-start-error">
          <span>
            {proxyStartError.kind === "addr_in_use"
              ? t("proxy.startFailedPortInUse", "Port {{port}} is already in use, proxy did not start", { port: proxyStartError.port })
              : t("proxy.startFailedOther", "Failed to bind port {{port}}, proxy did not start", { port: proxyStartError.port })}
          </span>{" "}
          <Button size="sm" variant="outline" onClick={handleProxyStart}>{t("proxy.retry", "Retry")}</Button>
        </StNote>
      )}
      <StRow title={t("proxy.autostart")} desc={t("proxy.autostartDesc")}>
        <Switch checked={autostart} onCheckedChange={handleAutostartChange} />
      </StRow>
      <StRow title={t("proxy.bindLan")} desc={t("proxy.bindLanDesc")}>
        <Switch checked={bindLan} onCheckedChange={handleBindLanChange} />
      </StRow>
      {bindLan && <StNote>{t("proxy.bindLanSecurity")}</StNote>}

      <AlertDialog open={stopConfirm} onOpenChange={setStopConfirm}>
        <AlertDialogContent data-testid="proxy-stop-dialog">
          <AlertDialogHeader>
            <AlertDialogTitle>{t("proxy.stopConfirmTitle", "Stop the proxy?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("proxy.stopConfirmDesc", "Requests in progress are cut off, and Claude Code, Codex and other clients can't reach their platforms until you start it again.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="proxy-stop-cancel">{t("action.cancel", "Cancel")}</AlertDialogCancel>
            <AlertDialogAction data-testid="proxy-stop-confirm" onClick={() => { void handleProxyStop(); }}>
              {t("proxy.stopConfirmAction", "Stop proxy")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </StSec>
  );
}

/**
 * 出站代理区块（issue #64 T02，原「上游代理」）。
 * 无启用总开关：配置输入恒可见；「其它请求使用代理」独立开关（others_enabled，
 * 管不属于任何平台的出站请求）；「为全部平台开启」批量写各平台 extra.proxy_enabled。
 */
export function UpstreamProxySection({ s }: { s: SystemSettings }) {
  const { t } = useTranslation();
  const { proxyClient, handleProxyClientChange } = s;
  const { proxyAllConfirm, setProxyAllConfirm, proxyAllBusy, runEnableProxyForAll } = s;

  return (
    <StSec
      id="outbound"
      title={t("proxy.upstreamProxy")}
      sub={t("proxy.upstreamProxyDesc")}
      right={
        <Button data-testid="enable-proxy-all-button" size="sm" variant="outline" disabled={proxyAllBusy} onClick={() => setProxyAllConfirm(true)}>
          {proxyAllBusy ? t("proxy.enableForAllBusy", "Writing…") : t("proxy.enableForAllPlatforms", "Enable for all platforms")}
        </Button>
      }
    >
      <div className="st-fgrid c4">
        <StField label={t("proxy.proxyType", "Protocol")}>
          <Select value={proxyClient.proxy_type} onValueChange={(v) => handleProxyClientChange({ proxy_type: v })}>
            <SelectTrigger><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="socks5">SOCKS5</SelectItem>
              <SelectItem value="http">HTTP</SelectItem>
              <SelectItem value="https">HTTPS</SelectItem>
            </SelectContent>
          </Select>
        </StField>
        <StField label={t("proxy.proxyHost", "Host")}>
          <Input data-testid="proxy-host-input" value={proxyClient.host} onChange={(e) => handleProxyClientChange({ host: e.target.value })} placeholder="127.0.0.1" />
        </StField>
        <StField label={t("proxy.proxyPort", "Port")}>
          <Input data-testid="proxy-port-input" type="number" value={proxyClient.port} onChange={(e) => handleProxyClientChange({ port: Number(e.target.value) || 7890 })} placeholder="7890" />
        </StField>
        <span />
        <StField label={t("proxy.proxyUser", "Username")}>
          <Input value={proxyClient.username} onChange={(e) => handleProxyClientChange({ username: e.target.value })} placeholder={t("proxy.proxyUserPlaceholder", "Optional")} />
        </StField>
        <StField label={t("proxy.proxyPass", "Password")}>
          <Input type="password" value={proxyClient.password} onChange={(e) => handleProxyClientChange({ password: e.target.value })} placeholder={t("proxy.proxyPassPlaceholder", "Optional")} />
        </StField>
      </div>
      {proxyClient.proxy_type === "socks5" && (
        <StRow title={t("proxy.dnsOverProxy", "DNS over Proxy")} desc={t("proxy.dnsOverProxyDesc", "SOCKS5h: resolve DNS through the proxy")}>
          <Switch checked={proxyClient.dns_over_proxy} onCheckedChange={(c) => handleProxyClientChange({ dns_over_proxy: c })} />
        </StRow>
      )}
      <StRow top full title={t("proxy.noProxy", "Bypass List")} desc={t("proxy.noProxyDesc", "Comma-separated: domain suffixes, IPs, CIDRs; matching hosts connect directly")}>
        <Input value={proxyClient.no_proxy} onChange={(e) => handleProxyClientChange({ no_proxy: e.target.value })} placeholder={t("proxy.noProxyPlaceholder", "Empty = default: LAN, loopback, .cn, China platform domains")} style={{ width: "100%" }} />
      </StRow>
      <StRow title={t("proxy.othersUseProxy", "Use proxy for other requests")} desc={t("proxy.othersUseProxyDesc", "Outbound requests not tied to any platform, e.g. logo sync, MCP suggestions, skill installation")}>
        <Switch data-testid="others-use-proxy" checked={proxyClient.others_enabled} onCheckedChange={(c) => handleProxyClientChange({ others_enabled: c })} />
      </StRow>

      <AlertDialog open={proxyAllConfirm} onOpenChange={setProxyAllConfirm}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("proxy.enableForAllConfirmTitle", "Enable proxy for all platforms?")}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("proxy.enableForAllConfirmDesc", "This turns on \"Use proxy\" for every platform. The proxy address is not changed.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel data-testid="enable-proxy-all-cancel" onClick={() => setProxyAllConfirm(false)}>
              {t("action.cancel", "Cancel")}
            </AlertDialogCancel>
            <AlertDialogAction data-testid="enable-proxy-all-confirm" onClick={() => { void runEnableProxyForAll(); }}>
              {t("action.confirm", "Confirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </StSec>
  );
}
