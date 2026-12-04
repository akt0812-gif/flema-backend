package main

import (
	"strings"
	"testing"
)

func TestCheckReport(t *testing.T) {
	req := reportRequest{Reason: "fake", Comment: "  ロゴが違います "}
	if msg := checkReport(&req); msg != "" || req.Comment != "ロゴが違います" {
		t.Errorf("got (%q, %q)", msg, req.Comment)
	}
	if msg := checkReport(&reportRequest{Reason: "spam"}); msg != "通報の理由を選んでください" {
		t.Errorf("msg = %q", msg)
	}
	if msg := checkReport(&reportRequest{Reason: "other", Comment: strings.Repeat("あ", 201)}); msg != "コメントは200文字以内で入力してください" {
		t.Errorf("msg = %q", msg)
	}
}
