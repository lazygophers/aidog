package cli

var tools = []string{"claude", "codex", "pi"}

var npmPackages = map[string]string{
	"claude": "@anthropic-ai/claude-code",
	"codex":  "@openai/codex",
	"pi":     "@earendil-works/pi-coding-agent",
}

type Installation struct {
	Path          string  `json:"path"`
	Version       *string `json:"version"`
	Runnable      bool    `json:"runnable"`
	Source        string  `json:"source"`
	IsPathDefault bool    `json:"is_path_default"`
}

type ToolStatus struct {
	Name          string  `json:"name"`
	Installed     bool    `json:"installed"`
	Version       *string `json:"version"`
	Path          *string `json:"path"`
	Broken        bool    `json:"broken"`
	Conflict      bool    `json:"conflict"`
	LatestVersion *string `json:"latest_version,omitempty"`
	HasUpdate     *bool   `json:"has_update,omitempty"`
}

type Conflict struct {
	Tool          string         `json:"tool"`
	Installations []Installation `json:"installations"`
	IsConflicting bool           `json:"is_conflicting"`
	Suggestion    string         `json:"suggestion"`
}

type UpdateStatus struct {
	Tool          string  `json:"tool"`
	Installed     bool    `json:"installed"`
	Version       *string `json:"version"`
	LatestVersion *string `json:"latest_version"`
	HasUpdate     *bool   `json:"has_update"`
	Source        *string `json:"source"`
	Updatable     bool    `json:"updatable"`
	ManualHint    *string `json:"manual_hint"`
}

type UpdateResult struct {
	Tool          string  `json:"tool"`
	Source        string  `json:"source"`
	BeforeVersion *string `json:"before_version"`
	AfterVersion  *string `json:"after_version"`
	Success       bool    `json:"success"`
	Message       string  `json:"message"`
}
