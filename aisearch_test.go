package main

import (
	"strings"
	"testing"
)

func TestPickSearchResults(t *testing.T) {
	cands := []Item{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "d"}, {ID: "e"}}

	raw := rawSearch{Message: " 白いトップスを選びました ", Picks: []rawPick{
		{2, "白で合わせやすいです"},
		{0, "ない番号"},
		{9, "ない番号"},
		{2, "同じ服"},
		{3, " "},                     // 理由が空
		{4, strings.Repeat("あ", 81)}, // 理由が長すぎる
		{1, "理由"},
		{5, "理由"},
		{3, "理由"},
		{4, "理由"}, // 5着目は使わない
	}}
	got := pickSearchResults(raw, cands)
	var ids []string
	for _, p := range got.Picks {
		ids = append(ids, p.Item.ID)
	}
	if strings.Join(ids, ",") != "b,a,e,c" {
		t.Errorf("picks = %v, want b,a,e,c", ids)
	}
	if got.Message != "白いトップスを選びました" {
		t.Errorf("message = %q", got.Message)
	}

	// 合う服がないとき・ひとことが長すぎるとき
	got = pickSearchResults(rawSearch{Message: strings.Repeat("あ", 121)}, cands)
	if got.Message != "" || len(got.Picks) != 0 || got.Picks == nil {
		t.Errorf("got %+v, want 空のひとこと・空の配列", got)
	}
}

func TestWithImages(t *testing.T) {
	items := make([]Item, maxCandidateImages+5)
	if got := len(withImages(items)); got != maxCandidateImages {
		t.Errorf("got %d, want %d", got, maxCandidateImages)
	}
	if got := len(withImages(items[:3])); got != 3 {
		t.Errorf("got %d, want 3", got)
	}
}
