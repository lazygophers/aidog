package notify

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lazygophers/aidog/internal/db"
)

var (
	// HTTPClient is the client of webhook calls; the kernel plugs in the proxy aware one.
	HTTPClient = func() *http.Client { return http.DefaultClient }
	sleep      = time.Sleep
)

const maxAttempts = 3

// Summary is the final state of one external delivery.
type Summary struct {
	Channel    string `json:"channel"`
	OK         bool   `json:"ok"`
	Error      string `json:"error"`
	DurationMS int64  `json:"duration_ms"`
	Attempts   uint32 `json:"attempts"`
}

func configured(channel string, c ExternalChannels) bool {
	switch channel {
	case "webhook":
		return c.Webhook != nil && c.Webhook.URL != ""
	case "telegram":
		return c.Telegram != nil && c.Telegram.BotToken != "" && c.Telegram.ChatID != ""
	case "bark":
		return c.Bark != nil && c.Bark.URL != ""
	case "discord":
		return c.Discord != nil && c.Discord.URL != ""
	case "slack":
		return c.Slack != nil && c.Slack.URL != ""
	case "feishu":
		return c.Feishu != nil && c.Feishu.URL != ""
	case "email":
		return c.Email != nil && c.Email.SMTPHost != "" && c.Email.From != "" && c.Email.To != ""
	}
	return false
}

// post sends a JSON body; a non 2xx answer is an error with the first 200 characters.
func post(name, target string, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("%s send: builder error", name)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := HTTPClient().Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			return fmt.Errorf("%s send: error sending request for url (%s)", name, target)
		}
		return fmt.Errorf("%s send: %w", name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 == 2 {
		return nil
	}
	text, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	short := []rune(string(text))
	if len(short) > 200 {
		short = append(short[:200], '…')
	}
	reason := http.StatusText(resp.StatusCode)
	if reason == "" {
		reason = "<unknown status code>"
	}
	return fmt.Errorf("%s HTTP %d %s: %s", name, resp.StatusCode, reason, string(short))
}

func send(channel string, c ExternalChannels, title, body string) error {
	both := title + "\n" + body
	switch channel {
	case "webhook":
		tpl := c.Webhook.Template
		if strings.TrimSpace(tpl) == "" {
			tpl = `{"title":"{title}","body":"{body}"}`
		}
		return post("webhook", c.Webhook.URL, []byte(strings.ReplaceAll(strings.ReplaceAll(tpl, "{title}", title), "{body}", body)))
	case "telegram":
		base := c.Telegram.APIBase
		if base == "" {
			base = "https://api.telegram.org"
		}
		return post("telegram", base+"/bot"+c.Telegram.BotToken+"/sendMessage", marshal(struct {
			ChatID string `json:"chat_id"`
			Text   string `json:"text"`
		}{c.Telegram.ChatID, both}))
	case "bark":
		return post("bark", c.Bark.URL, marshal(struct {
			Title string `json:"title"`
			Body  string `json:"body"`
		}{title, body}))
	case "discord":
		return post("discord", c.Discord.URL, marshal(map[string]string{"content": both}))
	case "slack":
		return post("slack", c.Slack.URL, marshal(map[string]string{"text": both}))
	case "feishu":
		return post("feishu", c.Feishu.URL, marshal(struct {
			MsgType string            `json:"msg_type"`
			Content map[string]string `json:"content"`
		}{"text", map[string]string{"text": both}}))
	}
	return sendEmail(*c.Email, title, body)
}

// deliver sends with retries after 1 and 2 seconds and records the final state.
func deliver(d *db.DB, channel string, c ExternalChannels, title, body, key string) Summary {
	start := time.Now()
	s := Summary{Channel: channel}
	for {
		s.Attempts++
		err := send(channel, c, title, body)
		if err == nil {
			s.Error = ""
			break
		}
		s.Error = err.Error()
		warn("notify: external send failed on "+channel, errors.New("attempt failed"))
		if s.Attempts >= maxAttempts {
			break
		}
		sleep(time.Duration(s.Attempts) * time.Second)
	}
	// Errors may carry the URL, which holds the bot token.
	if channel == "telegram" && c.Telegram != nil && c.Telegram.BotToken != "" {
		s.Error = strings.ReplaceAll(s.Error, c.Telegram.BotToken, "***")
	}
	if channel == "email" && c.Email != nil && c.Email.Password != "" {
		s.Error = strings.ReplaceAll(s.Error, c.Email.Password, "***")
	}
	s.OK, s.DurationMS = s.Error == "", time.Since(start).Milliseconds()
	status := "success"
	if !s.OK {
		status = "failed"
	}
	record(d, key, channel, status, s.Error, s.DurationMS)
	return s
}

// TestChannel sends the test message of the settings page.
func TestChannel(d *db.DB, channel string) (Summary, error) {
	c := Load(d).Channels
	switch channel {
	case "webhook", "telegram", "bark", "discord", "slack", "email", "feishu":
	default:
		return Summary{}, errors.New("未知渠道：" + channel)
	}
	if !configured(channel, c) {
		return Summary{}, errors.New("渠道 " + channel + " 未配置")
	}
	return deliver(d, channel, c, "AiDog 渠道测试", "这是一条测试通知（test send）。", "test"), nil
}
