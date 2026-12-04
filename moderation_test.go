package main

import (
	"strings"
	"testing"
)

func TestCheckModeration(t *testing.T) {
	tests := []struct {
		in   moderationResult
		want bool
	}{
		{moderationResult{"ok", "念のため"}, true}, // ok の理由は消す
		{moderationResult{"ng", "電話番号が書かれています。消してください"}, true},
		{moderationResult{"review", "ロゴを確認します"}, true},
		{moderationResult{"ng", " "}, false}, // ng なのに理由がない
		{moderationResult{"review", strings.Repeat("あ", 101)}, false},
		{moderationResult{"maybe", "理由"}, false},
	}
	for _, tt := range tests {
		m := tt.in
		if got := checkModeration(&m); got != tt.want {
			t.Errorf("checkModeration(%+v) = %v, want %v", tt.in, got, tt.want)
		}
		if m.Verdict == "ok" && m.Reason != "" {
			t.Errorf("ok の理由が残っている: %q", m.Reason)
		}
	}
}

func TestStatusAfterEdit(t *testing.T) {
	ok := moderationResult{Verdict: "ok"}
	review := moderationResult{"review", "ロゴを確認します"}
	tests := []struct {
		before string
		m      moderationResult
		want   string
	}{
		{"on_sale", ok, "on_sale"},
		{"hidden", ok, "hidden"},
		{"on_sale", review, "pending"},
		{"rejected", ok, "pending"}, // 却下された服は、直しても管理者がもう一度見る
		{"pending", ok, "pending"},
	}
	for _, tt := range tests {
		if got, _ := statusAfterEdit(tt.before, tt.m); got != tt.want {
			t.Errorf("statusAfterEdit(%q, %s) = %q, want %q", tt.before, tt.m.Verdict, got, tt.want)
		}
	}
	if statusAfterModeration(review) != "pending" || statusAfterModeration(ok) != "on_sale" {
		t.Error("statusAfterModeration が正しくない")
	}
}
