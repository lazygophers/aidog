import { useCallback, useEffect, useState } from "react";
import { useTranslation } from "react-i18next";
import { kernelApi, type ApiCallLog } from "../../services/api";
import { formatDateTime, formatDurationMs } from "../../utils/formatters";
import { Button } from "@/components/ui/button";
import { StSec } from "../../components/settings/st";

/** 最近的管理接口调用记录（只含元数据，不含请求与响应正文，保留 7 天）。 */
export function ApiCallLogSection({ refreshKey = 0 }: { refreshKey?: number }) {
  const { t } = useTranslation();
  const [rows, setRows] = useState<ApiCallLog[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [failMsg, setFailMsg] = useState("");

  const load = useCallback(() => {
    setFailed(false);
    kernelApi
      .callLog(100)
      .then(setRows)
      .catch((e) => {
        setRows([]);
        setFailMsg(String(e));
        setFailed(true);
      });
  }, []);

  useEffect(load, [load, refreshKey]);

  const state = rows === null ? "loading" : failed ? "error" : rows.length === 0 ? "empty" : "ready";

  return (
    <StSec
      id="call-log"
      title={t("apiCallLog.title")}
      sub={t("apiCallLog.desc")}
      testId="api-call-log"
      extra={{ "data-state": state }}
      right={<Button type="button" size="sm" variant="outline" data-testid="api-call-log-refresh" onClick={load}>{t("apiCallLog.refresh")}</Button>}
    >
      {failed && (
        <div className="st-empty" data-testid="api-call-log-error">
          {t("apiCallLog.loadFailed", { err: failMsg })}{" "}
          <Button type="button" size="sm" variant="outline" data-testid="api-call-log-retry" onClick={load}>{t("action.retry", "Retry")}</Button>
        </div>
      )}
      {state === "empty" && <div className="st-empty" data-testid="api-call-log-empty">{t("apiCallLog.empty")}</div>}
      {state === "ready" && rows && (
        <div className="st-tw">
          <table className="st-tb">
            <thead>
              <tr>
                <th>{t("apiCallLog.colTime")}</th>
                <th>{t("apiCallLog.colCommand")}</th>
                <th>{t("apiCallLog.colResult")}</th>
                <th>{t("apiCallLog.colDuration")}</th>
                <th>{t("apiCallLog.colUserAgent")}</th>
                <th>{t("apiCallLog.colSource")}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id} data-testid={`api-call-log-row-${r.id}`} data-state={r.success ? "ok" : "failed"} data-source={r.source}>
                  <td className="num">{formatDateTime(r.created_at)}</td>
                  <td><code className="mono">{r.command}</code></td>
                  <td><span className={`st-tg ${r.success ? "ok" : "e"} mono`}>{`${r.status_code} ${r.success ? t("apiCallLog.resultOk") : t("apiCallLog.resultFailed")}`}</span></td>
                  <td className="num">{formatDurationMs(r.duration_ms)}</td>
                  <td style={{ maxWidth: 220, overflow: "hidden", textOverflow: "ellipsis" }} title={r.user_agent}>{r.user_agent || "-"}</td>
                  <td>{r.source === "settings_test" ? t("apiCallLog.sourceSettingsTest") : t("apiCallLog.sourceThirdParty")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </StSec>
  );
}
