package middleware

// The samples of Rust aidog_middleware/src/test_mod.rs, run on the built-in rules as seeded.

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func builtin(t *testing.T, name string) *Node {
	t.Helper()
	b, err := os.ReadFile("../db/builtin_rules.json")
	if err != nil {
		t.Fatal(err)
	}
	var rules []struct {
		Name       string
		Conditions *Node
	}
	if err := json.Unmarshal(b, &rules); err != nil {
		t.Fatal(err)
	}
	for _, r := range rules {
		if r.Name == name {
			r.Conditions.compile()
			return r.Conditions
		}
	}
	t.Fatalf("no built-in rule %s", name)
	return nil
}

// Rust's constants where the rules as seeded (the packaged ones) spell a pattern differently.
var rustConstants = map[string]string{
	"内置·手机号脱敏":          `(?:\+?\d{1,3}[\s\-]?)?1[3-9]\d{9}`,
	"内置·数据库/Redis 凭据脱敏": `(?i)\b(?:mysql|postgres(?:ql)?|redis|mssql|mongodb(?:\+srv)?|amqp)://[^\s@/:"']*(?::[^\s/@'"]+)?@`,
	"内置·配置式密钥脱敏":        `(?i)\b(password|passwd|pwd|secret|api_key|apikey|access_token)\s*["']?\s*[=:]\s*["']?[A-Za-z0-9_\-./+=]{8,}`,
}

func TestBuiltinPatternSamples(t *testing.T) {
	for name, c := range map[string]struct{ hit, miss []string }{
		"内置·数据库/Redis 凭据脱敏": {
			[]string{"mysql://root:p4ssw0rd@localhost:3306/db", "postgresql://admin:hunter2@db.example.com:5432/prod", "redis://:my_strong_pw@127.0.0.1:6379/0", "mongodb+srv://user:pass@cluster.mongodb.net"},
			[]string{"https://example.com/path?user=bob", "postgres://localhost:5432/db"}},
		"内置·配置式密钥脱敏": {
			[]string{"password=SuperSecret1", "db password: hunter2pass", `"api_key": "ak_live_abcdef12"`, "secret = 'correcthorsebattery'"}, // gitleaks:allow
			[]string{"name=alice", "password=abc", "timeout=30000"}},
		"内置·密钥脱敏": {
			[]string{"token sk-abcdefghijklmnopqrst leaked", "AKIAIOSFODNN7EXAMPLE", "sk-ws-H.EYIMLMI.abcdefghijklmnop", "sk-ant-api03-abcdefghijklmnop1234", "sk-or-v1-abcdefghijklmnopqrstuv",
				"bfl_a1b2c3d4e5f6g7h8", "gsk_abcdefghij123456", "hf_abcdefghijklmnopqrst", "r8_Abcdef123456789012", "nvapi-abcdefghij1234567", "ark-0f1e2d3c4b5a69788796", // gitleaks:allow
				"key_b5eaca1f899ac96abcdefghij", "AQ.Ab8RN6LDH_kdGabcdefgh", "ya29.a0AfB_abcdefghijklmnop", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N", // gitleaks:allow
				"github_pat_11ABCDEFG0abcdefghijklmno", "glpat-abcdefghij1234567890", "zzcloud_9f8e7d6c5b4a39281706"}, // gitleaks:allow
			[]string{"sk-short", "token_expiration_check", "run_migrations_proxy_log_late", "some-file-name-that-is-long.tsx", "migration-20260824-02", "node_modules/.bin/vitest", "v1.2.3-beta.4", "claude-opus-5"}},
		"内置·邮箱脱敏":  {[]string{"contact bob.smith@example.com now"}, []string{"no-at-sign"}},
		"内置·手机号脱敏": {[]string{"call 13812345678 please"}, []string{"+41791234567", "order +86123456789012x", "12345"}},
		"内置·IP/MAC 地址脱敏": {
			[]string{"host 192.168.1.10", "mac 3C:22:FB:0A:1B:2C", "v6 2001:0db8:85a3:0000:0000:8a2e:0370:7334"},
			[]string{"version 999.999.999.999", "just words"}},
		"内置·美国社保号脱敏": {
			[]string{"ssn 078-05-1120", "ssn 078051120"},
			[]string{"ssn 000-12-3456", "ssn 666-12-3456", "ssn 900-12-3456", "ssn 078-00-1120", "ssn 078-05-0000"}},
		"内置·信用卡号脱敏": {
			[]string{"card 4111111111111111 on file", "card 4111 1111 1111 1111 on file"},
			[]string{"order id 1234567812345678", "trace 4111111111111112"}},
		"内置·IBAN 脱敏":  {[]string{"pay to GB82WEST12345698765432 please"}, []string{"pay to GB82WEST12345698765433 please"}},
		"内置·中国身份证号脱敏": {[]string{"id 11010519491231002X here"}, []string{"id 110105194912310021 here"}},
	} {
		var node *Node
		if p := rustConstants[name]; p != "" {
			node = &Node{Kind: "leaf", Target: "request_body", MatchType: "regex", Pattern: p}
			node.compile()
		} else {
			node = builtin(t, name)
		}
		if name == "内置·信用卡号脱敏" || name == "内置·IBAN 脱敏" || name == "内置·中国身份证号脱敏" {
			for _, l := range node.patterns("request_body") {
				if l.Validator == "" {
					t.Fatalf("%s has no validator", name)
				}
			}
		}
		for _, s := range c.hit {
			if !node.eval(&view{reqText: s}) {
				t.Errorf("%s misses %q", name, s)
			}
		}
		for _, s := range c.miss {
			if node.eval(&view{reqText: s}) {
				t.Errorf("%s hits %q", name, s)
			}
		}
	}
}

func TestMaskRewritesAsRust(t *testing.T) {
	card := builtin(t, "内置·信用卡号脱敏").patterns("request_body")
	if got := card[0].replace("card 4111111111111111 order 1234567812345678", "****"); got != "card **** order 1234567812345678" {
		t.Errorf("card: %q", got)
	}
	date := &Node{Kind: "leaf", Target: "request_body", MatchType: "regex", Pattern: `(\d{4})/(\d{1,2})/(\d{1,2})`}
	date.compile()
	if got := date.replace("on 2026/08/24", "$1-$2-$3"); !strings.Contains(got, "2026-08-24") {
		t.Errorf("backrefs: %q", got)
	}
}

// A secret split across chunks never leaves in pieces, and split characters survive.
func TestStreamMaskerHoldsBack(t *testing.T) {
	leaf := &Node{Kind: "leaf", Target: "response_body", MatchType: "contains", Pattern: "topsecret"}
	e := &Engine{Enabled: true, rules: []*rule{{conditions: leaf, actions: []Action{{Kind: "mask", Params: Params{Replacement: "****"}}}}}}
	for _, chunks := range [][]string{{"prefix tops", "ecret suffix"}, strings.SplitAfter("prefix topsecret suffix", "")} {
		m := e.Stream(Scope{})
		out := ""
		for _, c := range chunks {
			out += m.Push([]byte(c))
		}
		if out += m.Finish(); out != "prefix **** suffix" {
			t.Errorf("%d chunks: %q", len(chunks), out)
		}
	}
	m, out := e.Stream(Scope{}), ""
	for _, b := range []byte("前缀中文 topsecret 后缀中文") {
		out += m.Push([]byte{b})
	}
	if out += m.Finish(); out != "前缀中文 **** 后缀中文" {
		t.Errorf("bytes: %q", out)
	}
}
