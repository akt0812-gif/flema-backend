package main

import (
	"reflect"
	"testing"
)

func TestParseSearchWords(t *testing.T) {
	tests := []struct {
		q    string
		want searchWords
	}{
		{"黒いトップス", searchWords{Colors: []string{"black"}, Groups: []string{"tops"}}},
		{"黒のニット", searchWords{Words: []string{"ニット"}, Colors: []string{"black"}}},
		{"ネイビー アウター", searchWords{Colors: []string{"navy"}, Groups: []string{"outer"}}},
		{"白　ボトムス", searchWords{Colors: []string{"white"}, Groups: []string{"pants", "skirt"}}}, // 全角スペース
		{"赤色のワンピース", searchWords{Colors: []string{"red"}, Groups: []string{"onepiece"}}},
		{"ワイド デニム", searchWords{Words: []string{"ワイド", "デニム"}}}, // 色も分類もなければ、そのまま
		{"MOUSSY", searchWords{Words: []string{"MOUSSY"}}},
		{"黒 ブラック", searchWords{Colors: []string{"black"}}}, // 同じ色は1つに
		{"グレーのデニムパンツ", searchWords{Words: []string{"デニム"}, Colors: []string{"gray"}, Groups: []string{"pants"}}},
	}
	for _, tt := range tests {
		t.Run(tt.q, func(t *testing.T) {
			if got := parseSearchWords(tt.q); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

// 読み取った色と分類の ID が、catalog.go にちゃんとあるか(書き間違えると、何も出なくなるため)
func TestSearchWordIDsExist(t *testing.T) {
	for w, id := range colorWords {
		if _, ok := colorLabels[id]; !ok {
			t.Errorf("色の言葉 %q の ID %q が colors にない", w, id)
		}
	}
	for w, ids := range groupWords {
		for _, id := range ids {
			if _, ok := groupByID[id]; !ok {
				t.Errorf("分類の言葉 %q の ID %q が groups にない", w, id)
			}
		}
	}
}
