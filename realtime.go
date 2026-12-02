package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ---------- つながっている人の一覧(ハブ) ----------
// Cloud Run の最大インスタンスが1つなので、メモリの中で持てば全員に届く。
// (インスタンスを増やすときは、Pub/Sub などでインスタンスどうしをつなぐ必要がある)

type wsClient struct {
	uid  string
	name string
	send chan []byte // このつながりに送るもの(書く係が順番に送る)
}

type realtimeHub struct {
	mu      sync.Mutex
	clients map[string]map[*wsClient]bool // ユーザー ID → そのユーザーのつながり(タブごと)
}

var hub = &realtimeHub{clients: map[string]map[*wsClient]bool{}}

func (h *realtimeHub) add(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.clients[c.uid] == nil {
		h.clients[c.uid] = map[*wsClient]bool{}
	}
	h.clients[c.uid][c] = true
}

func (h *realtimeHub) remove(c *wsClient) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients[c.uid], c)
	if len(h.clients[c.uid]) == 0 {
		delete(h.clients, c.uid)
	}
}

// あるユーザーの全部のつながりに送る(送りきれないほど詰まっているつながりには送らない)
func (h *realtimeHub) sendTo(uid string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("fail: realtime marshal: %v", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients[uid] {
		select {
		case c.send <- b:
		default:
		}
	}
}

// ---------- 送る内容 ----------

type messageEvent struct {
	Type    string  `json:"type"` // "message"
	ItemID  string  `json:"item_id"`
	AskerID string  `json:"asker_id"`
	Message Message `json:"message"`
}

type typingEvent struct {
	Type     string `json:"type"` // "typing"
	ItemID   string `json:"item_id"`
	AskerID  string `json:"asker_id"`
	UserName string `json:"user_name"`
}

// 新しいメッセージを、やりとりの2人(質問した人と出品者)に知らせる
func notifyMessage(itemID, askerID, sellerID string, m Message) {
	ev := messageEvent{Type: "message", ItemID: itemID, AskerID: askerID, Message: m}
	hub.sendTo(askerID, ev)
	hub.sendTo(sellerID, ev)
}

// ---------- GET /ws(WebSocket の入口) ----------

// ブラウザから届くもの
type clientEvent struct {
	Type    string `json:"type"`  // "auth" か "typing"
	Token   string `json:"token"` // auth のとき: Firebase の ID トークン
	ItemID  string `json:"item_id"`
	AskerID string `json:"asker_id"`
}

// つないでよいフロントのホスト(ALLOWED_ORIGIN と同じ)
func wsOriginPatterns() []string {
	origin := os.Getenv("ALLOWED_ORIGIN")
	if origin == "" {
		origin = "http://localhost:5173"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return nil
	}
	return []string{u.Host}
}

func wsHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: wsOriginPatterns()})
	if err != nil {
		log.Printf("fail: websocket accept: %v", err)
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// ① つないだら、最初の10秒以内にログインの証明書(ID トークン)を送ってもらう。
	//   (ブラウザの WebSocket は Authorization ヘッダーを付けられず、URL に入れるとログに残るため)
	authCtx, authCancel := context.WithTimeout(ctx, 10*time.Second)
	var hello clientEvent
	err = wsjson.Read(authCtx, conn, &hello)
	authCancel()
	if err != nil || hello.Type != "auth" || hello.Token == "" {
		conn.Close(websocket.StatusPolicyViolation, "auth required")
		return
	}
	token, err := authClient.VerifyIDToken(ctx, hello.Token)
	if err != nil {
		conn.Close(websocket.StatusPolicyViolation, "invalid token")
		return
	}
	user, err := findUser(ctx, token.UID)
	if err != nil {
		conn.Close(websocket.StatusPolicyViolation, "user not registered")
		return
	}

	c := &wsClient{uid: user.ID, name: user.Name, send: make(chan []byte, 16)}
	hub.add(c)
	defer hub.remove(c)
	if err := wsjson.Write(ctx, conn, map[string]string{"type": "ready"}); err != nil {
		return
	}

	// ② 書く係: 届いたものを順番に送る。25秒ごとに ping を送って、つながりを保つ
	go func() {
		defer cancel()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case b := <-c.send:
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				wcancel()
				if err != nil {
					return
				}
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	// ③ 読む係: 「入力中」を受け取って、相手に伝える
	for {
		var ev clientEvent
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			return
		}
		if ev.Type == "typing" {
			forwardTyping(ctx, c, ev)
		}
	}
}

// 「入力中」を、やりとりの相手にだけ伝える(やりとりの当事者でなければ何もしない)
func forwardTyping(ctx context.Context, c *wsClient, ev clientEvent) {
	if ev.ItemID == "" || ev.AskerID == "" {
		return
	}
	sellerID, err := itemSellerID(ctx, ev.ItemID)
	if err != nil {
		return
	}
	var to string
	switch c.uid {
	case sellerID: // 出品者が打っている → 質問した人へ
		if ev.AskerID == sellerID {
			return
		}
		to = ev.AskerID
	case ev.AskerID: // 質問した人が打っている → 出品者へ
		to = sellerID
	default:
		return
	}
	hub.sendTo(to, typingEvent{Type: "typing", ItemID: ev.ItemID, AskerID: ev.AskerID, UserName: c.name})
}
