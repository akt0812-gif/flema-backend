package main

import (
	"strings"
	"testing"
)

func TestTradeStatus(t *testing.T) {
	tests := []struct {
		shipped, received bool
		reviews           int
		want              string
	}{
		{false, false, 0, "purchased"},
		{true, false, 0, "shipped"},
		{true, true, 0, "received"},
		{true, true, 1, "received"}, // 片方だけ評価
		{true, true, 2, "completed"},
	}
	for _, tt := range tests {
		if got := tradeStatus(tt.shipped, tt.received, tt.reviews); got != tt.want {
			t.Errorf("tradeStatus(%v, %v, %d) = %q, want %q", tt.shipped, tt.received, tt.reviews, got, tt.want)
		}
	}
}

func TestCheckReview(t *testing.T) {
	if c, msg := checkReview("good", "  ありがとうございました "); msg != "" || c != "ありがとうございました" {
		t.Errorf("got (%q, %q)", c, msg)
	}
	if _, msg := checkReview("bad", ""); msg != "" {
		t.Errorf("ひとことは空でもよい: %q", msg)
	}
	if _, msg := checkReview("normal", ""); msg != "「良かった」か「残念だった」を選んでください" {
		t.Errorf("msg = %q", msg)
	}
	if _, msg := checkReview("good", strings.Repeat("あ", 201)); msg != "ひとことは200文字以内で入力してください" {
		t.Errorf("msg = %q", msg)
	}
}

func TestRoleOf(t *testing.T) {
	tr := tradeRow{BuyerID: "b", SellerID: "s"}
	if tr.roleOf("b") != "buyer" || tr.roleOf("s") != "seller" || tr.roleOf("x") != "" {
		t.Error("roleOf が正しくない")
	}
}
