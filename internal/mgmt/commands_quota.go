package mgmt

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/quota"
)

func init() {
	domains = append(domains, quotaCommands)
}

// withExtra reads base_url, api_key, extra and platform_id, in that order.
func withExtra(run func(string, string, string, *uint64) (quota.Result, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		base, err := logArg[string](args, "base_url")
		if err != nil {
			return nil, err
		}
		return three("api_key", "extra", "platform_id", func(key, extra string, id *uint64) (any, error) {
			return run(base, key, extra, id)
		})(args)
	}
}

func quotaCommands(d *db.DB) []Command {
	return []Command{
		query("platform_quota_tier_snapshots", one("platform_id", func(id uint64) (any, error) { return quota.TierSnapshots(d, id) })),
		query("platform_magpie_quota_names", two("base_url", "api_key", func(base, key string) (any, error) { return quota.MagpieNames(d, base, key) })),
		mutate("platform_query_quota", func(args any) (any, error) {
			base, err := logArg[string](args, "base_url")
			if err != nil {
				return nil, err
			}
			return three("api_key", "platform_id", "draft_requires", func(key string, id *uint64, draft *map[string]string) (any, error) {
				var requires map[string]string
				if draft != nil {
					requires = *draft
				}
				return quota.Query(d, base, key, id, requires)
			})(args)
		}),
		mutate("platform_query_quota_newapi", withExtra(func(base, key, extra string, id *uint64) (quota.Result, error) {
			return quota.QueryNewAPI(d, base, key, extra, id)
		})),
		mutate("platform_query_quota_devin", withExtra(func(base, key, extra string, id *uint64) (quota.Result, error) {
			return quota.QueryDevin(d, base, key, extra, id)
		})),
	}
}
