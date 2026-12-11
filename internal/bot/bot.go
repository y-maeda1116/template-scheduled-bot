// Package bot は 1 回分の実行 (取得 → 新着の判定 → 通知 → 記録) をまとめる。
package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/y-maeda1116/template-scheduled-bot/internal/source"
)

// ErrNoItems は取得結果が 0 件だったことを表す。
//
// 監視対象の仕様変更やアクセス拒否で「取得は成功したが中身が空」になることがある。
// 0 件を正常として扱うと、気づかないまま通知が止まるので、失敗として扱う。
var ErrNoItems = errors.New("source returned no items (the source may have changed or blocked the request)")

// Source は監視対象。新しい順に項目を返す。
type Source interface {
	Fetch(ctx context.Context) ([]source.Item, error)
}

// Notifier は通知先。
type Notifier interface {
	Notify(ctx context.Context, message string) error
}

// Seen は通知済みの記録 (state.State が満たす)。
type Seen interface {
	Fresh() bool
	Has(id string) bool
	Add(id string)
}

// Options は実行の設定。
type Options struct {
	// DryRun は通知も記録もせず、送る内容を Out に出す。
	DryRun bool
	// MaxNotify は 1 回の実行で送る通知の上限。超えた分は次回に回す
	// (取得元の不具合などで大量の新着が出たときに、通知先を埋めないため)。
	MaxNotify int
	// Out は DryRun の出力先。
	Out io.Writer
}

// Result は実行の結果。
type Result struct {
	Fetched  int
	New      int
	Notified int
	Deferred int  // 上限を超えて次回に回した件数
	FirstRun bool // 初回のため、通知せずに記録だけした
}

// Run は 1 回分の処理を行う。
//
// 記録は通知が成功した項目だけに付ける。通知の途中で失敗したら、そこまでの分は記録済みの
// まま返るので、呼び出し側は失敗時も状態を保存する (保存しないと次回に二重で通知する)。
func Run(ctx context.Context, src Source, notifier Notifier, seen Seen, opts Options) (Result, error) {
	items, err := src.Fetch(ctx)
	if err != nil {
		return Result{}, err
	}
	result := Result{Fetched: len(items)}
	if len(items) == 0 {
		return result, ErrNoItems
	}

	// 初回は「今あるもの」を記録するだけにする。全件を新着として通知しない
	if seen.Fresh() {
		result.FirstRun = true
		if !opts.DryRun {
			for _, item := range slices.Backward(items) {
				seen.Add(item.ID)
			}
		}
		return result, nil
	}

	// 古いものから順に通知する。取得結果に同じ ID が 2 回あっても (ページの境目で
	// 重なる API や、複数の取得元をまとめる Source)、通知は 1 回にする
	var fresh []source.Item
	queued := make(map[string]bool)
	for _, item := range slices.Backward(items) {
		if !seen.Has(item.ID) && !queued[item.ID] {
			queued[item.ID] = true
			fresh = append(fresh, item)
		}
	}
	result.New = len(fresh)

	for i, item := range fresh {
		if opts.MaxNotify > 0 && i >= opts.MaxNotify {
			result.Deferred = len(fresh) - i
			break
		}
		message := Format(item)
		if opts.DryRun {
			if _, err := fmt.Fprintf(opts.Out, "[dry-run] %s\n", message); err != nil {
				return result, fmt.Errorf("write dry-run output: %w", err)
			}
			continue
		}
		if err := notifier.Notify(ctx, message); err != nil {
			return result, fmt.Errorf("notify %q: %w", item.ID, err)
		}
		seen.Add(item.ID)
		result.Notified++
	}
	return result, nil
}

// Format は通知の文面を作る。
func Format(item source.Item) string {
	return fmt.Sprintf("新着: %s\n%s", item.Title, item.URL)
}
