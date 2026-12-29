package notify

import (
	"bufio"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/router"
)

func testDB(t *testing.T) *db.DB {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME")) // os.UserHomeDir on Windows
	d, err := db.OpenAll(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Migrate(); err != nil {
		t.Fatal(err)
	}
	return d
}

func setSettings(t *testing.T, d *db.DB, raw string) {
	t.Helper()
	if err := db.SetSetting(d, "notification", "settings", raw); err != nil {
		t.Fatal(err)
	}
	router.InvalidateSettings(d)
}

func column(t *testing.T, d *db.DB, q string) (out []string) {
	t.Helper()
	rows, err := d.Log.Read.Query(q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func str(s string) *string { return &s }

func TestDispatchRulesAndChannels(t *testing.T) {
	d := testDB(t)
	calls := fakePlayer(t, nil)
	r := Dispatch(d, false, str("Stop"), "", nil, map[string]string{"project": "demo"})
	if !r.Dispatched || !r.Inbox || !r.Popup || !r.Sound || !r.TTS || r.Title != "demo" || r.InboxID == nil {
		t.Fatalf("stop event: %+v", r)
	}
	// Without a shell there is no popup and no beep; speech is still dispatched.
	// Windows passes the text to PowerShell in an environment variable, not as an argument.
	if got := calls(); len(got) != 1 || runtime.GOOS != "windows" && !strings.HasSuffix(got[0], "demo task completed 5m0s") {
		t.Fatal("audio", got)
	}
	got := column(t, d, "SELECT channel || ':' || status FROM notification_delivery ORDER BY id")
	if strings.Join(got, ",") != "inbox:success,tts:success" {
		t.Fatal(got)
	}
	// Disturb-free keeps the inbox and drops the interrupting channels.
	setSettings(t, d, `{"rules":[],"dnd_enabled":true}`)
	r = Dispatch(d, false, nil, "error", str("boom"), map[string]string{})
	if !r.Inbox || r.Popup || r.Sound || r.TTS || r.Body != "boom" {
		t.Fatalf("dnd: %+v", r)
	}
	setSettings(t, d, `{"rules":[],"enabled":false}`)
	if r = Dispatch(d, false, nil, "error", nil, map[string]string{}); r.Dispatched || r.Body == "" {
		t.Fatalf("off: %+v", r)
	}
	// permission_prompt duplicates PermissionRequest: inbox only.
	setSettings(t, d, `{"rules":[]}`)
	r = Dispatch(d, false, str("Notification"), "", nil, map[string]string{"notification_type": "permission_prompt"})
	if !r.Inbox || r.Popup || r.TTS {
		t.Fatalf("permission prompt: %+v", r)
	}
}

func TestOldSettingsShapeResetsToPresets(t *testing.T) {
	d := testDB(t)
	setSettings(t, d, `{"enabled":false,"tts_backend":"mac_say","inbox_retention_days":3,"channels":{"bark":{"url":"http://b"}}}`)
	s := Load(d)
	if !s.Enabled || s.TTSBackend != "mac_say" || s.InboxRetentionDays != 3 || s.Channels.Bark == nil || len(s.Rules) != 6 {
		t.Fatalf("%+v", s)
	}
}

func TestWebhookRetriesAndRecords(t *testing.T) {
	d := testDB(t)
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		bodies = append(bodies, r.Header.Get("content-type")+" "+string(b))
		if len(bodies) < 3 {
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "no")
		}
	}))
	defer srv.Close()
	var slept []time.Duration
	sleep = func(d time.Duration) { slept = append(slept, d) }
	defer func() { sleep = time.Sleep }()
	setSettings(t, d, `{"rules":[],"channels":{"webhook":{"url":"`+srv.URL+`"},"telegram":{"bot_token":"SECRET","chat_id":"1","api_base":"http://127.0.0.1:1"}}}`)
	sum, err := TestChannel(d, "webhook")
	if err != nil || !sum.OK || sum.Attempts != 3 || sum.Error != "" || len(slept) != 2 || slept[1] != 2*time.Second {
		t.Fatalf("%+v %v %v", sum, err, slept)
	}
	want := `application/json {"title":"AiDog 渠道测试","body":"这是一条测试通知（test send）。"}`
	if bodies[0] != want {
		t.Fatal(bodies[0])
	}
	sum, _ = TestChannel(d, "telegram")
	if sum.OK || strings.Contains(sum.Error, "SECRET") || !strings.Contains(sum.Error, "***") {
		t.Fatalf("%+v", sum)
	}
	if _, err := TestChannel(d, "bark"); err == nil || err.Error() != "渠道 bark 未配置" {
		t.Fatal(err)
	}
	if _, err := TestChannel(d, "nope"); err == nil || err.Error() != "未知渠道：nope" {
		t.Fatal(err)
	}
	got := column(t, d, "SELECT channel || ':' || status FROM notification_delivery ORDER BY id")
	if strings.Join(got, ",") != "webhook:success,telegram:failed" {
		t.Fatal(got)
	}
}

// smtpServer is a fake server that offers STARTTLS; it reports the commands and the message.
func smtpServer(t *testing.T) (port int, log func() string) {
	t.Helper()
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var mu sync.Mutex
	var seen strings.Builder
	note := func(s string) { mu.Lock(); defer mu.Unlock(); seen.WriteString(s) }
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		say := func(s string) { _, _ = io.WriteString(c, s+"\r\n") }
		say("220 fake")
		secure := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			note(line)
			switch verb, _, _ := strings.Cut(strings.TrimSpace(line), " "); verb {
			case "EHLO":
				if secure {
					say("250-fake\r\n250 AUTH PLAIN")
				} else {
					say("250-fake\r\n250 STARTTLS")
				}
			case "STARTTLS":
				say("220 go")
				c = tls.Server(c, cfg)
				r = bufio.NewReader(c)
				secure = true
			case "AUTH":
				say("235 ok")
			case "DATA":
				say("354 go")
				for {
					l, err := r.ReadString('\n')
					if err != nil {
						return
					}
					note(l)
					if l == ".\r\n" {
						break
					}
				}
				say("250 ok")
			case "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, func() string { mu.Lock(); defer mu.Unlock(); return seen.String() }
}

func TestEmailUsesStartTLSOn587(t *testing.T) {
	d := testDB(t)
	if !startTLSPort(587) || startTLSPort(465) {
		t.Fatal("587 alone starts in clear text")
	}
	port, log := smtpServer(t)
	oldPort, oldTLS := startTLSPort, tlsConfig
	startTLSPort = func(p int) bool { return p == port }
	tlsConfig = func(string) *tls.Config { return &tls.Config{InsecureSkipVerify: true} }
	defer func() { startTLSPort, tlsConfig = oldPort, oldTLS }()
	setSettings(t, d, `{"rules":[],"channels":{"email":{"smtp_host":"127.0.0.1","smtp_port":`+strconv.Itoa(port)+`,"username":"u","password":"PW","from":"a@x.test","to":"B <b@x.test>"}}}`)
	sum, err := TestChannel(d, "email")
	if err != nil || !sum.OK || sum.Attempts != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	got := log()
	for _, want := range []string{"STARTTLS\r\n", "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00u\x00PW")),
		"MAIL FROM:<a@x.test>", "RCPT TO:<b@x.test>", "Content-Type: text/plain; charset=utf-8", "Subject: =?utf-8?"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
}

func TestRuleExpressionErrors(t *testing.T) {
	for src, want := range map[string]string{
		`type == "error" && vars.a contains x || (severity != warn)`: "",
		"":            "第 0 字符附近：表达式为空",
		`type = 1`:    "第 5 字符附近：非法符号（可用：== != contains && || 括号）",
		`type == "a`:  "第 8 字符附近：字符串缺少收尾双引号",
		`type == a b`: `第 10 字符附近：多余的内容：Ident("b")`,
		`(type == a`:  "第 10 字符附近：期望右括号，收到 Eof",
		`== a`:        `第 0 字符附近：期望字段名或左括号，收到 Op("==")`,
		`type a`:      `第 5 字符附近：期望比较符（== != contains），收到 Ident("a")`,
		`type == (`:   `第 8 字符附近：期望值（字符串/数字/裸词），收到 Op("(")`,
	} {
		got := ""
		if err := CompileExpr(src); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", src, got, want)
		}
	}
}

func TestQuotaForecastOncePerWindow(t *testing.T) {
	d := testDB(t)
	start := time.Now().Add(-10 * time.Minute).UnixMilli()
	// The dedup gate is process wide: a fresh id keeps repeated runs independent.
	id := time.Now().UnixNano()%1_000_000 + 1
	if _, err := d.Platform.Write.Exec(`INSERT INTO platform (id, name, platform_type, base_url, api_key, est_coding_plan, created_at, updated_at)
		VALUES (?, 'p', 'glm_coding', '', '', ?, 1, 1)`, id, `{"tiers":[{"name":"five_hour","est_utilization":90,"window_start":`+strconv.FormatInt(start, 10)+`}]}`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		Forecast(d, id, "glm_coding")
	}
	deadline := time.Now().Add(3 * time.Second)
	var got []string
	for got = nil; len(got) == 0 && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got = column(t, d, "SELECT notif_type || '|' || severity || '|' || source || '|' || body FROM notification")
	}
	time.Sleep(100 * time.Millisecond)
	got = column(t, d, "SELECT notif_type || '|' || severity || '|' || source || '|' || body FROM notification")
	if len(got) != 1 || !strings.HasPrefix(got[0], "quota_exhaust_forecast|warn|proxy|glm_coding ") || !strings.Contains(got[0], "five_hour") {
		t.Fatal(got)
	}
}
