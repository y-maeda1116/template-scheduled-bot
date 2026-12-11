package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestClient() (*Client, *[]time.Duration) {
	var slept []time.Duration
	client := New("test-agent")
	client.sleep = func(_ context.Context, d time.Duration) error {
		slept = append(slept, d)
		return nil
	}
	return client, &slept
}

func TestDoReturnsBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("User-Agent"); got != "test-agent" {
			t.Errorf("User-Agent = %q", got)
		}
		if got := r.Header.Get("X-Test"); got != "1" {
			t.Errorf("X-Test = %q", got)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client, _ := newTestClient()
	body, err := client.Do(t.Context(), http.MethodGet, server.URL, http.Header{"X-Test": {"1"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "ok" {
		t.Fatalf("body = %q", body)
	}
}

func TestDoRetriesServerErrors(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) < 3 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client, slept := newTestClient()
	if _, err := client.Do(t.Context(), http.MethodGet, server.URL, nil, nil); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d", calls.Load())
	}
	if len(*slept) != 2 || (*slept)[0] != 2*time.Second || (*slept)[1] != 4*time.Second {
		t.Fatalf("backoff = %v", *slept)
	}
}

func TestDoHonorsRetryAfter(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "0.5")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()

	client, slept := newTestClient()
	if _, err := client.Do(t.Context(), http.MethodGet, server.URL, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(*slept) != 1 || (*slept)[0] != 500*time.Millisecond {
		t.Fatalf("slept = %v", *slept)
	}
}

func TestDoDoesNotRetryClientErrors(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "blocked", http.StatusForbidden)
	}))
	defer server.Close()

	client, _ := newTestClient()
	_, err := client.Do(t.Context(), http.MethodGet, server.URL, nil, nil)
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusForbidden {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestDoGivesUpAfterMaxAttempts(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client, _ := newTestClient()
	if _, err := client.Do(t.Context(), http.MethodGet, server.URL, nil, nil); err == nil {
		t.Fatal("want error")
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestDoRejectsOversizedBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer server.Close()

	client, _ := newTestClient()
	client.MaxBody = 10
	if _, err := client.Do(t.Context(), http.MethodGet, server.URL, nil, nil); err == nil {
		t.Fatal("want error")
	}
}

func TestErrorsDoNotLeakURLPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	secretURL := server.URL + "/api/webhooks/123/SECRET-TOKEN?wait=true"

	client, _ := newTestClient()
	_, err := client.Do(t.Context(), http.MethodPost, secretURL, nil, []byte("{}"))
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("status error leaks URL: %v", err)
	}

	server.Close() // 接続エラーでも漏れないこと
	_, err = client.Do(t.Context(), http.MethodPost, secretURL, nil, []byte("{}"))
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("transport error leaks URL: %v", err)
	}
}

func TestDoStopsWhenContextCanceled(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client := New("test-agent")
	client.BaseDelay = time.Hour
	ctx, cancel := context.WithCancel(t.Context())
	client.sleep = func(ctx context.Context, _ time.Duration) error {
		cancel()
		return ctx.Err()
	}
	if _, err := client.Do(ctx, http.MethodGet, server.URL, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestRedact(t *testing.T) {
	if got := Redact("https://discord.com/api/webhooks/1/token?wait=true"); got != "https://discord.com" {
		t.Fatalf("Redact = %q", got)
	}
	if got := Redact("://bad"); got != "(invalid URL)" {
		t.Fatalf("Redact = %q", got)
	}
}
