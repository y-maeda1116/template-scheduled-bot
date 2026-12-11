// Package notify は通知を送る。サンプルは Discord の Webhook。
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// maxContentRunes は Discord の content の上限 (2000 文字)。
const maxContentRunes = 2000

// Doer は HTTP リクエストを送る (httpx.Client が満たす)。
type Doer interface {
	Do(ctx context.Context, method, rawURL string, header http.Header, body []byte) ([]byte, error)
}

// Discord は Webhook でメッセージを送る。
type Discord struct {
	Client     Doer
	WebhookURL string
}

// ValidateWebhookURL は https の URL かを確かめる。
// エラーに URL の中身は含めない (Webhook の URL は、それ自体が投稿の権限になる秘密)。
func ValidateWebhookURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return errors.New("webhook URL must be an https URL")
	}
	return nil
}

type payload struct {
	Content         string          `json:"content"`
	AllowedMentions allowedMentions `json:"allowed_mentions"`
}

type allowedMentions struct {
	Parse []string `json:"parse"`
}

// Notify はメッセージを 1 通送る。
func (d *Discord) Notify(ctx context.Context, message string) error {
	if err := ValidateWebhookURL(d.WebhookURL); err != nil {
		return err
	}
	body, err := json.Marshal(payload{
		Content: Truncate(message, maxContentRunes),
		// 取得した文字列に @everyone などが入っていても、メンションとして扱わせない
		AllowedMentions: allowedMentions{Parse: []string{}},
	})
	if err != nil {
		return fmt.Errorf("encode payload: %w", err)
	}
	// wait=true で、Discord が受け付けたことを確かめてから戻る
	target := d.WebhookURL + "?wait=true"
	if strings.Contains(d.WebhookURL, "?") {
		target = d.WebhookURL + "&wait=true"
	}
	if _, err := d.Client.Do(ctx, http.MethodPost, target, http.Header{"Content-Type": {"application/json"}}, body); err != nil {
		return fmt.Errorf("send to Discord: %w", err)
	}
	return nil
}

// Truncate は文字数 (rune) で切り詰め、切ったときは末尾を「…」にする。
func Truncate(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	return string(runes[:limit-1]) + "…"
}
