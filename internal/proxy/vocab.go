package proxy

import "strings"

// Port of the UA table in Rust aidog_core/src/client_vocab.rs; entries without rules are omitted.
// Order matters: the first match wins.

type uaRule struct {
	kind byte // 'C' contains, 'P' prefix, 'E' equals, 'A' contains both
	a, b string
}

// clientCategory is the parent entry of a variant code; other codes are their own category.
func clientCategory(code string) string {
	for _, v := range []struct{ prefix, category string }{{"claude_code", "claude_code"}, {"codex", "codex"}, {"pi_cli", "pi"},
		{"anthropic_sdk", "anthropic_sdk"}, {"openai_sdk", "openai_sdk"}, {"python_", "python_http"}, {"node_", "node_http"},
		{"java_", "java_http"}, {"curl", "cli_http"}, {"wget", "cli_http"}, {"httpie", "cli_http"}} {
		if strings.HasPrefix(code, v.prefix) {
			return v.category
		}
	}
	return code
}

var clients = []struct {
	code  string
	rules []uaRule
}{
	{"claude_code_vscode", []uaRule{{'A', "claude-cli/", ", claude-vscode"}}},
	{"claude_code_sdk_ts", []uaRule{{'A', "claude-cli/", ", sdk-ts"}}},
	{"claude_code_sdk_py", []uaRule{{'A', "claude-cli/", ", sdk-py"}}},
	{"claude_code_sdk_cli", []uaRule{{'A', "claude-cli/", ", sdk-cli"}}},
	{"claude_code_gh_action", []uaRule{{'A', "claude-cli/", ", claude-code-github-action"}}},
	{"claude_code_desktop", []uaRule{{'A', "claude-cli/", ", claude-desktop"}}},
	{"claude_code_mcp", []uaRule{{'A', "claude-cli/", ", mcp"}}},
	{"claude_code_local_agent", []uaRule{{'A', "claude-cli/", ", local-agent"}}},
	{"claude_code", []uaRule{{'C', "claude-cli", ""}}},
	{"codex_cli", []uaRule{{'P', "codex_cli_rs/", ""}}},
	{"codex_tui", []uaRule{{'P', "codex-tui/", ""}}},
	{"codex_vscode", []uaRule{{'P', "codex_vscode/", ""}}},
	{"codex_desktop", []uaRule{{'P', "codex desktop/", ""}}},
	{"codex_exec", []uaRule{{'P', "codex_exec/", ""}}},
	{"pi_cli", []uaRule{{'P', "pi/", ""}, {'P', "pi ", ""}, {'E', "pi", ""}}},
	{"kilo_code", []uaRule{{'P', "kilo/", ""}, {'P', "opencode-kilo-provider", ""}}},
	{"opencode", []uaRule{{'P', "opencode/", ""}}},
	{"qwen_code", []uaRule{{'P', "qwencode/", ""}}},
	{"roo_code", []uaRule{{'P', "roocode/", ""}, {'P', "roo-code/", ""}}},
	{"cline", []uaRule{{'P', "cline/", ""}}},
	{"factory_droid", []uaRule{{'P', "factory-cli/", ""}}},
	{"amp", []uaRule{{'P', "amp-cli/", ""}}},
	{"crush", []uaRule{{'P', "charm-crush/", ""}}},
	{"continue", []uaRule{{'P', "continue/", ""}}},
	{"zed", []uaRule{{'P', "zed/", ""}}},
	{"copilot_cli", []uaRule{{'P', "copilot/", ""}}},
	{"gemini_cli", []uaRule{{'P', "geminicli", ""}, {'C', "proxy_client=geminicli", ""}}},
	{"cursor", []uaRule{{'C', "cursor", ""}}},
	{"windsurf", []uaRule{{'C', "windsurf", ""}}},
	{"codex", []uaRule{{'C', "codex", ""}}},
	{"litellm", []uaRule{{'P', "litellm/", ""}}},
	{"langchain", []uaRule{{'P', "langchain", ""}}},
	{"anthropic_sdk_py", []uaRule{{'C', "anthropic/python ", ""}, {'P', "anthropicbedrock/", ""}, {'P', "anthropicvertex/", ""}}},
	{"anthropic_sdk_ts", []uaRule{{'C', "anthropic/js ", ""}}},
	{"openai_sdk_py", []uaRule{{'C', "openai/python ", ""}}},
	{"openai_sdk_node", []uaRule{{'C', "openai/js ", ""}}},
	{"python_requests", []uaRule{{'P', "python-requests/", ""}}},
	{"python_httpx", []uaRule{{'P', "python-httpx/", ""}}},
	{"python_aiohttp", []uaRule{{'C', "aiohttp/", ""}}},
	{"node_fetch", []uaRule{{'E', "node", ""}, {'E', "undici", ""}}},
	{"node_axios", []uaRule{{'P', "axios/", ""}}},
	{"node_node_fetch", []uaRule{{'P', "node-fetch", ""}}},
	{"go_http", []uaRule{{'P', "go-http-client/", ""}}},
	{"java_okhttp", []uaRule{{'P', "okhttp/", ""}}},
	{"java_httpclient", []uaRule{{'P', "java-http-client/", ""}}},
	{"curl", []uaRule{{'P', "curl/", ""}}},
	{"wget", []uaRule{{'P', "wget/", ""}}},
	{"httpie", []uaRule{{'P', "httpie/", ""}}},
}
