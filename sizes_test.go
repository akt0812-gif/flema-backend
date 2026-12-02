package main

import (
	"reflect"
	"testing"
)

func TestSellerMeasures(t *testing.T) {
	tops := Item{Category: "tops", LengthCm: intPtr(68), WidthCm: intPtr(52), SleeveCm: intPtr(60)}
	wantTops := []Measure{
		{Label: "着丈", Cm: 68},
		{Label: "身幅", Cm: 52},
		{Label: "袖丈", Cm: 60}, // 肩幅は入力がないので出さない
	}
	if got := sellerMeasures(tops); !reflect.DeepEqual(got, wantTops) {
		t.Errorf("tops: got %+v, want %+v", got, wantTops)
	}

	bottoms := Item{Category: "bottoms", WaistMinCm: intPtr(74), WaistMaxCm: intPtr(80), HipCm: intPtr(97), InseamCm: intPtr(70),
		LengthCm: intPtr(68)} // トップスの実寸は使わない
	wantBottoms := []Measure{
		{Label: "ウエスト周り", Cm: 74, MaxCm: 80},
		{Label: "ヒップ周り", Cm: 97},
		{Label: "股下", Cm: 70},
	}
	if got := sellerMeasures(bottoms); !reflect.DeepEqual(got, wantBottoms) {
		t.Errorf("bottoms: got %+v, want %+v", got, wantBottoms)
	}

	if got := sellerMeasures(Item{Category: "tops"}); len(got) != 0 {
		t.Errorf("実寸なし: got %+v, want 空", got)
	}
}

func TestFormatMeasures(t *testing.T) {
	ms := []Measure{{Label: "ウエスト周り", Cm: 74, MaxCm: 80}, {Label: "股下", Cm: 70}}
	want := "ウエスト周り 74〜80cm / 股下 70cm"
	if got := formatMeasures(ms); got != want {
		t.Errorf("formatMeasures() = %q, want %q", got, want)
	}
}

func TestValidMeasures(t *testing.T) {
	ok := Measure{Label: "着丈", Cm: 68}
	tests := []struct {
		name string
		ms   []Measure
		want bool
	}{
		{"ふつう", []Measure{ok}, true},
		{"幅あり", []Measure{{Label: "ウエスト周り", Cm: 70, MaxCm: 80}}, true},
		{"空", nil, false},
		{"9項目は多すぎる", []Measure{ok, ok, ok, ok, ok, ok, ok, ok, ok}, false},
		{"名前が空", []Measure{{Label: "", Cm: 68}}, false},
		{"名前が長すぎる", []Measure{{Label: "とてもとても長い項目の名前", Cm: 68}}, false},
		{"0cm", []Measure{{Label: "着丈", Cm: 0}}, false},
		{"301cm", []Measure{{Label: "着丈", Cm: 301}}, false},
		{"幅が逆", []Measure{{Label: "ウエスト周り", Cm: 80, MaxCm: 70}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validMeasures(tt.ms); got != tt.want {
				t.Errorf("validMeasures() = %v, want %v", got, tt.want)
			}
		})
	}
}
