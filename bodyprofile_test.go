package main

import "testing"

func TestCheckBodyProfile(t *testing.T) {
	h := func(n int) *int { return &n }
	tests := []struct {
		name string
		req  bodyProfileRequest
		want string
	}{
		{"全部あり", bodyProfileRequest{h(175), "M", "loose"}, ""},
		{"全部空(未設定に戻す)", bodyProfileRequest{nil, "", ""}, ""},
		{"身長が低すぎる", bodyProfileRequest{h(100), "", ""}, "身長は120〜220cmで入力してください"},
		{"サイズがない", bodyProfileRequest{nil, "XXL", ""}, "いつものサイズを選び直してください"},
		{"着方がない", bodyProfileRequest{nil, "", "oversize"}, "いつもの着方を選び直してください"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.req
			if got := checkBodyProfile(&req); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
