package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

type fakeDoer struct {
	err    error
	method string
	url    string
	header http.Header
	body   []byte
	calls  int
}

func (f *fakeDoer) Do(_ context.Context, method, rawURL string, header http.Header, body []byte) ([]byte, error) {
	f.calls++
	f.method, f.url, f.header, f.body = method, rawURL, header, body
	return nil, f.err
}

func TestNotify(t *testing.T) {
	doer := &fakeDoer{}
	discord := &Discord{Client: doer, WebhookURL: "https://discord.test/api/webhooks/1/token"}

	if err := discord.Notify(t.Context(), "hello @everyone"); err != nil {
		t.Fatal(err)
	}
	if doer.method != http.MethodPost || doer.url != "https://discord.test/api/webhooks/1/token?wait=true" {
		t.Errorf("request = %s %s", doer.method, doer.url)
	}
	if got := doer.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q", got)
	}
	var sent struct {
		Content         string `json:"content"`
		AllowedMentions struct {
			Parse []string `json:"parse"`
		} `json:"allowed_mentions"`
	}
	if err := json.Unmarshal(doer.body, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Content != "hello @everyone" {
		t.Errorf("content = %q", sent.Content)
	}
	// メンションを無効にするには、空の配列を明示して送る必要がある (省略や null では無効にならない)
	if !strings.Contains(string(doer.body), `"allowed_mentions":{"parse":[]}`) {
		t.Errorf("body = %s", doer.body)
	}
}

func TestNotifyKeepsExistingQuery(t *testing.T) {
	doer := &fakeDoer{}
	discord := &Discord{Client: doer, WebhookURL: "https://discord.test/api/webhooks/1/token?thread_id=9"}
	if err := discord.Notify(t.Context(), "x"); err != nil {
		t.Fatal(err)
	}
	if doer.url != "https://discord.test/api/webhooks/1/token?thread_id=9&wait=true" {
		t.Errorf("url = %q", doer.url)
	}
}

func TestNotifyTruncatesLongMessages(t *testing.T) {
	doer := &fakeDoer{}
	discord := &Discord{Client: doer, WebhookURL: "https://discord.test/hook"}
	if err := discord.Notify(t.Context(), strings.Repeat("あ", 3000)); err != nil {
		t.Fatal(err)
	}
	var sent struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(doer.body, &sent); err != nil {
		t.Fatal(err)
	}
	if got := utf8.RuneCountInString(sent.Content); got != 2000 {
		t.Errorf("runes = %d", got)
	}
	if !strings.HasSuffix(sent.Content, "…") {
		t.Error("truncated message should end with an ellipsis")
	}
}

func TestNotifyRejectsInvalidWebhookURL(t *testing.T) {
	for _, raw := range []string{"", "http://discord.test/hook", "not a url", "https://"} {
		doer := &fakeDoer{}
		err := (&Discord{Client: doer, WebhookURL: raw}).Notify(t.Context(), "x")
		if err == nil || doer.calls != 0 {
			t.Errorf("%q: err = %v, calls = %d", raw, err, doer.calls)
		}
		if raw != "" && err != nil && strings.Contains(err.Error(), raw) {
			t.Errorf("error must not contain the URL: %v", err)
		}
	}
}

func TestNotifyReturnsSendError(t *testing.T) {
	doer := &fakeDoer{err: errors.New("HTTP 404")}
	if err := (&Discord{Client: doer, WebhookURL: "https://discord.test/hook"}).Notify(t.Context(), "x"); err == nil {
		t.Fatal("want error")
	}
}

func TestTruncate(t *testing.T) {
	tests := []struct {
		text  string
		limit int
		want  string
	}{
		{"abc", 5, "abc"},
		{"abcde", 5, "abcde"},
		{"abcdef", 5, "abcd…"},
		{"あいうえお", 3, "あい…"},
		{"abc", 0, ""},
	}
	for _, tt := range tests {
		if got := Truncate(tt.text, tt.limit); got != tt.want {
			t.Errorf("Truncate(%q, %d) = %q, want %q", tt.text, tt.limit, got, tt.want)
		}
	}
}
