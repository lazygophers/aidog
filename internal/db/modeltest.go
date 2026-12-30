package db

//tsgen:export
type ModelTestResult struct {
	Success         bool   `json:"success"`
	Model           string `json:"model"`
	PromptPreview   string `json:"prompt_preview"`
	ResponsePreview string `json:"response_preview"`
	DurationMs      int32  `json:"duration_ms"`
	InputTokens     int32  `json:"input_tokens"`
	OutputTokens    int32  `json:"output_tokens"`
	Error           string `json:"error"`
}
