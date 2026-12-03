package main

import "testing"

func TestPriceDropBody(t *testing.T) {
	got := priceDropBody("ニット", 6000, 4500)
	want := "いいねした「ニット」が ¥6,000 → ¥4,500 に値下げされました"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
