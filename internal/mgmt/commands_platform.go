package mgmt

// Platform, group, tray, popover and preset commands (ticket 26).

import (
	"github.com/lazygophers/aidog/internal/appctx"
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/platform"
)

// argument deserializes one named argument.
func argument[T any](args any, name string) (out T, err error) {
	if e := platform.Decode(Arg(args, name), &out); e != nil {
		err = badArg(name, e.Error())
	}
	return out, err
}

func with1[A any](name string, run func(A) (any, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		a, err := argument[A](args, name)
		if err != nil {
			return nil, err
		}
		return run(a)
	}
}

func with2[A, B any](a, b string, run func(A, B) (any, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		x, err := argument[A](args, a)
		if err != nil {
			return nil, err
		}
		return with1(b, func(y B) (any, error) { return run(x, y) })(args)
	}
}

func with3[A, B, C any](a, b, c string, run func(A, B, C) (any, error)) func(any) (any, error) {
	return func(args any) (any, error) {
		x, err := argument[A](args, a)
		if err != nil {
			return nil, err
		}
		return with2(b, c, func(y B, z C) (any, error) { return run(x, y, z) })(args)
	}
}

// refreshTray emits tray-refresh after a successful change.
func refreshTray[T any](v T, err error) (any, error) {
	if err == nil {
		appctx.Emit("tray-refresh", nil)
	}
	return v, err
}

func init() {
	domains = append(domains, func(d *db.DB) []Command {
		none := func(err error) (any, error) { return nil, err }
		byID := func(run func(uint64) (any, error)) func(any) (any, error) { return with1("id", run) }
		return []Command{
			mutate("platform_create", with1("input", func(in platform.CreatePlatform) (any, error) { return platform.Create(d, in) })),
			query("platform_list", func(any) (any, error) { return platform.List(d) }),
			query("platform_get", byID(func(id uint64) (any, error) { return platform.Get(d, id) })),
			query("platform_share_parse", with1("text", func(s string) (any, error) { return platform.ShareParse(s) })),
			mutate("platform_update", with1("input", func(in platform.UpdatePlatform) (any, error) {
				return refreshTray(platform.Update(d, in))
			})).restoring("input", func(arg any) any {
				id, err := argument[uint64](arg, "id")
				if err != nil {
					return nil
				}
				p, err := platform.Get(d, id)
				if err != nil || p == nil {
					return nil
				}
				b, err := encode(p)
				if err != nil {
					return nil
				}
				v, _ := decodeJSON(b)
				return v
			}),
			mutate("platform_delete", byID(func(id uint64) (any, error) { return refreshTray[any](nil, platform.Delete(d, id)) })),
			mutate("platform_purge_disabled", with1("group_id", func(g *uint64) (any, error) { return platform.Purge(d, g) })),
			query("platform_purge_disabled_preview", with1("group_id", func(g *uint64) (any, error) { return platform.PurgeCandidates(d, g) })),
			mutate("platform_ensure_auto_group", byID(func(id uint64) (any, error) { return none(platform.EnsureAutoGroup(d, id)) })),
			mutate("platform_set_tray", with3("platform_id", "tray_display", "enabled", func(id uint64, display string, on bool) (any, error) {
				return refreshTray[any](nil, platform.SetTray(d, id, display, on))
			})),
			mutate("platform_reorder", with1("ordered_ids", func(ids []uint64) (any, error) { return none(platform.Reorder(d, ids)) })),
			query("platform_error_status", func(any) (any, error) { return platform.Errors(d) }),

			mutate("batch_delete_platforms", with1("ids", func(ids []uint64) (any, error) { return platform.BatchDelete(d, ids) })),
			mutate("batch_override_models", with2("ids", "models", func(ids []uint64, m platform.Models) (any, error) {
				return platform.BatchOverrideModels(d, ids, m)
			})),
			mutate("batch_set_status", with2("ids", "status", func(ids []uint64, s string) (any, error) { return platform.BatchSetStatus(d, ids, s) })),
			mutate("batch_move_group", with3("ids", "target_group_id", "mode", func(ids []uint64, g uint64, mode string) (any, error) {
				return platform.BatchMoveGroup(d, ids, g, mode)
			})),

			query("tray_config_get", func(any) (any, error) { return platform.TrayConfigGet(d) }),
			mutate("tray_config_set", with1("config", func(c platform.TrayConfig) (any, error) {
				return refreshTray[any](nil, platform.TrayConfigSet(d, c))
			})),
			query("popover_data", func(any) (any, error) { return platform.PopoverData(d) }),
			query("popover_config_get", func(any) (any, error) { return platform.PopoverConfigGet(d) }),
			mutate("popover_config_set", with1("config", func(c platform.PopoverConfig) (any, error) { return none(platform.PopoverConfigSet(d, c)) })),
			query("popover_platform_today", func(any) (any, error) { return platform.TodayByPlatform(d) }),
			mutate("set_ui_extra", func(args any) (any, error) {
				return with3("target", "id", "key", func(target string, id uint64, key string) (any, error) {
					return none(platform.SetUIExtra(d, target, id, key, Arg(args, "value")))
				})(args)
			}),

			// The settings files the groups drive are written by ticket 30.
			mutate("group_create", with1("input", func(in platform.CreateGroup) (any, error) { return platform.CreateGroupChecked(d, in) })),
			query("group_list", func(any) (any, error) { return platform.ListGroups(d) }),
			query("group_get", byID(func(id uint64) (any, error) { return platform.GetGroup(d, id) })),
			mutate("group_update", with1("input", func(in platform.UpdateGroup) (any, error) { return platform.ApplyGroupUpdate(d, in) })),
			mutate("group_delete", byID(func(id uint64) (any, error) { return none(platform.DeleteGroup(d, id)) })),
			mutate("group_set_default", with1("id", func(id *uint64) (any, error) { return none(platform.SetDefaultGroup(d, id)) })),
			mutate("group_set_purpose", with2("id", "purpose", func(id uint64, p string) (any, error) { return none(platform.SetPurpose(d, id, p)) })),
			mutate("group_set_platforms", with1("input", func(in platform.SetGroupPlatforms) (any, error) { return none(platform.SetPlatforms(d, in)) })),
			query("group_get_platforms", with1("group_id", func(id uint64) (any, error) { return platform.Members(d, id) })),
			query("group_detail", byID(func(id uint64) (any, error) { return platform.GroupDetail(d, id) })),
			query("group_detail_list", func(any) (any, error) { return platform.Details(d) }),
			query("group_detail_list_paged", with2("offset", "limit", func(o, l uint64) (any, error) { return platform.DetailsPaged(d, o, l) })),
			mutate("group_reorder", with1("ordered_ids", func(ids []uint64) (any, error) { return none(platform.ReorderGroups(d, ids)) })),
			mutate("group_platform_reorder", with2("group_id", "ordered_ids", func(g uint64, ids []uint64) (any, error) {
				return none(platform.ReorderMembers(d, g, ids))
			})),
			mutate("group_platform_set_level_priority", with3("group_id", "platform_id", "level_priority", func(g, p uint64, l int32) (any, error) {
				return none(platform.SetLevelPriority(d, g, p, l))
			})),
			mutate("group_platform_move", with3("platform_id", "from_group_id", "to_group_id", func(p, from, to uint64) (any, error) {
				return none(platform.MoveMember(d, p, from, to))
			})),

			query("settings_preset_list", with1("kind", func(k string) (any, error) { return platform.Presets(k) })),
		}
	})
}
