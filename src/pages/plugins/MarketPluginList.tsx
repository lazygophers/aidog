// 插件市场条目列表：插件清单 tab 与市场详情共用。
// 行首是验真等级（信任标识），版本 / 来源市场降为灰色元信息；安装先弹确认，安装中只禁本行，成功后给去向提示。
import { useState, type ReactNode } from "react";
import { useTranslation } from "react-i18next";
import { Av } from "../Mcp/wb";
import { TableWrap } from "../../components/stats/insight";
import "./pl.css";
import { installBlockedBy, marketErrorText, pluginMarketApi, type MarketPluginRow } from "../../services/api/pluginMarket";
import { pickLocalized } from "../../utils/localizedText";
import { InstallConfirmDialog } from "./InstallConfirmDialog";
import { hasUpdate, useGoPlatforms } from "./marketUtil";
import { VerifyBadge } from "./VerifyBadge";

export const SOURCE_KEYS: Record<string, string> = {
  bundled: "plugins.sourceBundled",
  builtin: "plugins.sourceBuiltin",
  sideload: "plugins.sourceSideload",
  official_catalog: "plugins.sourceOfficialCatalog",
  market: "plugins.sourceMarket",
};

export function MarketPluginList({ rows, marketName, showMarket = false, onInstalled, onOpenInstalled, extraRows }: {
  rows: MarketPluginRow[];
  /** 追加在表末的 <tr>（已装但不在任何市场的包）。 */
  extraRows?: ReactNode;
  marketName: (marketId: string) => string;
  /** 每行元信息里显示来源市场（插件清单 tab）；市场详情内不显示。 */
  showMarket?: boolean;
  onInstalled: () => void;
  /** 点「已安装 vX」跳到该包的已安装详情。 */
  onOpenInstalled?: (packageId: string) => void;
}) {
  const { t, i18n } = useTranslation();
  const goPlatforms = useGoPlatforms();
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const [pending, setPending] = useState<MarketPluginRow | null>(null);
  const [notice, setNotice] = useState<{ name: string; version: string } | null>(null);
  const [error, setError] = useState("");

  const install = async (row: MarketPluginRow) => {
    setPending(null);
    setBusyKey(`${row.market_id}:${row.id}`);
    setError("");
    setNotice(null);
    try {
      await pluginMarketApi.install(row.market_id, row.id);
      setNotice({ name: pickLocalized(row.name, i18n.language) || row.id, version: row.version });
      onInstalled();
    } catch (e) {
      setError(marketErrorText(e, t));
    } finally {
      setBusyKey(null);
    }
  };

  return (
    <div className="flex flex-col gap-2" data-testid="market-plugin-list">
      {error && <p role="alert" className="wb-msg err" data-testid="market-install-error">{error}</p>}
      {notice && (
        <div role="status" data-testid="market-install-notice" className="wb-msg ok" style={{ display: "flex", alignItems: "center", gap: 10, flexWrap: "wrap" }}>
          <span style={{ flex: 1, minWidth: 0 }}>{t("plugins.market.installDone", { name: notice.name, version: notice.version })}</span>
          <button type="button" className="ins-btn g" data-testid="market-install-goto-platforms" onClick={goPlatforms}>
            {t("plugins.market.goPlatforms")}
          </button>
          <button type="button" className="ins-btn g ic" aria-label={t("common.close")} onClick={() => setNotice(null)}>×</button>
        </div>
      )}
      <TableWrap>
        <table className="ins-lt pl-fixed">
          <colgroup><col /><col style={{ width: 150 }} /><col style={{ width: 150 }} /><col style={{ width: 110 }} /><col style={{ width: 290 }} /></colgroup>
          <thead>
            <tr>
              <th>{t("plugins.entryColId")}</th>
              <th>{t("plugins.market.filterMarket")}</th>
              <th>{t("plugins.market.filterVerify")}</th>
              <th>{t("plugins.pkgColVersion")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const key = `${row.market_id}:${row.id}`;
              const blockedBy = installBlockedBy(row);
              const sameVersion = blockedBy === null && row.installed_version === row.version;
              const updatable = hasUpdate(row);
              const busy = busyKey === key;
              const name = pickLocalized(row.name, i18n.language) || row.id;
              const desc = pickLocalized(row.description, i18n.language);
              const author = pickLocalized(row.author, i18n.language);
              const sourceKey = blockedBy ? SOURCE_KEYS[blockedBy] : null;
              return (
                <tr key={key} data-testid={`market-row-${key}`} style={{ height: 52 }}>
                  <td style={{ maxWidth: 380 }}>
                    <span className="wb-nm">
                      <Av name={name} />
                      <div>
                        <b title={desc || undefined}>{name}</b>
                        <small data-testid={`market-row-meta-${key}`} title={desc || row.id}>{desc || row.id}{author ? ` · ${t("plugins.sideload.authorLabel")}: ${author}` : ""}</small>
                        {blockedBy && (
                          <small style={{ color: "var(--err)" }} data-testid={`market-row-blocked-${key}`}>
                            {t("plugins.market.installedFrom", { source: sourceKey ? t(sourceKey) : blockedBy })}
                          </small>
                        )}
                      </div>
                    </span>
                  </td>
                  <td>{showMarket ? <span data-testid={`market-row-market-${key}`}>{marketName(row.market_id)}</span> : <span className="wb-dim">—</span>}</td>
                  <td><VerifyBadge level={row.verify} testId={`market-row-verify-${key}`} /></td>
                  <td className="mono">v{row.version}</td>
                  <td className="r">
                    <span className="wb-act">
                      {row.installed_version !== null && (
                        onOpenInstalled ? (
                          <button
                            type="button"
                            title={t("plugins.market.openInstalled")}
                            data-testid={`market-row-installed-${key}`}
                            onClick={() => onOpenInstalled(row.id)}
                          >
                            {t("plugins.market.installedVersion", { version: row.installed_version })}
                          </button>
                        ) : (
                          <span className="hint" data-testid={`market-row-installed-${key}`}>
                            {t("plugins.market.installedVersion", { version: row.installed_version })}
                          </span>
                        )
                      )}
                      {!sameVersion && (
                        <button
                          type="button"
                          className={updatable ? "pp-upd" : "pp-ins"}
                          data-testid={`market-install-${key}`}
                          disabled={busy || blockedBy !== null}
                          onClick={() => setPending(row)}
                        >
                          {busy
                            ? t("plugins.market.installing")
                            : updatable
                              ? t("plugins.market.updateTo", { version: row.version })
                              : t("plugins.market.installBtn")}
                        </button>
                      )}
                    </span>
                  </td>
                </tr>
              );
            })}
            {extraRows}
          </tbody>
        </table>
      </TableWrap>
      <InstallConfirmDialog
        key={pending ? `${pending.market_id}:${pending.id}` : "none"}
        row={pending}
        marketName={pending ? marketName(pending.market_id) : ""}
        onCancel={() => setPending(null)}
        onConfirm={() => pending && void install(pending)}
      />
    </div>
  );
}
