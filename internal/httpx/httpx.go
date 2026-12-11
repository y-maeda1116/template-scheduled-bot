// Package httpx は、外部サービスを呼ぶときの決まりごと (タイムアウト・再試行・
// 応答サイズの上限・ステータスの確認) をまとめた HTTP クライアント。
package httpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	defaultTimeout     = 20 * time.Second
	defaultMaxAttempts = 3
	defaultBaseDelay   = 2 * time.Second
	defaultMaxBody     = 5 << 20 // 5 MiB
	maxRetryAfter      = 60 * time.Second
)

// StatusError は 2xx 以外の応答を表す。
type StatusError struct {
	Code int
	Body string // 応答の先頭部分 (原因調査用)
}

func (e *StatusError) Error() string {
	if e.Body == "" {
		return fmt.Sprintf("HTTP %d", e.Code)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Code, e.Body)
}

// Client は再試行つきの HTTP クライアント。ゼロ値では使わず New で作る。
type Client struct {
	HTTP        *http.Client
	UserAgent   string
	MaxAttempts int
	BaseDelay   time.Duration
	MaxBody     int64

	// sleep はテストで待ち時間を無くすために差し替える。
	sleep func(ctx context.Context, d time.Duration) error
}

// New は既定値のクライアントを返す。
func New(userAgent string) *Client {
	return &Client{
		HTTP:        &http.Client{Timeout: defaultTimeout},
		UserAgent:   userAgent,
		MaxAttempts: defaultMaxAttempts,
		BaseDelay:   defaultBaseDelay,
		MaxBody:     defaultMaxBody,
		sleep:       sleepContext,
	}
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// Do はリクエストを送り、2xx の応答本文を返す。
//
// 通信エラー・429・5xx は待ってから再試行する。それ以外の 4xx (403 など) は再試行しても
// 変わらないので、すぐに *StatusError を返す。エラーメッセージに URL のパスやクエリは
// 含めない (Webhook の URL のように、URL そのものが秘密の場合があるため)。
func (c *Client) Do(ctx context.Context, method, rawURL string, header http.Header, body []byte) ([]byte, error) {
	target := Redact(rawURL)
	var lastErr error
	for attempt := 1; attempt <= c.MaxAttempts; attempt++ {
		data, retryAfter, err := c.once(ctx, method, rawURL, header, body)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !retryable(err) || attempt == c.MaxAttempts {
			break
		}
		delay := c.BaseDelay << (attempt - 1)
		if retryAfter > 0 {
			delay = min(retryAfter, maxRetryAfter)
		}
		if err := c.sleep(ctx, delay); err != nil {
			return nil, fmt.Errorf("%s %s: %w", method, target, err)
		}
	}
	return nil, fmt.Errorf("%s %s: %w", method, target, lastErr)
}

func (c *Client) once(ctx context.Context, method, rawURL string, header http.Header, body []byte) ([]byte, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, bytes.NewReader(body))
	if err != nil {
		return nil, 0, errors.New("invalid request URL")
	}
	for key, values := range header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}

	resp, err := c.HTTP.Do(req)
	if err != nil {
		// *url.Error は URL 全体を文字列に含むので、中身のエラーだけを取り出す
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, 0, &transportError{err: err}
	}
	defer resp.Body.Close() //nolint:errcheck // 読み取り専用の応答で、閉じる失敗に対処の余地がない

	data, err := io.ReadAll(io.LimitReader(resp.Body, c.MaxBody+1))
	if err != nil {
		return nil, 0, &transportError{err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, parseRetryAfter(resp.Header.Get("Retry-After")), &StatusError{
			Code: resp.StatusCode,
			Body: snippet(data),
		}
	}
	if int64(len(data)) > c.MaxBody {
		return nil, 0, fmt.Errorf("response body exceeds %d bytes", c.MaxBody)
	}
	return data, 0, nil
}

// transportError は通信そのものの失敗 (接続できない・途中で切れた) を表す。
type transportError struct{ err error }

func (e *transportError) Error() string { return e.err.Error() }
func (e *transportError) Unwrap() error { return e.err }

func retryable(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var statusErr *StatusError
	if errors.As(err, &statusErr) {
		return statusErr.Code == http.StatusTooManyRequests || statusErr.Code >= 500
	}
	var transportErr *transportError
	return errors.As(err, &transportErr)
}

// parseRetryAfter は秒数の Retry-After を読む (日付形式と小数は Discord が返す形だけ扱う)。
func parseRetryAfter(value string) time.Duration {
	seconds, err := strconv.ParseFloat(value, 64)
	if err != nil || seconds <= 0 {
		return 0
	}
	return time.Duration(seconds * float64(time.Second))
}

func snippet(data []byte) string {
	const limit = 200
	if len(data) > limit {
		data = data[:limit]
	}
	return string(bytes.ToValidUTF8(data, []byte("?")))
}

// Redact は URL をスキームとホストだけにする。ログやエラーに URL を出すときに使う。
func Redact(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return "(invalid URL)"
	}
	return parsed.Scheme + "://" + parsed.Host
}
