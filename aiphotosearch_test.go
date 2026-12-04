package main

import (
	"strings"
	"testing"
)

func TestCheckPhotoSearchRequest(t *testing.T) {
	img := []byte{0xFF, 0xD8, 0xFF} // 中身は使わない(あるかどうかだけ見る)
	tests := []struct {
		name string
		req  photoSearchRequest
		want string
	}{
		{"似ている服", photoSearchRequest{Image: img, Mode: "similar"}, ""},
		{"合う服と頼みごと", photoSearchRequest{Image: img, Mode: "match", Note: " 黒で "}, ""},
		{"写真がない", photoSearchRequest{Mode: "similar"}, "写真を読み取れませんでした"},
		{"探し方がない", photoSearchRequest{Image: img, Mode: "all"}, "「似ている服」か「合う服」を選んでください"},
		{"頼みごとが長すぎる", photoSearchRequest{Image: img, Mode: "similar", Note: strings.Repeat("あ", 101)}, "一緒に頼むことは100文字以内で入力してください"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := tt.req
			if got := checkPhotoSearchRequest(&req); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}

	// 頼みごとの前後の空白は取る
	req := photoSearchRequest{Image: img, Mode: "match", Note: " 黒で "}
	checkPhotoSearchRequest(&req)
	if req.Note != "黒で" {
		t.Errorf("note = %q", req.Note)
	}
}
