package mgmt

// Notification and backup commands (ticket 32).

import (
	"errors"
	"log/slog"
	"time"

	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/backup"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/notify"
)

// notifSettings and backupSettings decode with the serde rules of their modules.
func notifSettings(args any) (notify.NotificationSettings, error) {
	s, err := notify.ParseSettings(Arg(args, "settings"))
	if err != nil {
		return s, badArg("settings", err.Error())
	}
	return s, nil
}

// keep puts the stored secret back where the form sends the echo mask.
func keep(next, old string) string {
	if next == "••••" {
		return old
	}
	return next
}

func testVars() map[string]string {
	return map[string]string{"project": "aidog", "status": "test", "time": time.Now().Format("15:04:05"),
		"session": "test-session", "group": "test"}
}

func init() {
	domains = append(domains, func(d *db.DB) []Command {
		limit := func(args any, n int64) (int64, error) {
			v, err := optionalInt(args, "limit")
			if v != nil {
				n = *v
			}
			return n, err
		}
		return []Command{
			query("notification_settings_get", func(any) (any, error) {
				s := notify.Load(d)
				if t := s.Channels.Telegram; t != nil && t.BotToken != "" {
					t.BotToken = "••••"
				}
				if e := s.Channels.Email; e != nil && e.Password != "" {
					e.Password = "••••"
				}
				return s, nil
			}),
			mutate("notification_settings_set", func(args any) (any, error) {
				s, err := notifSettings(args)
				if err != nil {
					return nil, err
				}
				old := notify.Load(d).Channels
				if n, o := s.Channels.Telegram, old.Telegram; n != nil && o != nil {
					n.BotToken = keep(n.BotToken, o.BotToken)
				}
				if n, o := s.Channels.Email, old.Email; n != nil && o != nil {
					n.Password = keep(n.Password, o.Password)
				}
				if err := notify.Save(d, s); err != nil {
					return nil, err
				}
				if err := notify.Cleanup(d, s.InboxRetentionDays); err != nil {
					slog.Warn("cleanup notifications failed", "error", err)
				}
				return nil, nil
			}).restoring("settings", func(any) any {
				v, _ := decodeJSON(mustJSON(notify.Load(d)))
				return v
			}),
			query("notification_inbox_list", func(args any) (any, error) {
				n, err := limit(args, 100)
				if err != nil {
					return nil, err
				}
				source, err := argument[*string](args, "source")
				if err != nil {
					return nil, err
				}
				typ, err := argument[*string](args, "notif_type")
				if err != nil {
					return nil, err
				}
				severity, err := argument[*string](args, "severity")
				if err != nil {
					return nil, err
				}
				since, err := optionalInt(args, "since_ms")
				if err != nil {
					return nil, err
				}
				return notify.Inbox(d, source, typ, severity, since, n)
			}),
			mutate("notification_clear", func(any) (any, error) { return nil, notify.Clear(d) }),
			mutate("notification_mark_read", with2("ids", "all", func(ids *[]int64, all *bool) (any, error) {
				switch {
				case all != nil && *all:
					return notify.MarkRead(d, nil)
				case ids != nil:
					return notify.MarkRead(d, append([]int64{}, *ids...))
				}
				return nil, errors.New("notification_mark_read: ids or all=true required")
			})),
			query("notification_unread_count", func(any) (any, error) { return notify.Unread(d) }),
			query("notification_delivery_stats", func(args any) (any, error) {
				since, err := optionalInt(args, "since_ms")
				if err != nil {
					return nil, err
				}
				return notify.Stats(d, since)
			}),
			mutate("notification_test", with2("notif_type", "content", func(typ string, content *string) (any, error) {
				if err := notify.Enqueue(d, true, nil, typ, content, testVars()); err != nil {
					return nil, err
				}
				// Accepted form: dispatched means queued.
				return notify.Result{Dispatched: true}, nil
			})),
			mutate("notification_test_tts", with1("text", func(text string) (any, error) {
				return nil, notify.Play("speech", text)
			})),
			mutate("notification_test_popup", with2("title", "body", func(title, body string) (any, error) {
				if ctx := appctx.TryCtx(); ctx != nil {
					ctx.ShowPopup(title, body)
				}
				return nil, nil
			})),
			mutate("notification_test_beep", func(any) (any, error) {
				notify.Beep()
				return nil, nil
			}),
			mutate("notification_test_channel", with1("channel", func(channel string) (any, error) {
				return notify.TestChannel(d, channel)
			})),
			query("notification_delivery_list", func(args any) (any, error) {
				n, err := limit(args, 200)
				if err != nil {
					return nil, err
				}
				return notify.Deliveries(d, n)
			}),
			query("notification_rule_validate", with1("expr", func(expr string) (any, error) {
				return nil, notify.CompileExpr(expr)
			})),

			query("backup_settings_get", func(any) (any, error) { return backup.Get(d), nil }),
			mutate("backup_settings_set", func(args any) (any, error) {
				s, err := backup.ParseSettings(Arg(args, "settings"))
				if err != nil {
					return nil, badArg("settings", err.Error())
				}
				return backup.Set(d, s)
			}),
			mutate("backup_run_now", func(any) (any, error) { return backup.RunNow(d), nil }),
		}
	})
}

func mustJSON(v any) []byte {
	b, err := encode(v)
	if err != nil {
		return nil
	}
	return b
}
