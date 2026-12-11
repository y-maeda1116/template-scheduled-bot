package bot

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/y-maeda1116/template-scheduled-bot/internal/source"
)

type fakeSource struct {
	items []source.Item
	err   error
}

func (f *fakeSource) Fetch(context.Context) ([]source.Item, error) { return f.items, f.err }

type fakeNotifier struct {
	sent   []string
	failAt int // この回数目の送信で失敗する (0 なら失敗しない)
}

func (f *fakeNotifier) Notify(_ context.Context, message string) error {
	if f.failAt > 0 && len(f.sent)+1 == f.failAt {
		return errors.New("discord down")
	}
	f.sent = append(f.sent, message)
	return nil
}

type fakeSeen struct {
	fresh bool
	ids   []string
}

func (f *fakeSeen) Fresh() bool        { return f.fresh }
func (f *fakeSeen) Has(id string) bool { return slices.Contains(f.ids, id) }
func (f *fakeSeen) Add(id string)      { f.ids = append(f.ids, id) }

// 新しい順 (API が返す順)
func items(ids ...string) []source.Item {
	out := make([]source.Item, 0, len(ids))
	for _, id := range ids {
		out = append(out, source.Item{ID: id, Title: "v" + id, URL: "https://example.test/" + id})
	}
	return out
}

func TestRunNotifiesNewItemsOldestFirst(t *testing.T) {
	notifier := &fakeNotifier{}
	seen := &fakeSeen{ids: []string{"1"}}

	result, err := Run(t.Context(), &fakeSource{items: items("3", "2", "1")}, notifier, seen, Options{MaxNotify: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Fetched: 3, New: 2, Notified: 2}) {
		t.Errorf("result = %+v", result)
	}
	want := []string{"新着: v2\nhttps://example.test/2", "新着: v3\nhttps://example.test/3"}
	if !slices.Equal(notifier.sent, want) {
		t.Errorf("sent = %q", notifier.sent)
	}
	if !slices.Equal(seen.ids, []string{"1", "2", "3"}) {
		t.Errorf("seen = %v", seen.ids)
	}
}

func TestRunNotifiesDuplicateIDOnce(t *testing.T) {
	notifier := &fakeNotifier{}
	seen := &fakeSeen{ids: []string{"1"}}

	result, err := Run(t.Context(), &fakeSource{items: items("7", "7", "1")}, notifier, seen, Options{MaxNotify: 10})
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Fetched: 3, New: 1, Notified: 1}) {
		t.Errorf("result = %+v", result)
	}
	if len(notifier.sent) != 1 {
		t.Errorf("sent = %q", notifier.sent)
	}
	if !slices.Equal(seen.ids, []string{"1", "7"}) {
		t.Errorf("seen = %v", seen.ids)
	}
}

func TestRunFirstRunRecordsWithoutNotifying(t *testing.T) {
	notifier := &fakeNotifier{}
	seen := &fakeSeen{fresh: true}

	result, err := Run(t.Context(), &fakeSource{items: items("2", "1")}, notifier, seen, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !result.FirstRun || result.Notified != 0 || len(notifier.sent) != 0 {
		t.Errorf("result = %+v, sent = %v", result, notifier.sent)
	}
	if !slices.Equal(seen.ids, []string{"1", "2"}) {
		t.Errorf("seen = %v", seen.ids)
	}
}

func TestRunNothingNew(t *testing.T) {
	notifier := &fakeNotifier{}
	seen := &fakeSeen{ids: []string{"1", "2"}}
	result, err := Run(t.Context(), &fakeSource{items: items("2", "1")}, notifier, seen, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Fetched: 2}) || len(notifier.sent) != 0 {
		t.Errorf("result = %+v", result)
	}
}

func TestRunTreatsZeroItemsAsFailure(t *testing.T) {
	seen := &fakeSeen{ids: []string{"1"}}
	_, err := Run(t.Context(), &fakeSource{}, &fakeNotifier{}, seen, Options{})
	if !errors.Is(err, ErrNoItems) {
		t.Fatalf("err = %v", err)
	}
	// 初回でも同じ (空の状態を「初期化済み」として保存しない)
	fresh := &fakeSeen{fresh: true}
	if _, err := Run(t.Context(), &fakeSource{}, &fakeNotifier{}, fresh, Options{}); !errors.Is(err, ErrNoItems) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReturnsFetchError(t *testing.T) {
	fetchErr := errors.New("HTTP 403")
	if _, err := Run(t.Context(), &fakeSource{err: fetchErr}, &fakeNotifier{}, &fakeSeen{}, Options{}); !errors.Is(err, fetchErr) {
		t.Fatalf("err = %v", err)
	}
}

func TestRunKeepsProgressWhenNotifyFails(t *testing.T) {
	notifier := &fakeNotifier{failAt: 2}
	seen := &fakeSeen{ids: []string{"0"}}

	result, err := Run(t.Context(), &fakeSource{items: items("3", "2", "1", "0")}, notifier, seen, Options{})
	if err == nil {
		t.Fatal("want error")
	}
	if result.Notified != 1 {
		t.Errorf("result = %+v", result)
	}
	// 送れた 1 だけが記録され、失敗した 2 と未送信の 3 は次回に送られる
	if !slices.Equal(seen.ids, []string{"0", "1"}) {
		t.Errorf("seen = %v", seen.ids)
	}
}

func TestRunDefersBeyondMaxNotify(t *testing.T) {
	notifier := &fakeNotifier{}
	seen := &fakeSeen{ids: []string{"0"}}

	result, err := Run(t.Context(), &fakeSource{items: items("3", "2", "1", "0")}, notifier, seen, Options{MaxNotify: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result != (Result{Fetched: 4, New: 3, Notified: 2, Deferred: 1}) {
		t.Errorf("result = %+v", result)
	}
	if !slices.Equal(seen.ids, []string{"0", "1", "2"}) {
		t.Errorf("seen = %v", seen.ids)
	}
}

func TestRunDryRunDoesNotNotifyOrRecord(t *testing.T) {
	var out bytes.Buffer
	notifier := &fakeNotifier{}
	seen := &fakeSeen{ids: []string{"1"}}

	result, err := Run(t.Context(), &fakeSource{items: items("2", "1")}, notifier, seen, Options{DryRun: true, Out: &out})
	if err != nil {
		t.Fatal(err)
	}
	if result.New != 1 || result.Notified != 0 || len(notifier.sent) != 0 || len(seen.ids) != 1 {
		t.Errorf("result = %+v, sent = %v, seen = %v", result, notifier.sent, seen.ids)
	}
	if !strings.Contains(out.String(), "[dry-run] 新着: v2") {
		t.Errorf("out = %q", out.String())
	}

	// 初回の dry-run も記録しない
	fresh := &fakeSeen{fresh: true}
	if _, err := Run(t.Context(), &fakeSource{items: items("1")}, notifier, fresh, Options{DryRun: true, Out: &out}); err != nil {
		t.Fatal(err)
	}
	if len(fresh.ids) != 0 {
		t.Errorf("seen = %v", fresh.ids)
	}
}
