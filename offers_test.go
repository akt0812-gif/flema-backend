package main

import (
	"strings"
	"testing"
)

func TestFormatYen(t *testing.T) {
	for in, want := range map[int]string{300: "¥300", 3000: "¥3,000", 12345: "¥12,345", 1234567: "¥1,234,567"} {
		if got := formatYen(in); got != want {
			t.Errorf("formatYen(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestValidateOfferPrice(t *testing.T) {
	tests := []struct {
		itemPrice, price int
		want             string
	}{
		{6000, 5000, ""},
		{6000, 3000, ""}, // ちょうど半分は OK
		{6000, 2999, "値下げのお願いは¥3,000以上にしてください(元の値段の半分まで)"},
		{6000, 6000, "今の値段より安い金額にしてください"},
		{6000, 7000, "今の値段より安い金額にしてください"},
		{3001, 1501, ""}, // 半分は切り上げ
		{3001, 1500, "値下げのお願いは¥1,501以上にしてください(元の値段の半分まで)"},
		{500, 300, ""}, // 半分(250)より、出品できる最低の300円が優先
		{500, 299, "値下げのお願いは¥300以上にしてください(元の値段の半分まで)"},
	}
	for _, tt := range tests {
		if got := validateOfferPrice(tt.itemPrice, tt.price); got != tt.want {
			t.Errorf("validateOfferPrice(%d, %d) = %q, want %q", tt.itemPrice, tt.price, got, tt.want)
		}
	}
}

func TestValidMarket(t *testing.T) {
	tests := []struct {
		name string
		m    MarketAdvice
		want bool
	}{
		{"ふつう", MarketAdvice{4000, 5000, "状態が良いためです"}, true},
		{"同じ値段", MarketAdvice{4000, 4000, "理由"}, true},
		{"下限と上限が逆", MarketAdvice{5000, 4000, "理由"}, false},
		{"安すぎる", MarketAdvice{100, 500, "理由"}, false},
		{"高すぎる", MarketAdvice{4000, 10000000, "理由"}, false},
		{"理由が空", MarketAdvice{4000, 5000, " "}, false},
		{"理由が長すぎる", MarketAdvice{4000, 5000, strings.Repeat("あ", 151)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := validMarket(tt.m); got != tt.want {
				t.Errorf("validMarket() = %v, want %v", got, tt.want)
			}
		})
	}
}
func TestOfferReplyBody(t *testing.T) {
	o := Offer{ItemTitle: "ニット", Price: 4500, Status: "accepted"}
	if got, want := offerReplyBody(o), "値下げのお願いが受け入れられました。「ニット」を ¥4,500 で買えます"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	o.Status = "declined"
	if got, want := offerReplyBody(o), "「ニット」の値下げのお願い(¥4,500)は見送られました"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
