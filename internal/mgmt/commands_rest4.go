package mgmt

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/rest2"
	"github.com/lazygophers/aidog/internal/rest4"
)

// Rust aidog_core: the menu bar frame, "continue in another client" and the model tests.
func init() {
	domains = append(domains, restCommands4)
}

func restCommands4(d *db.DB) []Command {
	return []Command{
		query("menu_bar_state", func(any) (any, error) { return rest4.MenuBar(d, rest2.ProxyRunning()), nil }),
		mutate("session_carry", func(args any) (any, error) {
			return with3("client_code", "session_id", "workdir", func(from, sid, workdir string) (any, error) {
				return with1("target_client", func(to string) (any, error) {
					return rest4.SessionCarry(d, from, sid, workdir, to)
				})(args)
			})(args)
		}),
		mutate("model_test", with1("req", func(r rest4.ModelTestRequest) (any, error) { return rest4.ModelTest(d, r) })),
		mutate("image_test", with1("req", func(r rest4.ModelTestRequest) (any, error) { return rest4.ImageTest(d, r) })),
	}
}
