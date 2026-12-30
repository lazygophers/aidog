package mgmt

// Plugin commands (ticket 28): packages, markets, the official catalog and model lists.

import (
	"errors"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
	"github.com/lazygophers/aidog/internal/plugin"
)

// PluginInstallInput is the argument of plugin_install.
type PluginInstallInput struct {
	Path                 string   `json:"path" serde:"req"`
	ConfirmOverrideCodes []string `json:"confirm_override_codes"`
	ConfirmSHA256        string   `json:"confirm_sha256"`
}

// PluginInstallFromURLInput is the argument of plugin_install_from_url.
type PluginInstallFromURLInput struct {
	URL                  string   `json:"url" serde:"req"`
	ConfirmOverrideCodes []string `json:"confirm_override_codes"`
	ConfirmSHA256        string   `json:"confirm_sha256"`
}

// fetched turns the typed model list failure into its JSON reject value.
func fetched(models []string, err error) (any, error) {
	var f *plugin.FetchError
	if errors.As(err, &f) {
		return nil, &Error{500, f}
	}
	return models, err
}

func init() {
	domains = append(domains, func(d *db.DB) []Command {
		m := plugin.New(d)
		none := func(err error) (any, error) { return nil, err }
		get := func(name string, run func() (any, error)) Command {
			return query(name, func(any) (any, error) { return run() })
		}
		act := func(name string, run func() (any, error)) Command {
			return mutate(name, func(any) (any, error) { return run() })
		}
		str := func(arg string, run func(string) (any, error)) func(any) (any, error) { return with1(arg, run) }
		// The catalog commands name a package by id, version and digest.
		pick := func(run func(id, version, sha string) (any, error)) func(any) (any, error) {
			return with3("id", "version", "sha256", run)
		}
		install := func(name string, update bool) Command {
			return mutate(name, func(args any) (any, error) {
				return pick(func(id, version, sha string) (any, error) {
					return with1("confirm_override_codes", func(codes []string) (any, error) {
						return m.CatalogInstall(id, version, sha, codes, update)
					})(args)
				})(args)
			})
		}
		return []Command{
			mutate("platform_fetch_models", func(args any) (any, error) {
				protocol, err := argument[platform.ProtocolName](args, "protocol")
				if err != nil {
					return nil, err
				}
				base, err := argument[string](args, "base_url")
				if err != nil {
					return nil, err
				}
				key, err := argument[string](args, "api_key")
				if err != nil {
					return nil, err
				}
				enabled, err := argument[*bool](args, "proxy_enabled")
				if err != nil {
					return nil, err
				}
				var extra *string
				if enabled != nil {
					s := `{"proxy_enabled":false}`
					if *enabled {
						s = `{"proxy_enabled":true}`
					}
					extra = &s
				}
				return fetched(m.FetchModels(string(protocol), base, key, extra))
			}),
			mutate("plugin_refresh_models", str("platform_code", func(code string) (any, error) { return fetched(m.RefreshModels(code)) })),

			mutate("plugin_install", with1("input", func(in PluginInstallInput) (any, error) {
				return m.InstallDir(in.Path, in.ConfirmOverrideCodes, in.ConfirmSHA256)
			})),
			mutate("plugin_install_from_url", with1("input", func(in PluginInstallFromURLInput) (any, error) {
				return m.InstallURL(in.URL, in.ConfirmOverrideCodes, in.ConfirmSHA256)
			})),
			mutate("plugin_rollback", with3("id", "version", "confirm_override_codes", func(id, version string, codes []string) (any, error) {
				return m.Rollback(id, version, codes)
			})),
			get("plugin_package_list", func() (any, error) { return m.Summaries() }),
			query("plugin_package_detail", str("package_id", func(id string) (any, error) { return m.PackageDetail(id) })),
			query("plugin_uninstall_preview", str("package_id", func(id string) (any, error) { return m.UninstallImpact(id) })),
			mutate("plugin_uninstall", str("package_id", func(id string) (any, error) { return none(m.Uninstall(id)) })),
			mutate("plugin_package_set_enabled", with2("package_id", "enabled", func(id string, on bool) (any, error) { return none(m.SetEnabled(id, on)) })),
			get("plugin_installed_platform_ids", func() (any, error) { return m.InstalledPlatformIDs() }),

			get("plugin_catalog_list", func() (any, error) { return m.CatalogList() }),
			query("plugin_catalog_preview", pick(func(id, version, sha string) (any, error) { return m.CatalogPreview(id, version, sha) })),
			install("plugin_catalog_install", false),
			install("plugin_catalog_update", true),
			mutate("plugin_catalog_adopt", pick(func(id, version, sha string) (any, error) { return none(m.CatalogAdopt(id, version, sha)) })),

			query("plugin_sideload_inspect", str("source", func(s string) (any, error) { return m.Inspect(s) })),
			mutate("plugin_trusted_author_add", with2("alias", "pubkey_b64", func(alias, key string) (any, error) { return m.TrustedAdd(alias, key) })),
			get("plugin_trusted_author_list", func() (any, error) { return m.TrustedList() }),
			mutate("plugin_trusted_author_remove", str("fingerprint", func(fp string) (any, error) { return none(m.TrustedRemove(fp)) })),

			get("plugin_market_list", func() (any, error) { return m.Markets() }),
			mutate("plugin_market_add", with2("index_url", "pubkey_b64", func(u string, key *string) (any, error) { return m.MarketAdd(u, key) })),
			mutate("plugin_market_remove", str("market_id", func(id string) (any, error) { return none(m.MarketRemove(id)) })),
			query("plugin_market_plugins", str("market_id", func(id string) (any, error) { return m.MarketPlugins(id) })),
			get("plugin_catalog_all", func() (any, error) { return m.CatalogAll() }),
			act("plugin_market_refresh", func() (any, error) { return m.MarketRefresh() }),
			act("plugin_cache_clear", func() (any, error) { return m.ClearCache() }),
			get("plugin_package_auto_update_list", func() (any, error) { return m.AutoUpdateIDs() }),
			mutate("plugin_package_auto_update_set", with2("package_id", "enabled", func(id string, on bool) (any, error) { return none(m.SetAutoUpdate(id, on)) })),
			get("plugin_updates_available", func() (any, error) { return m.UpdatesAvailable() }),
			query("plugin_market_preview", with2("market_id", "plugin_id", func(market, id string) (any, error) { return m.MarketPreviewOf(market, id) })),
			get("plugin_missing_platforms", func() (any, error) { return m.MissingPlatforms() }),
			mutate("plugin_market_install", with2("market_id", "plugin_id", func(market, id string) (any, error) { return m.MarketInstall(market, id, nil) })),
		}
	})
}
