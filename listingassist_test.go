package main

import (
	"strings"
	"testing"
)

func TestCheckListingDraft(t *testing.T) {
	good := func() ListingDraft {
		return ListingDraft{
			IsClothing:   true,
			Title:        " 白いクルーネックニット ",
			Description:  "やわらかい印象のニットです。",
			Subcategory:  "knit",
			Color:        "white",
			Gender:       "womens",
			Brand:        "",
			MarketAdvice: MarketAdvice{3000, 4000, "似た服の値段から考えられます"},
		}
	}
	tests := []struct {
		name   string
		change func(d *ListingDraft)
		want   bool
	}{
		{"ふつう", func(d *ListingDraft) {}, true},
		{"ブランドあり", func(d *ListingDraft) { d.Brand = "CLEL" }, true},
		{"商品名が空", func(d *ListingDraft) { d.Title = "  " }, false},
		{"商品名が長すぎる", func(d *ListingDraft) { d.Title = strings.Repeat("あ", 41) }, false},
		{"説明が長すぎる", func(d *ListingDraft) { d.Description = strings.Repeat("あ", 501) }, false},
		{"分類がない", func(d *ListingDraft) { d.Subcategory = "shoes" }, false},
		{"色がない", func(d *ListingDraft) { d.Color = "gold" }, false},
		{"メンズ・レディースがない", func(d *ListingDraft) { d.Gender = "" }, false},
		{"ブランドが長すぎる", func(d *ListingDraft) { d.Brand = strings.Repeat("a", 51) }, false},
		{"値段の幅が逆", func(d *ListingDraft) { d.MarketLow, d.MarketHigh = 5000, 4000 }, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := good()
			tt.change(&d)
			if got := checkListingDraft(&d); got != tt.want {
				t.Errorf("checkListingDraft() = %v, want %v", got, tt.want)
			}
		})
	}

	// 前後の空白が取れる
	d := good()
	checkListingDraft(&d)
	if d.Title != "白いクルーネックニット" {
		t.Errorf("title = %q", d.Title)
	}
}
func TestRemoveConditionLines(t *testing.T) {
	in := "やわらかい印象のニットです。\n白いパンツに合わせやすいです。\n【状態】着用回数や汚れの有無を書いてください"
	want := "やわらかい印象のニットです。\n白いパンツに合わせやすいです。"
	if got := removeConditionLines(in); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	d := ListingDraft{Description: in}
	checkListingDraft(&d)
	if d.Description != want {
		t.Errorf("checkListingDraft: got %q", d.Description)
	}
}
