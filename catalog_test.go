package main

import "testing"

// 分類と色の一覧に、同じ値が2回出ていないか・大分類が正しいか
func TestCatalog(t *testing.T) {
	if len(subcategoryByID) != len(subcategories) {
		t.Errorf("小分類の値が重なっている")
	}
	if len(colorLabels) != len(colors) {
		t.Errorf("色の値が重なっている")
	}
	if len(conditionLabels) != len(conditions) {
		t.Errorf("状態の値が重なっている")
	}
	// ワンピースは試着・サイズでは「上に着る服」
	if got := categoryOfSubcategory("onepiece_shirt"); got != "tops" {
		t.Errorf("onepiece_shirt: got %q", got)
	}
	for _, s := range subcategories {
		if _, ok := groupByID[s.Group]; !ok {
			t.Errorf("%s: 大分類 %q がない", s.ID, s.Group)
		}
	}
	for _, g := range groups {
		if len(subcategoriesOfGroup(g.ID)) == 0 {
			t.Errorf("%s: 小分類がない", g.ID)
		}
	}
}

func TestSubcategoryLabel(t *testing.T) {
	if got := subcategoryLabel(Item{Subcategory: "coat", Category: "tops"}); got != "アウター > コート" {
		t.Errorf("got %q", got)
	}
	// 小分類がない古い商品は tops / bottoms の名前
	if got := subcategoryLabel(Item{Category: "bottoms"}); got != "ボトムス" {
		t.Errorf("got %q", got)
	}
}
