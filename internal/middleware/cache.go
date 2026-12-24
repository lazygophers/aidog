package middleware

import (
	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

// InvalidateRules drops the loaded rules (Rust engine.reload). Call it after creating, updating,
// deleting or resetting a rule and after a plugin change; the switch is a setting
// (router.InvalidateSettings).
func InvalidateRules(d *db.DB) { router.InvalidateMiddlewareRules(d) }
