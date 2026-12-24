//go:build !oss_only

package platform

import "embed"

//go:embed presets/*/*.json
var allPresets embed.FS

func init() { presetFiles = allPresets }
