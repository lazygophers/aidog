package mgmt

// Middleware commands (ticket 36): rules, settings, statistics, "try" and redaction records.

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mwpkg"
	"github.com/lazygophers/aidog/internal/plugin"
)

func init() {
	domains = append(domains, func(d *db.DB) []Command {
		// bad is the 400 rejection of an argument mwpkg could not decode, nil without error.
		bad := func(name string, err error) error {
			if err != nil {
				return badArg(name, err.Error())
			}
			return nil
		}
		// rule runs a command whose argument mwpkg decodes itself.
		rule := func(update bool, run func(mwpkg.Input) (mwpkg.Rule, error)) func(any) (any, error) {
			return func(args any) (any, error) {
				in, err := mwpkg.Decode(Arg(args, "input"), update)
				if err := bad("input", err); err != nil {
					return nil, err
				}
				return run(in)
			}
		}
		return []Command{
			query("middleware_stats", func(any) (any, error) { return mwpkg.MonthStats(d) }),
			query("middleware_rule_hits", func(any) (any, error) { return mwpkg.RuleHits(d) }),
			query("middleware_list_rules", func(any) (any, error) { return mwpkg.List(d) }),
			mutate("middleware_create_rule", rule(false, func(in mwpkg.Input) (mwpkg.Rule, error) { return mwpkg.Create(d, in) })),
			mutate("middleware_update_rule", rule(true, func(in mwpkg.Input) (mwpkg.Rule, error) {
				return mwpkg.Update(d, in, plugin.PresetKeyPrefixes(d))
			})),
			mutate("middleware_delete_rule", with1("id", func(id int64) (any, error) { return nil, mwpkg.Delete(d, id) })),
			mutate("middleware_reset_rule", with1("id", func(id int64) (any, error) {
				return mwpkg.Reset(d, id, plugin.PresetKeyPrefixes(d))
			})),
			query("middleware_redaction_list", func(args any) (any, error) {
				offset, err := mwpkg.DecodeList(Arg(args, "input"))
				if err := bad("input", err); err != nil {
					return nil, err
				}
				return mwpkg.Redactions(d, offset)
			}),
			mutate("middleware_redaction_transform", func(args any) (any, error) {
				text, direction, err := mwpkg.DecodeTransform(Arg(args, "input"))
				if err := bad("input", err); err != nil {
					return nil, err
				}
				return mwpkg.Transform(d, text, direction)
			}),
			query("middleware_budget_status", func(any) (any, error) { return mwpkg.Budgets(d) }),
			query("middleware_try", with1("text", func(text string) (any, error) { return mwpkg.Try(d, text) })),
			query("middleware_settings_get", func(any) (any, error) { return mwpkg.GetSettings(d), nil }),
			mutate("middleware_settings_set", func(args any) (any, error) {
				s, err := mwpkg.DecodeSettings(Arg(args, "settings"))
				if err := bad("settings", err); err != nil {
					return nil, err
				}
				return nil, mwpkg.SetSettings(d, s)
			}),
		}
	})
}
