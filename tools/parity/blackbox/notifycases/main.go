// notifycases checks the notification and backup commands on two kernels. With -cases it replays
// the sample files through rpccase on each. Without, it plays one delivery scenario on each
// (/api/notify, test send, breaker, webhook) and compares what was recorded and sent, then has
// kernel A open the backup kernel B wrote. Run from the repo root. It puts silent "say" and
// "afplay" scripts first in PATH, so neither kernel makes a sound, and compares their calls.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/lazygophers/aidog/tools/parity/internal/harness"
)

var (
	mu   sync.Mutex
	sent []string
)

// upstream answers 401 to model calls (that opens a health aware breaker) and records webhooks.
func upstream(port int) (string, error) {
	l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", err
	}
	go func() {
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.URL.Path, "/fail/") {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Path != "/hook" {
				return
			}
			mu.Lock()
			defer mu.Unlock()
			sent = append(sent, r.Header.Get("Content-Type")+" "+string(b))
		}))
	}()
	return "http://" + l.Addr().String(), nil
}

var volatile = regexp.MustCompile(`"(id|created_at|updated_at|duration_ms|inbox_id|read_at)":\d+|"(action_key|request_id)":"[0-9a-z]*"`)

func call(base, cmd, args string) (string, error) {
	var a any
	if err := json.Unmarshal([]byte(args), &a); err != nil {
		return "", fmt.Errorf("%s: %w", cmd, err)
	}
	st, body, err := harness.RPC(base, cmd, a)
	if err != nil {
		return "", err
	}
	var v any
	if json.Unmarshal(body, &v) == nil {
		body, _ = json.Marshal(v)
	}
	return fmt.Sprintf("%d %s", st, volatile.ReplaceAllString(string(body), `"x":0`)), nil
}

func post(url, key, body string) (string, error) {
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := harness.Client().Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return fmt.Sprintf("%d %s", resp.StatusCode, b), nil
}

func scenario(base, up string) (out []string, err error) {
	step := func(cmd, args string) {
		var a string
		if err == nil {
			a, err = call(base, cmd, args)
			out = append(out, cmd+" "+a)
		}
	}
	notify := func(body string) {
		if err != nil {
			return
		}
		var a string
		a, err = post(base+"/api/notify", "nc-group", body)
		out = append(out, "notify "+a)
		time.Sleep(700 * time.Millisecond)
	}
	step("notification_settings_set", `{"settings":{"rules":[{"id":"all","name":"all","enabled":true,"action":{"channels":["popup","inbox","sound","tts","webhook"]}}],"channels":{"webhook":{"url":"`+up+`/hook"}}}}`)
	step("platform_create", `{"input":{"name":"nc","platform_type":"openai","base_url":"`+up+`/fail/v1","api_key":"sk-fake","extra":"{\"z\":1.50,\"_ui_x\":1,\"note\":\"<é  >\",\"e\":1E2}","models":{"default":"m","gpt":"m"},"endpoints":[{"protocol":"openai","base_url":"`+up+`/fail/v1","client_type":"default"}],"auto_group":false,"quota_source":"manual"}}`)
	step("group_create", `{"input":{"name":"nc-group","group_key":"nc-group","routing_mode":"health_aware","source_protocol":"openai","max_retries":1}}`)
	step("group_set_platforms", `{"input":{"group_id":1,"platforms":[{"platform_id":1,"priority":1,"weight":1}]}}`)
	notify(`{"event":"Stop","type":"","vars":{"project":"demo","time":"t"}}`)
	notify(`{"type":"error","content":"boom {project}","vars":{"time":"t"}}`)
	notify(`{"type":"custom_thing","vars":{"time":"t"}}`)
	notify(`{"event":"PermissionRequest","type":"","vars":{"tool_name":"mcp__srv__do","time":"t"}}`)
	if err == nil {
		_, err = post(base+"/v1/chat/completions", "nc-group", `{"model":"gpt-x","messages":[{"role":"user","content":"hi"}]}`)
		time.Sleep(time.Second)
	}
	step("notification_inbox_list", "{}")
	step("notification_delivery_list", "{}")
	step("notification_delivery_stats", "{}")
	step("notification_unread_count", "{}")
	step("notification_mark_read", `{"ids":[1,2]}`)
	step("notification_unread_count", "{}")
	step("notification_test_tts", `{"text":"spoken test"}`)
	step("notification_test_beep", "{}")
	time.Sleep(time.Second)
	step("notification_settings_get", "{}")
	return out, err
}

// silence puts players that only log their arguments first in PATH.
func silence() (log string, err error) {
	dir, err := os.MkdirTemp("", "aidog-notifycases-players-")
	if err != nil {
		return "", err
	}
	log = filepath.Join(dir, "calls.log")
	for _, name := range []string{"say", "afplay"} {
		script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			return "", err
		}
	}
	return log, os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// kernel runs f against an isolated kernel.
func kernel(bin string, port int, f func(base string) error) error {
	home := fmt.Sprintf("/tmp/aidog-notifycases-%d", time.Now().UnixNano())
	defer os.RemoveAll(home)
	k, err := harness.StartKernel(bin, home, port)
	if err != nil {
		return err
	}
	defer k.Stop()
	return f(k.Base())
}

func main() {
	a := flag.String("a", "", "reference kernel binary")
	b := flag.String("b", "", "kernel binary under test")
	port := flag.Int("port", 19940, "kernel port")
	upPort := flag.Int("up-port", 18940, "fake upstream port")
	cases := flag.String("cases", "", "replay these sample files through rpccase")
	rpccase := flag.String("rpccase", "", "rpccase binary (with -cases)")
	flag.Parse()
	fail := func(err error) {
		if err != nil {
			fmt.Fprintln(os.Stderr, "notifycases:", err)
			os.Exit(1)
		}
	}
	players, err := silence()
	fail(err)
	defer os.RemoveAll(filepath.Dir(players))
	up, err := upstream(*upPort)
	fail(err)
	if *cases != "" {
		for _, bin := range []string{*a, *b} {
			fmt.Println("kernel:", bin)
			fail(kernel(bin, *port, func(base string) error {
				cmd := exec.Command(*rpccase, "-cases", *cases, "-base", base)
				cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
				return cmd.Run()
			}))
		}
		return
	}
	var answers, hooks, audio [2][]string
	exported := fmt.Sprintf("/tmp/aidog-notifycases-%d.aidogx", time.Now().UnixNano())
	defer os.Remove(exported)
	for i, bin := range []string{*a, *b} {
		fail(kernel(bin, *port, func(base string) (err error) {
			if answers[i], err = scenario(base, up); err != nil {
				return err
			}
			mu.Lock()
			hooks[i], sent = sent, nil
			mu.Unlock()
			played, err := os.ReadFile(players)
			if err != nil {
				return fmt.Errorf("no player was called: %w", err)
			}
			audio[i] = strings.Split(strings.TrimSpace(string(played)), "\n")
			if err := os.Remove(players); err != nil {
				return err
			}
			var r struct {
				OK   bool
				Path string
			}
			_, body, err := harness.RPC(base, "backup_run_now", map[string]any{})
			if err != nil || json.Unmarshal(body, &r) != nil || !r.OK {
				return fmt.Errorf("backup_run_now: %s %v", body, err)
			}
			if i == 1 {
				file, err := os.ReadFile(r.Path)
				if err != nil {
					return err
				}
				return os.WriteFile(exported, file, 0o600)
			}
			return nil
		}))
	}
	diffs := 0
	compare := func(what string, x, y []string) {
		for i := range max(len(x), len(y)) {
			var l, r string
			if i < len(x) {
				l = x[i]
			}
			if i < len(y) {
				r = y[i]
			}
			if l != r {
				diffs++
				fmt.Printf("DIFF %s #%d\n  A: %.2000s\n  B: %.2000s\n", what, i, l, r)
			}
		}
	}
	compare("answer", answers[0], answers[1])
	compare("webhook", hooks[0], hooks[1])
	compare("audio", audio[0], audio[1])
	fmt.Printf("player calls: A=%d B=%d, e.g. %q\n", len(audio[0]), len(audio[1]), audio[1][0])
	for _, line := range answers[1] {
		if strings.HasPrefix(line, "notification_inbox_list") {
			fmt.Printf("B %.3000s\n", line)
		}
	}
	fmt.Printf("webhooks: A=%d B=%d\n", len(hooks[0]), len(hooks[1]))
	fail(kernel(*a, *port, func(base string) error {
		out, err := call(base, "import_read_file", fmt.Sprintf(`{"path":%q}`, exported))
		if err == nil && !strings.HasPrefix(out, "200 ") {
			diffs++
		}
		fmt.Printf("A reads B's backup: %.300s\n", out)
		return err
	}))
	fmt.Printf("notifycases: %d steps, %d differences\n", len(answers[0]), diffs)
	if diffs > 0 {
		os.Exit(1)
	}
}
