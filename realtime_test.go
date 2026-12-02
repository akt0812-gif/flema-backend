package main

import (
	"reflect"
	"testing"
)

func TestHubSendTo(t *testing.T) {
	h := &realtimeHub{clients: map[string]map[*wsClient]bool{}}
	a1 := &wsClient{uid: "a", send: make(chan []byte, 1)} // a さんのタブ1
	a2 := &wsClient{uid: "a", send: make(chan []byte, 1)} // a さんのタブ2
	b := &wsClient{uid: "b", send: make(chan []byte, 1)}
	h.add(a1)
	h.add(a2)
	h.add(b)

	// a さんに送ると、a さんの全部のタブに届き、b さんには届かない
	h.sendTo("a", map[string]string{"type": "message"})
	for i, c := range []*wsClient{a1, a2} {
		select {
		case got := <-c.send:
			if string(got) != `{"type":"message"}` {
				t.Errorf("tab%d got %s", i+1, got)
			}
		default:
			t.Errorf("tab%d: 届いていない", i+1)
		}
	}
	select {
	case got := <-b.send:
		t.Errorf("b に届いてしまった: %s", got)
	default:
	}

	// 詰まっているつながりがあっても、止まらない(送れない分は捨てる)
	h.sendTo("b", "1")
	h.sendTo("b", "2")

	// 全部のタブを閉じたら、一覧から消える
	h.remove(a1)
	h.remove(a2)
	if _, ok := h.clients["a"]; ok {
		t.Error("a が一覧に残っている")
	}
	// つながっていない人に送っても、何も起きない
	h.sendTo("nobody", "x")
}

func TestWsOriginPatterns(t *testing.T) {
	t.Setenv("ALLOWED_ORIGIN", "https://flema-frontend.vercel.app")
	if got := wsOriginPatterns(); !reflect.DeepEqual(got, []string{"flema-frontend.vercel.app"}) {
		t.Errorf("本番: got %v", got)
	}
	t.Setenv("ALLOWED_ORIGIN", "")
	if got := wsOriginPatterns(); !reflect.DeepEqual(got, []string{"localhost:5173"}) {
		t.Errorf("パソコン: got %v", got)
	}
}
