// bot は定期実行用のコマンド。監視対象の新着を通知し、通知済みの記録を更新する。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/y-maeda1116/template-scheduled-bot/internal/bot"
	"github.com/y-maeda1116/template-scheduled-bot/internal/httpx"
	"github.com/y-maeda1116/template-scheduled-bot/internal/notify"
	"github.com/y-maeda1116/template-scheduled-bot/internal/source"
	"github.com/y-maeda1116/template-scheduled-bot/internal/state"
)

const (
	userAgent = "template-scheduled-bot (+https://github.com/y-maeda1116/template-scheduled-bot)"
	// runTimeout は 1 回の実行全体の制限時間。通信が固まっても、ジョブが居座らないようにする
	runTimeout = 2 * time.Minute
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(code)
}

// run は終了コードを返す。httpClient はテスト用 (nil なら既定のクライアント)。
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer, httpClient *http.Client) int {
	logger := slog.New(slog.NewTextHandler(stderr, nil))

	defaultRepo := getenv("WATCH_REPO")
	if defaultRepo == "" {
		defaultRepo = "cli/cli"
	}
	flags := flag.NewFlagSet("bot", flag.ContinueOnError)
	flags.SetOutput(stderr)
	statePath := flags.String("state", "data/state.json", "通知済みの記録を保存するファイル")
	repo := flags.String("repo", defaultRepo, "リリースを監視する GitHub リポジトリ (owner/name)。環境変数 WATCH_REPO でも指定できる")
	dryRun := flags.Bool("dry-run", false, "通知も記録もせず、送る内容を標準出力に出す")
	maxNotify := flags.Int("max-notify", 5, "1 回の実行で送る通知の上限 (超えた分は次回に送る)")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		fmt.Fprintf(stderr, "unexpected argument: %s\n", flags.Arg(0)) //nolint:errcheck // 標準エラーへの出力
		return 2
	}

	// 設定の不備は、外部と通信する前に見つけて止める
	webhookURL := getenv("DISCORD_WEBHOOK_URL")
	if err := source.ValidateRepo(*repo); err != nil {
		logger.Error("invalid configuration", "error", err)
		return 2
	}
	if !*dryRun {
		if webhookURL == "" {
			logger.Error("DISCORD_WEBHOOK_URL is not set (use -dry-run to run without sending)")
			return 2
		}
		if err := notify.ValidateWebhookURL(webhookURL); err != nil {
			logger.Error("invalid configuration", "error", err)
			return 2
		}
	}

	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()

	client := httpx.New(userAgent)
	if httpClient != nil {
		client.HTTP = httpClient
	}

	seen, err := state.Load(*statePath)
	if err != nil {
		logger.Error("failed to load state", "error", err)
		return 1
	}

	src := &source.GitHubReleases{
		Client:  client,
		Repo:    *repo,
		Token:   getenv("GITHUB_TOKEN"),
		BaseURL: getenv("GITHUB_API_URL"), // GitHub Actions が設定する。空なら api.github.com
	}
	notifier := &notify.Discord{Client: client, WebhookURL: webhookURL}

	result, runErr := bot.Run(ctx, src, notifier, seen, bot.Options{
		DryRun:    *dryRun,
		MaxNotify: *maxNotify,
		Out:       stdout,
	})

	// 途中で失敗しても、送れた分の記録は保存する (保存しないと次回に二重で通知する)
	if !*dryRun && (seen.Dirty() || (seen.Fresh() && runErr == nil)) {
		if err := seen.Save(*statePath, time.Now()); err != nil {
			logger.Error("failed to save state", "error", err)
			return 1
		}
	}

	logger.Info("done",
		"repo", *repo,
		"fetched", result.Fetched,
		"new", result.New,
		"notified", result.Notified,
		"deferred", result.Deferred,
		"first_run", result.FirstRun,
		"dry_run", *dryRun,
	)
	if runErr != nil {
		if errors.Is(runErr, context.DeadlineExceeded) {
			logger.Error("run timed out", "timeout", runTimeout.String())
		}
		logger.Error("run failed", "error", runErr)
		return 1
	}
	return 0
}
