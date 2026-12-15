package state

// 別途の検証で確かめた性質のうち、記録の保存 (Add) の部分をモデルと突き合わせる。

import (
	"slices"
	"strconv"
	"testing"

	"pgregory.net/rapid"
)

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
	rapid.Check(t, func(t *rapid.T) {
		// 上限の手前・ちょうど・超えた直後を通るよう、連続した ID を先に入れる
		prefix := rapid.SampledFrom([]int{0, 3, maxSeen - 1, maxSeen, maxSeen + 1}).Draw(t, "prefix")
		span := rapid.SampledFrom([]int{3, maxSeen, maxSeen + 1, maxSeen + 200}).Draw(t, "span")
		var ids []string
		for i := range prefix {
			ids = append(ids, strconv.Itoa(i))
		}
		ids = append(ids, rapid.SliceOfN(rapid.Map(rapid.IntRange(0, span), strconv.Itoa), 0, 50).Draw(t, "tail")...)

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
