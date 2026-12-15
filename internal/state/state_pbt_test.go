package state

// 別途の検証で確かめた性質のうち、記録の保存 (Add) の部分をモデルと突き合わせる。

import (
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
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

// modelAdd は記録に無ければ末尾に足し、上限を超えたら古いものから忘れる。
func modelAdd(seen []string, id string) []string {
	if slices.Contains(seen, id) {
		return seen
	}
	out := append(slices.Clone(seen), id)
	if len(out) > maxSeen {
		out = out[len(out)-maxSeen:]
	}
	return out
}

func TestPBTAddMatchesModel(t *testing.T) {
	check(t, 100, func(t *testing.T, r *rand.Rand) {
		// 上限の手前・ちょうど・超えた直後を通るよう、連続した ID を先に入れる
		prefixes := []int{0, 3, maxSeen - 1, maxSeen, maxSeen + 1}
		spans := []int{3, maxSeen, maxSeen + 1, maxSeen + 200}
		prefix := prefixes[r.IntN(len(prefixes))]
		span := spans[r.IntN(len(spans))]
		var ids []string
		for i := range prefix {
			ids = append(ids, strconv.Itoa(i))
		}
		for range intRange(r, 0, 50) {
			ids = append(ids, strconv.Itoa(intRange(r, 0, span)))
		}

		s := &State{Version: currentVersion}
		var want []string
		for _, id := range ids {
			s.Add(id)
			want = modelAdd(want, id)
			if len(s.Seen) > maxSeen {
				t.Fatalf("len(Seen)=%d exceeds maxSeen", len(s.Seen))
			}
		}
		if !slices.Equal(s.Seen, want) {
			t.Fatalf("Seen differs from model after %d adds (len %d vs %d)", len(ids), len(s.Seen), len(want))
		}
		// 直近に足した ID は必ず覚えている
		if len(ids) > 0 && !s.Has(ids[len(ids)-1]) {
			t.Fatalf("last added id %q forgotten", ids[len(ids)-1])
		}
	})
}
