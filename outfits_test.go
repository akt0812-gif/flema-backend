package main

import (
	"strings"
	"testing"
)

func TestPickOutfits(t *testing.T) {
	base := Item{ID: "knit", Category: "tops"}
	cands := []Item{
		{ID: "shirt", Category: "tops"},     // 候補1
		{ID: "slacks", Category: "bottoms"}, // 候補2
		{ID: "jacket", Category: "tops"},    // 候補3
		{ID: "denim", Category: "bottoms"},  // 候補4
	}
	ok := func(title string, nums ...int) rawOutfit {
		return rawOutfit{Title: title, Numbers: nums, Reason: "色の相性が良いです"}
	}

	tests := []struct {
		name    string
		raw     []rawOutfit
		wantIDs [][]string // 残るコーデごとの服の ID
	}{
		{"ふつうの2つ", []rawOutfit{ok("きれいめ", 2, 3), ok("カジュアル", 4)}, [][]string{{"slacks", "jacket"}, {"denim"}}},
		{"ない番号は捨てる", []rawOutfit{ok("A", 0), ok("B", 5), ok("C", 1)}, [][]string{{"shirt"}}},
		{"同じ番号が2回は捨てる", []rawOutfit{ok("A", 1, 1), ok("B", 3)}, [][]string{{"jacket"}}},
		{"ボトムス2着は捨てる", []rawOutfit{ok("A", 2, 4), ok("B", 2)}, [][]string{{"slacks"}}},
		{"3着以上は捨てる", []rawOutfit{ok("A", 1, 2, 3), ok("B", 1)}, [][]string{{"shirt"}}},
		{"服がないのは捨てる", []rawOutfit{ok("A"), ok("B", 1)}, [][]string{{"shirt"}}},
		{"同じ組み合わせは1つだけ", []rawOutfit{ok("A", 2, 3), ok("B", 3, 2)}, [][]string{{"slacks", "jacket"}}},
		{"3つ目以降は使わない", []rawOutfit{ok("A", 1), ok("B", 2), ok("C", 3)}, [][]string{{"shirt"}, {"slacks"}}},
		{"名前が空・長すぎるのは捨てる", []rawOutfit{
			{Title: " ", Numbers: []int{1}, Reason: "理由"},
			{Title: strings.Repeat("あ", 21), Numbers: []int{1}, Reason: "理由"},
			{Title: "OK", Numbers: []int{3}, Reason: "理由"},
		}, [][]string{{"jacket"}}},
		{"理由が長すぎるのは捨てる", []rawOutfit{
			{Title: "A", Numbers: []int{1}, Reason: strings.Repeat("あ", 151)},
		}, [][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pickOutfits(tt.raw, base, cands)
			if len(got) != len(tt.wantIDs) {
				t.Fatalf("len = %d, want %d (%+v)", len(got), len(tt.wantIDs), got)
			}
			for i, s := range got {
				var ids []string
				for _, it := range s.Items {
					ids = append(ids, it.ID)
				}
				if strings.Join(ids, ",") != strings.Join(tt.wantIDs[i], ",") {
					t.Errorf("[%d] items = %v, want %v", i, ids, tt.wantIDs[i])
				}
			}
		})
	}
}

func TestPickOutfitsBaseIsBottoms(t *testing.T) {
	// この服がボトムスなら、候補のボトムスは選べない
	base := Item{ID: "slacks", Category: "bottoms"}
	cands := []Item{{ID: "shirt", Category: "tops"}, {ID: "denim", Category: "bottoms"}}
	raw := []rawOutfit{
		{Title: "A", Numbers: []int{1, 2}, Reason: "理由"},
		{Title: "B", Numbers: []int{1}, Reason: "理由"},
	}
	got := pickOutfits(raw, base, cands)
	if len(got) != 1 || got[0].Items[0].ID != "shirt" {
		t.Errorf("got %+v, want shirt だけのコーデ1つ", got)
	}
}
