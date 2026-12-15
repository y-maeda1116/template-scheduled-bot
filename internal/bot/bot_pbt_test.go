package bot

// 別途の検証で確かめた性質を、実装そのものに対するプロパティベーステストにしたもの。
// モデル (modelAddSeen・modelRun) はテスト内に素朴に書いた参照実装で、Run と突き合わせる。

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/y-maeda1116/template-scheduled-bot/internal/source"
	"github.com/y-maeda1116/template-scheduled-bot/internal/state"
)

// check は乱数の種を変えながら f を n 回実行する (標準ライブラリだけで書いた簡単なプロパティベーステスト)。
// 失敗したら、その種で再実行するコマンドを表示する。PBT_SEED=<数> を付けると、その種だけを実行する。
func check(t *testing.T, n int, f func(t *testing.T, r *rand.Rand)) {
	t.Helper()
	var seeds []uint64
	if s := os.Getenv("PBT_SEED"); s != "" {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			t.Fatalf("PBT_SEED=%q: %v", s, err)
		}
		seeds = []uint64{v}
	} else {
		seed := rand.Uint64() //nolint:gosec // G404: テストの入力を作るための種で、暗号には使わない
		for range n {
			seeds = append(seeds, seed)
			seed++
		}
	}
	for _, seed := range seeds {
		if !t.Run("seed="+strconv.FormatUint(seed, 10), func(t *testing.T) {
			f(t, rand.New(rand.NewPCG(seed, seed))) //nolint:gosec // G404: テストの入力を作るだけで、暗号には使わない
		}) {
			t.Logf("再現: PBT_SEED=%d go test -run '^%s$' ./...", seed, t.Name())
			return
		}
	}
}

// intRange は lo 以上 hi 以下の整数を返す。
func intRange(r *rand.Rand, lo, hi int) int { return lo + r.IntN(hi-lo+1) }

// cappedSeen は上限つきの記録 (state.State の Add と同じ「溢れたら古いものから忘れる」)。
type cappedSeen struct {
	fresh bool
	cap   int
	ids   []string
}

func (c *cappedSeen) Fresh() bool        { return c.fresh }
func (c *cappedSeen) Has(id string) bool { return slices.Contains(c.ids, id) }
func (c *cappedSeen) Add(id string)      { c.ids = modelAddSeen(c.cap, c.ids, id) }

// modelAddSeen は記録に無ければ末尾に足し、上限を超えたら古いものから忘れる。
func modelAddSeen(limit int, seen []string, id string) []string {
	if slices.Contains(seen, id) {
		return seen
	}
	out := append(slices.Clone(seen), id)
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}

// okNotifier は ID ごとに成否が決まる通知先。送った ID を順に覚える。
type okNotifier struct {
	failing map[string]bool
	sent    []string
}

func (n *okNotifier) Notify(_ context.Context, message string) error {
	id := message[strings.LastIndex(message, "/")+1:]
	if n.failing[id] {
		return errors.New("notify failed")
	}
	n.sent = append(n.sent, id)
	return nil
}

type modelOut struct {
	notified []string
	deferred int
	seen     []string
	failed   bool
	newCount int
}

// modelRun は初回でないときの Run のモデル。取得結果 (新しい順) を古い順にして、
// 記録にも既出にも無いものだけを新着にし、上限まで通知する。失敗したらそこで止める。
func modelRun(limit, maxN int, failing map[string]bool, seen, newestFirst []string) modelOut {
	var fresh []string
	for _, id := range slices.Backward(newestFirst) {
		if !slices.Contains(seen, id) && !slices.Contains(fresh, id) {
			fresh = append(fresh, id)
		}
	}
	out := modelOut{seen: seen, newCount: len(fresh)}
	for i, id := range fresh {
		if maxN > 0 && i >= maxN {
			out.deferred = len(fresh) - i
			break
		}
		if failing[id] {
			out.failed = true
			break
		}
		out.notified = append(out.notified, id)
		out.seen = modelAddSeen(limit, out.seen, id)
	}
	return out
}

func toItems(ids []string) []source.Item {
	out := make([]source.Item, 0, len(ids))
	for _, id := range ids {
		out = append(out, source.Item{ID: id, Title: "t" + id, URL: "https://example.test/" + id})
	}
	return out
}

// genIDs は ID の列。小さい文字集合から引いて重複を起こしやすくし、
// 境目の値 (同じ ID が連続する [7,7]、全部同じ、空) を混ぜる。
func genIDs(r *rand.Rand, minLen, maxLen int) []string {
	switch r.IntN(3) {
	case 0:
		alphabet := intRange(r, 1, 12)
		ids := make([]string, intRange(r, minLen, maxLen))
		for i := range ids {
			ids[i] = strconv.Itoa(intRange(r, 1, alphabet))
		}
		return ids
	case 1:
		return []string{"7", "7"}
	default:
		return slices.Repeat([]string{"7"}, intRange(r, max(minLen, 1), max(maxLen, 1)))
	}
}

type scenario struct {
	seen, items []string
	limit, maxN int
	failing     map[string]bool
}

func genScenario(r *rand.Rand) scenario {
	seen := make([]string, intRange(r, 0, 6))
	for i := range seen {
		seen[i] = strconv.Itoa(intRange(r, 1, 12))
	}
	seen = slices.Compact(slices.Sorted(slices.Values(seen)))
	items := genIDs(r, 1, 20) // 0 件は ErrNoItems なので別に試す
	var limit int
	switch r.IntN(3) {
	case 0:
		limit = len(seen) + len(items) // 上限ちょうど
	case 1:
		limit = intRange(r, max(len(seen), 1), 30)
	default:
		limit = 500
	}
	if len(seen) > limit {
		seen = seen[len(seen)-limit:]
	}
	var maxN int
	switch r.IntN(4) {
	case 0:
		maxN = 0 // 上限なし
	case 1:
		maxN = 1
	case 2:
		maxN = len(items) // 新着の数ちょうど付近
	default:
		maxN = intRange(r, 0, 8)
	}
	failing := map[string]bool{}
	if r.IntN(3) == 0 {
		for range intRange(r, 0, 3) {
			failing[strconv.Itoa(intRange(r, 1, 12))] = true
		}
	}
	return scenario{seen: seen, items: items, limit: limit, maxN: maxN, failing: failing}
}

// 初回 (記録が無い) は、通知せずに記録だけする。
func TestPBTFirstRunIsSilent(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		ids := genIDs(r, 1, 20)
		maxN := intRange(r, 0, 5)
		notifier := &okNotifier{failing: map[string]bool{}}
		seen := &cappedSeen{fresh: true, cap: 500}

		res, err := Run(context.Background(), &fakeSource{items: toItems(ids)}, notifier, seen, Options{MaxNotify: maxN})
		if err != nil {
			t.Fatal(err)
		}
		if len(notifier.sent) != 0 || res.Notified != 0 || !res.FirstRun {
			t.Fatalf("first run notified: sent=%v result=%+v", notifier.sent, res)
		}
		for _, id := range ids {
			if !seen.Has(id) {
				t.Fatalf("id %q was not recorded on first run", id)
			}
		}
	})
}

// 通知するのは記録に無い取得済みの項目だけで、同じ項目を 2 回通知しない。
// 件数は MaxNotify まで。失敗しなければ、通知した数 + 次回に回した数 = 新着の数。
func TestPBTRunNotifiesEachNewItemOnce(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		s := genScenario(r)
		notifier := &okNotifier{failing: s.failing}
		seen := &cappedSeen{cap: s.limit, ids: slices.Clone(s.seen)}

		res, err := Run(context.Background(), &fakeSource{items: toItems(s.items)}, notifier, seen, Options{MaxNotify: s.maxN})

		sent := notifier.sent
		if len(slices.Compact(slices.Sorted(slices.Values(sent)))) != len(sent) {
			t.Fatalf("duplicate notification: %v (seen=%v items=%v)", sent, s.seen, s.items)
		}
		for _, id := range sent {
			if slices.Contains(s.seen, id) || !slices.Contains(s.items, id) {
				t.Fatalf("notified %q which is already seen or not fetched", id)
			}
		}
		if s.maxN > 0 && len(sent) > s.maxN {
			t.Fatalf("notified %d > MaxNotify %d", len(sent), s.maxN)
		}
		if res.Notified != len(sent) {
			t.Fatalf("Result.Notified=%d but sent %d", res.Notified, len(sent))
		}
		if err == nil && res.Notified+res.Deferred != res.New {
			t.Fatalf("notified %d + deferred %d != new %d", res.Notified, res.Deferred, res.New)
		}
	})
}

// モデルとの差分テスト: 通知した列・次回に回した数・記録・失敗の有無が一致する。
func TestPBTRunMatchesModel(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		s := genScenario(r)
		notifier := &okNotifier{failing: s.failing}
		seen := &cappedSeen{cap: s.limit, ids: slices.Clone(s.seen)}

		res, err := Run(context.Background(), &fakeSource{items: toItems(s.items)}, notifier, seen, Options{MaxNotify: s.maxN})
		want := modelRun(s.limit, s.maxN, s.failing, s.seen, s.items)

		if (err != nil) != want.failed {
			t.Fatalf("err=%v, model failed=%v", err, want.failed)
		}
		if !slices.Equal(notifier.sent, want.notified) {
			t.Fatalf("notified %v, model %v (seen=%v items=%v maxN=%d)", notifier.sent, want.notified, s.seen, s.items, s.maxN)
		}
		if res.New != want.newCount || res.Deferred != want.deferred {
			t.Fatalf("New/Deferred = %d/%d, model %d/%d", res.New, res.Deferred, want.newCount, want.deferred)
		}
		if !slices.Equal(seen.ids, want.seen) {
			t.Fatalf("seen %v, model %v", seen.ids, want.seen)
		}
	})
}

// 同じ取得結果でもう 1 回実行しても通知しない
// (記録の数 + 取得した数が上限以下で、MaxNotify の制限も失敗も無いとき)。
func TestPBTRerunIsSilent(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		// 実際の状態 (上限 500) を使う。境目に当てるため、記録を上限ちょうど近くまで埋める
		fill := [...]int{0, intRange(r, 0, 6), 500 - 12 - 1}[r.IntN(3)] // 最後は取得の ID 数 (最大 12) を足して上限ちょうど
		var prior []string
		for i := range fill {
			prior = append(prior, "old"+strconv.Itoa(i))
		}
		items := genIDs(r, 1, 12)
		st := &state.State{Version: 1, Seen: prior}

		src := &fakeSource{items: toItems(items)}
		notifier := &okNotifier{failing: map[string]bool{}}
		if _, err := Run(context.Background(), src, notifier, st, Options{}); err != nil {
			t.Fatal(err)
		}
		first := len(notifier.sent)
		res, err := Run(context.Background(), src, notifier, st, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Notified != 0 || len(notifier.sent) != first {
			t.Fatalf("rerun notified again: %v (items=%v)", notifier.sent, items)
		}
	})
}

// 取得結果が 0 件なら失敗として扱い、何も通知しない。
func TestPBTEmptyFetchIsError(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		notifier := &okNotifier{failing: map[string]bool{}}
		seen := &cappedSeen{fresh: r.IntN(2) == 0, cap: 500}
		_, err := Run(context.Background(), &fakeSource{}, notifier, seen, Options{})
		if !errors.Is(err, ErrNoItems) || len(notifier.sent) != 0 {
			t.Fatalf("err=%v sent=%v", err, notifier.sent)
		}
	})
}
