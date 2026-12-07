package main

import "strings"

// 服の分類(ZOZOTOWN を参考にした「大分類 > 小分類」)と色の一覧。
// 試着・サイズの AI は「上に着る服(tops)/下にはく服(bottoms)」で動くので、
// category は小分類から決める(出品の画面からは送らせない)。

type subcategoryDef struct {
	ID    string // DB に入れる値
	Label string // 画面に出す名前
	Group string // 大分類(tops / outer / onepiece / pants / skirt)
}

type groupDef struct {
	ID       string
	Label    string
	Category string // 試着・サイズで使う tops / bottoms
}

var groups = []groupDef{
	{"tops", "トップス", "tops"},
	{"outer", "アウター", "tops"},
	{"onepiece", "ワンピース", "tops"}, // 試着・サイズでは「上に着る服」として扱う(着丈・身幅などで測れるため)
	{"pants", "パンツ", "bottoms"},
	{"skirt", "スカート", "bottoms"},
}

var subcategories = []subcategoryDef{
	{"tshirt", "Tシャツ・カットソー", "tops"},
	{"shirt", "シャツ・ブラウス", "tops"},
	{"polo", "ポロシャツ", "tops"},
	{"knit", "ニット・セーター", "tops"},
	{"cardigan", "カーディガン", "tops"},
	{"hoodie", "パーカー", "tops"},
	{"sweat", "スウェット", "tops"},
	{"vest", "ベスト", "tops"},
	{"tops_other", "その他トップス", "tops"},
	{"tailored", "テーラードジャケット", "outer"},
	{"blouson", "ブルゾン", "outer"},
	{"denim_jacket", "デニムジャケット", "outer"},
	{"coat", "コート", "outer"},
	{"down", "ダウンジャケット", "outer"},
	{"onepiece_shirt", "シャツワンピース", "onepiece"},
	{"onepiece_knit", "ニットワンピース", "onepiece"},
	{"onepiece_dress", "ワンピース・ドレス", "onepiece"},
	{"allinone", "サロペット・オールインワン", "onepiece"},
	{"slacks", "スラックス", "pants"},
	{"denim", "デニムパンツ", "pants"},
	{"chino", "チノパンツ", "pants"},
	{"cargo", "カーゴパンツ", "pants"},
	{"sweatpants", "スウェットパンツ", "pants"},
	{"shorts", "ショートパンツ", "pants"},
	{"pants_other", "その他パンツ", "pants"},
	{"skirt", "スカート", "skirt"},
}

type colorDef struct {
	ID    string
	Label string
}

var colors = []colorDef{
	{"white", "ホワイト"},
	{"black", "ブラック"},
	{"gray", "グレー"},
	{"beige", "ベージュ"},
	{"brown", "ブラウン"},
	{"khaki", "カーキ"},
	{"green", "グリーン"},
	{"navy", "ネイビー"},
	{"blue", "ブルー"},
	{"purple", "パープル"},
	{"yellow", "イエロー"},
	{"pink", "ピンク"},
	{"red", "レッド"},
	{"orange", "オレンジ"},
	{"multi", "マルチ・柄"},
}

// メンズ・レディース・男女兼用(男女兼用は、メンズでもレディースでも出る)
var genders = []struct{ ID, Label string }{
	{"mens", "メンズ"},
	{"womens", "レディース"},
	{"unisex", "男女兼用"},
}

// 商品の状態(メルカリと同じ6段階。上ほど状態が良い)
var conditions = []struct{ ID, Label string }{
	{"new", "新品・未使用"},
	{"like_new", "未使用に近い"},
	{"good", "目立った傷や汚れなし"},
	{"fair", "やや傷や汚れあり"},
	{"poor", "傷や汚れあり"},
	{"bad", "全体的に状態が悪い"},
}

var (
	conditionLabels = map[string]string{}
	genderLabels    = map[string]string{}
	subcategoryByID = map[string]subcategoryDef{}
	groupByID       = map[string]groupDef{}
	colorLabels     = map[string]string{}
)

func init() {
	for _, s := range subcategories {
		subcategoryByID[s.ID] = s
	}
	for _, g := range groups {
		groupByID[g.ID] = g
	}
	for _, c := range colors {
		colorLabels[c.ID] = c.Label
	}
	for _, g := range genders {
		genderLabels[g.ID] = g.Label
	}
	for _, c := range conditions {
		conditionLabels[c.ID] = c.Label
	}
}

// 小分類から tops / bottoms を決める(ない小分類なら "")
func categoryOfSubcategory(sub string) string {
	s, ok := subcategoryByID[sub]
	if !ok {
		return ""
	}
	return groupByID[s.Group].Category
}

// 大分類に入る小分類の一覧
func subcategoriesOfGroup(group string) []string {
	var ids []string
	for _, s := range subcategories {
		if s.Group == group {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

// 「アウター > コート」のような表示用の名前(古い商品で小分類がなければ tops/bottoms の名前)
func subcategoryLabel(it Item) string {
	if s, ok := subcategoryByID[it.Subcategory]; ok {
		return groupByID[s.Group].Label + " > " + s.Label
	}
	return categoryLabels[it.Category]
}

// AI に選ばせるときの一覧(「knit(トップス > ニット・セーター)」を並べた文字)
func subcategoryChoices() string {
	var lines []string
	for _, s := range subcategories {
		lines = append(lines, s.ID+"("+groupByID[s.Group].Label+" > "+s.Label+")")
	}
	return strings.Join(lines, ", ")
}

func colorChoices() string {
	var lines []string
	for _, c := range colors {
		lines = append(lines, c.ID+"("+c.Label+")")
	}
	return strings.Join(lines, ", ")
}
