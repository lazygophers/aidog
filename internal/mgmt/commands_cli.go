package mgmt

import (
	"github.com/lazygophers/aidog/internal/cli"
	"github.com/lazygophers/aidog/internal/db"
)

// Command line tool commands.
func init() {
	domains = append(domains, cliCommands)
}

func cliCommands(d *db.DB) []Command {
	return []Command{
		query("cli_check_versions", func(any) (any, error) { return cli.CheckVersions(), nil }),
		mutate("cli_install", with1("tool", func(tool string) (any, error) { return nil, cli.Install(tool) })),
		mutate("cli_upgrade", with1("tool", func(tool string) (any, error) { return nil, cli.Upgrade(tool) })),
		query("cli_diagnose_conflicts", func(any) (any, error) { return cli.DiagnoseConflicts(), nil }),
		query("cli_check_updates", func(any) (any, error) { return cli.CheckUpdates(d), nil }),
		query("agent_update_check", func(any) (any, error) { return cli.AgentUpdateCheck(d), nil }),
		mutate("agent_update_apply", with1("tool", func(tool string) (any, error) { return cli.AgentUpdateApply(tool) })),
	}
}
