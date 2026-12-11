package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeServices は GitHub API と Discord の Webhook を 1 台の TLS サーバーで演じる。
type fakeServices struct {
	*httptest.Server
	mu            sync.Mutex
	releases      string
	releaseStatus int
	webhookStatus int
	posted        []string
}

func newFakeServices(t *testing.T) *fakeServices {
	t.Helper()
	f := &fakeServices{releaseStatus: http.StatusOK, webhookStatus: http.StatusOK}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/releases":
			w.WriteHeader(f.releaseStatus)
			_, _ = io.WriteString(w, f.releases)
		case r.Method == http.MethodPost && r.URL.Path == "/hook/SECRET":
			if f.webhookStatus != http.StatusOK {
				w.WriteHeader(f.webhookStatus)
				return
			}
			var body struct {
				Content string `json:"content"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("webhook body: %v", err)
			}
			f.posted = append(f.posted, body.Content)
			_, _ = io.WriteString(w, `{}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func release(id, tag string) string {
	return `{"id":` + id + `,"name":"","tag_name":"` + tag + `","html_url":"https://github.com/o/r/releases/tag/` + tag + `"}`
}

type runOutput struct {
	code   int
	stdout string
	stderr string
}

func (f *fakeServices) run(t *testing.T, statePath string, env map[string]string, args ...string) runOutput {
	t.Helper()
	base := map[string]string{
		"WATCH_REPO":          "o/r",
		"GITHUB_API_URL":      f.URL,
		"DISCORD_WEBHOOK_URL": f.URL + "/hook/SECRET",
	}
	for key, value := range env {
		base[key] = value
	}
	var stdout, stderr bytes.Buffer
	args = append([]string{"-state", statePath}, args...)
	code := run(t.Context(), args, func(key string) string { return base[key] }, &stdout, &stderr, f.Client())
	return runOutput{code: code, stdout: stdout.String(), stderr: stderr.String()}
}

func TestRunEndToEnd(t *testing.T) {
	services := newFakeServices(t)
	statePath := filepath.Join(t.TempDir(), "data", "state.json")

	// 1 回目: 初回は記録だけで、通知しない
	services.releases = `[` + release("2", "v1.1.0") + `,` + release("1", "v1.0.0") + `]`
	if out := services.run(t, statePath, nil); out.code != 0 {
		t.Fatalf("first run: code = %d, stderr = %s", out.code, out.stderr)
	}
	if len(services.posted) != 0 {
		t.Fatalf("first run must not notify: %v", services.posted)
	}

	// 2 回目: 新着なし
	if out := services.run(t, statePath, nil); out.code != 0 || len(services.posted) != 0 {
		t.Fatalf("second run: code = %d, posted = %v", out.code, services.posted)
	}

	// 3 回目: 新着 1 件を通知する
	services.releases = `[` + release("3", "v1.2.0") + `,` + release("2", "v1.1.0") + `,` + release("1", "v1.0.0") + `]`
	if out := services.run(t, statePath, nil); out.code != 0 {
		t.Fatalf("third run: code = %d, stderr = %s", out.code, out.stderr)
	}
	want := "新着: v1.2.0\nhttps://github.com/o/r/releases/tag/v1.2.0"
	if len(services.posted) != 1 || services.posted[0] != want {
		t.Fatalf("posted = %q", services.posted)
	}

	// 4 回目: 同じものは二度送らない
	if out := services.run(t, statePath, nil); out.code != 0 || len(services.posted) != 1 {
		t.Fatalf("fourth run: code = %d, posted = %v", out.code, services.posted)
	}
}

func TestRunDryRunNeedsNoWebhookAndWritesNothing(t *testing.T) {
	services := newFakeServices(t)
	services.releases = `[` + release("1", "v1.0.0") + `]`
	statePath := filepath.Join(t.TempDir(), "state.json")

	out := services.run(t, statePath, map[string]string{"DISCORD_WEBHOOK_URL": ""}, "-dry-run")
	if out.code != 0 {
		t.Fatalf("code = %d, stderr = %s", out.code, out.stderr)
	}
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Errorf("dry-run must not write the state file (err = %v)", err)
	}
}

func TestRunFailsWithoutWebhook(t *testing.T) {
	services := newFakeServices(t)
	out := services.run(t, filepath.Join(t.TempDir(), "state.json"), map[string]string{"DISCORD_WEBHOOK_URL": ""})
	if out.code != 2 || !strings.Contains(out.stderr, "DISCORD_WEBHOOK_URL is not set") {
		t.Fatalf("code = %d, stderr = %s", out.code, out.stderr)
	}
}

func TestRunFailsOnInvalidArguments(t *testing.T) {
	services := newFakeServices(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	for _, args := range [][]string{{"-repo", "not a repo"}, {"-unknown"}, {"extra"}} {
		if out := services.run(t, statePath, nil, args...); out.code != 2 {
			t.Errorf("%v: code = %d", args, out.code)
		}
	}
}

func TestRunFailsWhenSourceIsBlocked(t *testing.T) {
	services := newFakeServices(t)
	services.releaseStatus = http.StatusForbidden
	statePath := filepath.Join(t.TempDir(), "state.json")

	out := services.run(t, statePath, nil)
	if out.code != 1 || !strings.Contains(out.stderr, "HTTP 403") {
		t.Fatalf("code = %d, stderr = %s", out.code, out.stderr)
	}
	// 失敗した初回は「初期化済み」として保存しない (次に成功した回が初回になる)
	if _, err := os.Stat(statePath); !os.IsNotExist(err) {
		t.Errorf("state file must not be created (err = %v)", err)
	}
}

func TestRunFailsOnZeroItems(t *testing.T) {
	services := newFakeServices(t)
	services.releases = `[]`
	if out := services.run(t, filepath.Join(t.TempDir(), "state.json"), nil); out.code != 1 {
		t.Fatalf("code = %d, stderr = %s", out.code, out.stderr)
	}
}

func TestRunFailsOnBrokenState(t *testing.T) {
	services := newFakeServices(t)
	services.releases = `[` + release("1", "v1.0.0") + `]`
	statePath := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(statePath, []byte(`{broken`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out := services.run(t, statePath, nil); out.code != 1 {
		t.Fatalf("code = %d", out.code)
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{broken` {
		t.Errorf("broken state must be left untouched for investigation: %q", data)
	}
}

func TestRunNeverLogsWebhookURL(t *testing.T) {
	services := newFakeServices(t)
	statePath := filepath.Join(t.TempDir(), "state.json")
	services.releases = `[` + release("1", "v1.0.0") + `]`
	if out := services.run(t, statePath, nil); out.code != 0 {
		t.Fatalf("setup: code = %d, stderr = %s", out.code, out.stderr)
	}

	services.releases = `[` + release("2", "v1.1.0") + `,` + release("1", "v1.0.0") + `]`
	services.webhookStatus = http.StatusNotFound
	out := services.run(t, statePath, nil)
	if out.code != 1 {
		t.Fatalf("code = %d", out.code)
	}
	if strings.Contains(out.stderr, "SECRET") || strings.Contains(out.stdout, "SECRET") {
		t.Errorf("webhook URL leaked: %s", out.stderr)
	}

	// 送れなかった項目は記録されず、復旧後に送られる
	services.webhookStatus = http.StatusOK
	if out := services.run(t, statePath, nil); out.code != 0 || len(services.posted) != 1 {
		t.Fatalf("retry: code = %d, posted = %v, stderr = %s", out.code, services.posted, out.stderr)
	}
}
