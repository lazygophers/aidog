package mgmt

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/rest"
	"github.com/lazygophers/aidog/internal/rest3"
)

// Rust aidog_core: logo sync and the API test panel.
func init() {
	domains = append(domains, restCommands3)
}

func restCommands3(d *db.DB) []Command {
	return []Command{
		mutate("sync_protocol_logo", with1("protocol", func(p string) (any, error) { return nil, rest3.SyncProtocolLogo(d, p) })),
		mutate("api_test_send", with2("command", "params", func(command, params string) (any, error) {
			s, err := rest.Proxy(d)
			if err != nil {
				return nil, err
			}
			status, ms, body, err := rest3.ApiTest(s.Port, LoadKernelSettings(d).AuthToken, command, params)
			if err != nil {
				return nil, err
			}
			return ApiTestResult{Status: status, DurationMs: ms, Body: body}, nil
		})),
	}
}
