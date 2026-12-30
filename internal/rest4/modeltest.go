// Package rest4 holds the menu bar state, "continue in another client" and the model test types.
package rest4

import (
	"errors"

	"github.com/lazygophers/aidog/internal/db"
)

// ModelTestRequest is the argument of model_test and image_test.
type ModelTestRequest struct {
	PlatformID uint64  `json:"platform_id" serde:"req"`
	Model      *string `json:"model"`
	Prompt     *string `json:"prompt"`
	MaxTokens  *uint32 `json:"max_tokens"`
	ToolTest   *bool   `json:"tool_test"`
}

// Tester sends one test request upstream.
type Tester func(*db.DB, ModelTestRequest) (db.ModelTestResult, error)

// The proxy package is above this one (it needs the outbound headers and converters); it registers both.
var ModelTest, ImageTest Tester = unavailable, unavailable

func unavailable(*db.DB, ModelTestRequest) (db.ModelTestResult, error) {
	return db.ModelTestResult{}, errors.New("model test unavailable")
}
