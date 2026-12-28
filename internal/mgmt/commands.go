package mgmt

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// query is a read-only command, mutate one that changes data, forbidden one that exports secrets.
// scripts/lib/rpc-table.mjs reads these calls.
func query(name string, run func(any) (any, error)) Command {
	return Command{Name: name, Run: run}
}

func mutate(name string, run func(any) (any, error)) Command {
	return Command{Name: name, Mutating: true, Run: run}
}

func forbidden(name string, mutating bool) Command {
	return Command{Name: name, Mutating: mutating, ExportsSecret: true}
}

// restoring declares which argument of a write command carries secrets and where the old ones are.
func (c Command) restoring(arg string, old func(any) any) Command {
	c.RestoreArg, c.Old = arg, old
	return c
}

// domains are the command groups other files add in init(); one file per area keeps parallel work apart.
var domains []func(*db.DB) []Command

// commands is the Go command table; names match Rust aidog_rpc.
func commands(d *db.DB) []Command {
	cmds := shellCommands(d)
	for _, f := range domains {
		cmds = append(cmds, f(d)...)
	}
	return withSync(d, cmds)
}

func shellCommands(d *db.DB) []Command {
	return []Command{
		query("kernel_settings_get", func(any) (any, error) {
			return LoadKernelSettings(d), nil
		}),
		mutate("kernel_settings_set", func(args any) (any, error) {
			return nil, setKernelSettings(d, args)
		}).restoring("settings", func(any) any { return storedSetting(d, "kernel", "settings") }),
		query("api_call_log_list", func(args any) (any, error) {
			limit, err := optionalInt(args, "limit")
			if err != nil {
				return nil, err
			}
			n := int64(200)
			if limit != nil {
				n = min(max(*limit, 1), 1000)
			}
			return db.ListApiCallLogs(d, n)
		}),
		forbidden("platform_share_export", false).runs(shareExport(d)),
		forbidden("mcp_share_export", false).runs(mcpShare(d)),
		forbidden("export_to_file", true).runs(exportToFile(d)),
	}
}

// storedSetting is the parsed stored value, nil when there is none.
func storedSetting(d *db.DB, scope, key string) any {
	raw, ok := router.RawSetting(d, scope, key)
	if !ok {
		return nil
	}
	v, _ := decodeJSON([]byte(raw))
	return v
}
