package mgmt

// Client usage commands (ticket 33, internal/clientusage).

import (
	"errors"
	"fmt"
	"math"

	"github.com/lazygophers/aidog/internal/clientusage"
	"github.com/lazygophers/aidog/internal/db"
)

// consentArg decodes as serde does the Rust ClientUsageConsent (every field defaults).
func consentArg(args any) (c clientusage.Consent, err error) {
	v := Arg(args, "consent")
	fields := []func(any) error{
		func(x any) error {
			b, ok := x.(bool)
			if !ok {
				return errors.New(invalidType(x, "a boolean"))
			}
			c.Asked = b
			return nil
		},
		func(x any) error {
			m, ok := x.(map[string]any)
			if !ok {
				return errors.New(invalidType(x, "a map"))
			}
			c.Enabled = map[string]bool{}
			for k, x := range m {
				b, ok := x.(bool)
				if !ok {
					return errors.New(invalidType(x, "a boolean"))
				}
				c.Enabled[k] = b
			}
			return nil
		},
	}
	switch o := v.(type) {
	case map[string]any:
		for i, key := range []string{"asked", "enabled"} {
			if x, ok := o[key]; ok && err == nil {
				err = fields[i](x)
			}
		}
	case []any:
		if len(o) > len(fields) {
			err = fmt.Errorf("invalid length %d, expected fewer elements in array", len(o))
		}
		for i := 0; i < len(o) && err == nil; i++ {
			err = fields[i](o[i])
		}
	default:
		err = errors.New(invalidType(v, "struct ClientUsageConsent"))
	}
	if err != nil {
		err = badArg("consent", err.Error())
	}
	return c, err
}

func init() {
	domains = append(domains, clientUsageCommands)
}

func clientUsageCommands(d *db.DB) []Command {
	// Every client_usage_ command is refused while the built-in feature is off, after its arguments parse.
	gate := func(f func() (any, error)) (any, error) {
		if err := workbench(d, "client_usage"); err != nil {
			return nil, err
		}
		return f()
	}
	plain := func(f func() (any, error)) func(any) (any, error) {
		return func(any) (any, error) { return gate(f) }
	}
	ranged := func(f func(from, to int64, client *string) (any, error)) func(any) (any, error) {
		return three("from_ms", "to_ms", "client_code", func(from, to int64, client *string) (any, error) {
			return gate(func() (any, error) { return f(from, to, client) })
		})
	}
	bySession := func(f func(client, id string) error) func(any) (any, error) {
		return two("client_code", "session_id", func(client, id string) (any, error) {
			return gate(func() (any, error) { return nil, f(client, id) })
		})
	}
	return []Command{
		query("client_usage_consent_get", plain(func() (any, error) { return clientusage.LoadConsent(d), nil })),
		mutate("client_usage_consent_set", func(args any) (any, error) {
			c, err := consentArg(args)
			if err != nil {
				return nil, err
			}
			return gate(func() (any, error) { return nil, clientusage.SaveConsent(d, c) })
		}),
		query("client_usage_status", plain(func() (any, error) { return clientusage.GetStatus(d), nil })),
		mutate("client_usage_refresh", plain(func() (any, error) { return clientusage.Refresh(d), nil })),
		query("client_usage_summary", ranged(func(from, to int64, c *string) (any, error) { return clientusage.GetSummary(d, from, to, c) })),
		query("client_usage_trend", ranged(func(from, to int64, c *string) (any, error) { return clientusage.Trend(d, from, to, c) })),
		query("client_usage_by_model", ranged(func(from, to int64, c *string) (any, error) { return clientusage.ByModel(d, from, to, c) })),
		query("client_usage_sessions", func(args any) (any, error) {
			var limit *int64
			run := ranged(func(from, to int64, c *string) (any, error) {
				n := int64(200)
				if limit != nil {
					n = *limit
				}
				return clientusage.Sessions(d, from, to, c, n)
			})
			// Rust checks the arguments in order: limit is the last one.
			if _, _, _, err := rangeArgs(args); err == nil {
				if limit, err = logArg[*int64](args, "limit"); err != nil {
					return nil, err
				}
			}
			return run(args)
		}),
		query("client_usage_session_detail", three("client_code", "session_id", "part", func(client, id string, part *string) (any, error) {
			return gate(func() (any, error) { return clientusage.SessionDetail(d, client, id, part) })
		})),
		mutate("client_usage_session_hide", bySession(func(c, id string) error { return clientusage.Hide(d, c, id) })),
		mutate("client_usage_session_unhide", bySession(func(c, id string) error { return clientusage.Unhide(d, c, id) })),
		query("client_usage_hidden_count", plain(func() (any, error) { return clientusage.HiddenCount(d) })),
		query("client_usage_hidden_sessions", two("from_ms", "to_ms", func(from, to *int64) (any, error) {
			lo, hi := int64(0), int64(math.MaxInt64)
			if from != nil {
				lo = *from
			}
			if to != nil {
				hi = *to
			}
			return gate(func() (any, error) { return clientusage.HiddenSessions(d, lo, hi) })
		})),
		query("client_usage_session_states", two("client_code", "session_ids", func(client *string, ids []string) (any, error) {
			return gate(func() (any, error) { return clientusage.SessionStates(d, client, ids) })
		})),
		query("client_usage_retention_get", plain(func() (any, error) { return clientusage.RetentionDays(d), nil })),
		mutate("client_usage_retention_set", one("days", func(days uint32) (any, error) {
			return gate(func() (any, error) { return nil, clientusage.SetRetentionDays(d, days) })
		})),
		query("client_usage_transcript_consent_get", plain(func() (any, error) { return clientusage.TranscriptConsent(d), nil })),
		mutate("client_usage_transcript_consent_set", one("enabled", func(on bool) (any, error) {
			return gate(func() (any, error) { return nil, clientusage.SetTranscriptConsent(d, on) })
		})),
	}
}

func rangeArgs(args any) (from, to int64, client *string, err error) {
	if from, err = logArg[int64](args, "from_ms"); err == nil {
		if to, err = logArg[int64](args, "to_ms"); err == nil {
			client, err = logArg[*string](args, "client_code")
		}
	}
	return from, to, client, err
}
