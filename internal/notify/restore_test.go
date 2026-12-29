package notify_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/lazygophers/aidog/internal/db"
	"github.com/lazygophers/aidog/internal/mgmt"
	"github.com/lazygophers/aidog/internal/notify"
)

// Over HTTP the form reads "***" for secrets; sending it back must keep the stored ones.
func TestSettingsSetKeepsMaskedSecrets(t *testing.T) {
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
	front := httptest.NewServer(mgmt.New(d))
	defer front.Close()
	set := func(secret, hook string) {
		body := `{"settings":{"rules":[],"channels":{"telegram":{"bot_token":"` + secret + `","chat_id":"1"},"webhook":{"url":"` + hook +
			`"},"email":{"smtp_host":"h","password":"` + secret + `","from":"a@x.test","to":"b@x.test"}}}}`
		resp, err := http.Post(front.URL+"/api/rpc/notification_settings_set", "application/json", strings.NewReader(body))
		if err != nil || resp.StatusCode != 200 {
			t.Fatal(resp, err)
		}
		resp.Body.Close()
	}
	for _, step := range [][2]string{{"S3CRET", "http://hook"}, {"***", "***"}, {"••••", "***"}} {
		set(step[0], step[1])
		c := notify.Load(d).Channels
		if c.Telegram.BotToken != "S3CRET" || c.Email.Password != "S3CRET" || c.Webhook.URL != "http://hook" {
			t.Fatalf("after %q: %+v %+v %+v", step, *c.Telegram, *c.Email, *c.Webhook)
		}
	}
}
