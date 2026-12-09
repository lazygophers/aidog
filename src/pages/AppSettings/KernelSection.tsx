import { useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { kernelApi, proxyApi, type KernelSettings } from "../../services/api";
import { Switch } from "@/components/ui/switch";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Ico } from "../../components/stats/insight";
import { StNote, StRow, StSec } from "../../components/settings/st";

/** 24 字节随机令牌（base64url）。 */
function randomToken(): string {
  const b = new Uint8Array(24);
  crypto.getRandomValues(b);
  return btoa(String.fromCharCode(...b)).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

/**
 * 管理接口设置（ADR 0010）：开关、可选凭据、当前地址。
 *
 * 管理接口挂在代理端口 /api/ 下（POST /api/rpc/<命令>、GET /api/events），只接受本机连接，
 * 与代理的「局域网访问」开关无关。
 */
export function KernelSection({ onSaved }: { onSaved?: () => void } = {}) {
  const { t } = useTranslation();
  const [settings, setSettings] = useState<KernelSettings | null>(null);
  const [token, setToken] = useState("");
  const [port, setPort] = useState<number | null>(null);
  const [error, setError] = useState("");
  const [saved, setSaved] = useState("");

  useEffect(() => {
    kernelApi
      .getSettings()
      .then((s) => {
        setSettings(s);
        setToken(s.auth_token);
      })
      .catch(() => setSettings({ api_enabled: true, auth_token: "" }));
    proxyApi.getSettings().then((p) => setPort(p.port)).catch(() => {});
  }, []);

  if (!settings) return null;

  const flash = (msg: string) => {
    setSaved(msg);
    setTimeout(() => setSaved(""), 2000);
  };

  const persist = async (next: KernelSettings) => {
    setError("");
    try {
      await kernelApi.setSettings(next);
      setSettings(next);
      flash(t("kernel.saved"));
      onSaved?.();
    } catch (e: any) {
      setError(typeof e === "string" ? e : e?.toString?.() ?? "");
    }
  };

  const addr = port !== null ? `http://127.0.0.1:${port}/api/rpc/<command>` : "";
  return (
    <StSec id="mgmt" first title={t("st.api.mgmt", "Management interface")} sub={t("st.api.mgmtDesc", "POST /api/rpc/<command> and GET /api/events (SSE) on the proxy port; identical on desktop and kernel builds.")}>
      <StRow title={t("kernel.enabled")} desc={t("kernel.enabledDesc")}>
        <Switch
          checked={settings.api_enabled}
          onCheckedChange={(v) => persist({ ...settings, api_enabled: v })}
        />
      </StRow>

      {port !== null && (
        <StRow title={t("kernel.address")} desc={t("kernel.loopbackOnly")}>
          <code className="st-code" data-testid="kernel-address">{addr}</code>
          <Button size="sm" variant="outline" data-testid="kernel-address-copy" onClick={() => { void navigator.clipboard?.writeText(addr); }}><Ico name="copy" />{t("apiCatalog.copy")}</Button>
        </StRow>
      )}

      <StRow top title={t("kernel.authToken")} desc={t("kernel.authTokenDesc")}>
        <Input
          type="password"
          value={token}
          placeholder={t("kernel.authTokenPlaceholder")}
          onChange={(e) => setToken(e.target.value)}
          data-testid="kernel-token-input"
          aria-label={t("kernel.authToken")}
          style={{ width: 260 }}
        />
        <Button size="sm" variant="outline" data-testid="kernel-token-generate" onClick={() => setToken(randomToken())}>{t("st.api.generate", "Generate")}</Button>
        <Button size="sm" data-testid="kernel-token-save" disabled={token === settings.auth_token} onClick={() => persist({ ...settings, auth_token: token })}>{t("action.save")}</Button>
      </StRow>
      {settings.api_enabled && !settings.auth_token && (
        <StNote>{t("st.api.noToken", "No access token is set: any program on this machine can call management commands, including ones that read platform keys. The web UI at /ui/ shows a login page once a token is set.")}</StNote>
      )}

      {(error || saved) && (
        <div className="st-hint" role={error ? "alert" : "status"}>{error || saved}</div>
      )}
    </StSec>
  );
}
