package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestPickStylistOutfits(t *testing.T) {
	cands := []Item{
		{ID: "knit", Subcategory: "knit", Price: 3000},            // 候補1 トップス
		{ID: "slacks", Subcategory: "slacks", Price: 4000},        // 候補2 パンツ
		{ID: "coat", Subcategory: "coat", Price: 8000},            // 候補3 アウター
		{ID: "skirt", Subcategory: "skirt", Price: 2500},          // 候補4 スカート
		{ID: "dress", Subcategory: "onepiece_dress", Price: 5000}, // 候補5 ワンピース
		{ID: "shirt", Subcategory: "shirt", Price: 2000},          // 候補6 トップス
	}
	ok := func(title string, nums ...int) rawOutfit {
		return rawOutfit{Title: title, Numbers: nums, Reason: "希望に合います"}
	}

	tests := []struct {
		name    string
		raw     []rawOutfit
		budget  int
		wantIDs [][]string
	}{
		{"ふつうの2つ", []rawOutfit{ok("A", 1, 2, 3), ok("B", 6, 4)}, 0, [][]string{{"knit", "slacks", "coat"}, {"shirt", "skirt"}}},
		{"ワンピースはボトムスなしでよい", []rawOutfit{ok("A", 5, 3)}, 0, [][]string{{"dress", "coat"}}},
		{"ボトムスがないのは捨てる", []rawOutfit{ok("A", 1, 3), ok("B", 6, 2)}, 0, [][]string{{"shirt", "slacks"}}},
		{"上に着る服がないのは捨てる", []rawOutfit{ok("A", 3, 2), ok("B", 1, 2)}, 0, [][]string{{"knit", "slacks"}}},
		{"ボトムス2着は捨てる", []rawOutfit{ok("A", 1, 2, 4)}, 0, [][]string{}},
		{"1着だけ・4着以上は捨てる", []rawOutfit{ok("A", 5), ok("B", 1, 2, 3, 6), ok("C", 6, 2)}, 0, [][]string{{"shirt", "slacks"}}},
		{"予算オーバーは捨てる", []rawOutfit{ok("A", 1, 2, 3), ok("B", 6, 4)}, 10000, [][]string{{"shirt", "skirt"}}},
		{"ない番号・重複は捨てる", []rawOutfit{ok("A", 0, 2), ok("B", 1, 7), ok("C", 1, 1), ok("D", 1, 2)}, 0, [][]string{{"knit", "slacks"}}},
		{"同じ組み合わせは1つだけ", []rawOutfit{ok("A", 1, 2), ok("B", 2, 1)}, 0, [][]string{{"knit", "slacks"}}},
		{"名前・理由が長すぎるのは捨てる", []rawOutfit{
			{Title: strings.Repeat("あ", 21), Numbers: []int{1, 2}, Reason: "理由"},
			{Title: "A", Numbers: []int{1, 2}, Reason: strings.Repeat("あ", 151)},
		}, 0, [][]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := pickStylistOutfits(tt.raw, cands, tt.budget)
			gotIDs := [][]string{}
			for _, o := range got {
				ids := []string{}
				total := 0
				for _, it := range o.Items {
					ids = append(ids, it.ID)
					total += it.Price
				}
				if o.Total != total {
					t.Errorf("Total = %d, want %d", o.Total, total)
				}
				gotIDs = append(gotIDs, ids)
			}
			if !reflect.DeepEqual(gotIDs, tt.wantIDs) {
				t.Errorf("got %v, want %v", gotIDs, tt.wantIDs)
			}
		})
	}
}

func TestCheckStylistRequest(t *testing.T) {
	tests := []struct {
		name string
		req  stylistRequest
		want string
	}{
		{"OK", stylistRequest{Request: "大学に着ていくきれいめな服", Budget: 10000, Gender: "mens"}, ""},
		{"予算なし・どちらでも", stylistRequest{Request: "デート服"}, ""},
		{"希望が空", stylistRequest{Request: "  "}, "どんな服がほしいかを1〜200文字で入力してください"},
		{"希望が長すぎる", stylistRequest{Request: strings.Repeat("あ", 201)}, "どんな服がほしいかを1〜200文字で入力してください"},
		{"予算がマイナス", stylistRequest{Request: "服", Budget: -1}, "予算の指定が正しくありません"},
		{"予算が大きすぎる", stylistRequest{Request: "服", Budget: maxStylistBudget + 1}, "予算の指定が正しくありません"},
		{"性別が変", stylistRequest{Request: "服", Gender: "unisex"}, "メンズ・レディースの指定が正しくありません"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.req
			if got := checkStylistRequest(&req); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
