package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

type Message struct {
	ID         string    `json:"id"`
	SenderID   string    `json:"sender_id"`
	SenderName string    `json:"sender_name"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"created_at"`
}

// マイページの「やりとり」の1行分(商品 × 質問した人)
type Thread struct {
	ItemID       string    `json:"item_id"`
	ItemTitle    string    `json:"item_title"`
	ItemImageURL string    `json:"item_image_url"`
	AskerID      string    `json:"asker_id"`
	AskerName    string    `json:"asker_name"`
	SellerID     string    `json:"seller_id"`
	SellerName   string    `json:"seller_name"`
	LastBody     string    `json:"last_body"`
	LastAt       time.Time `json:"last_at"`
}

type sendMessageRequest struct {
	Body    string `json:"body"`
	AskerID string `json:"asker_id"` // 出品者が返信するときだけ使う(誰への返信か)
}

const messageSelect = `
SELECT m.id, m.sender_id, u.name, m.body, m.created_at
FROM messages m
JOIN users u ON u.id = m.sender_id`

func scanMessage(s rowScanner) (Message, error) {
	var m Message
	err := s.Scan(&m.ID, &m.SenderID, &m.SenderName, &m.Body, &m.CreatedAt)
	return m, err
}

func itemSellerID(ctx context.Context, itemID string) (string, error) {
	var sellerID string
	err := db.QueryRowContext(ctx, "SELECT seller_id FROM items WHERE id = ?", itemID).Scan(&sellerID)
	return sellerID, err
}

// GET /items/{id}/messages
// 出品者は ?asker= で相手を選ぶ。それ以外の人は「自分の質問のやりとり」だけ見られる
func listMessagesHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	itemID := r.PathValue("id")

	sellerID, err := itemSellerID(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item seller", err)
		return
	}

	askerID := token.UID
	if sellerID == token.UID {
		askerID = r.URL.Query().Get("asker")
		if askerID == "" || askerID == token.UID {
			writeError(w, http.StatusBadRequest, "相手を選んでください")
			return
		}
	}

	rows, err := db.QueryContext(ctx,
		messageSelect+" WHERE m.item_id = ? AND m.asker_id = ? ORDER BY m.id", itemID, askerID)
	if err != nil {
		internalError(w, "list messages", err)
		return
	}
	defer rows.Close()

	messages := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			internalError(w, "scan message", err)
			return
		}
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "rows message", err)
		return
	}
	writeJSON(w, http.StatusOK, messages)
}

// POST /items/{id}/messages
func sendMessageHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	itemID := r.PathValue("id")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)

	var req sendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	body := strings.TrimSpace(req.Body)
	if n := utf8.RuneCountInString(body); n < 1 || n > 1000 {
		writeError(w, http.StatusBadRequest, "メッセージは1〜1000文字で入力してください")
		return
	}

	ok, err := userExists(ctx, token.UID)
	if err != nil {
		internalError(w, "check user", err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "ユーザー登録が完了していません")
		return
	}

	sellerID, err := itemSellerID(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item seller", err)
		return
	}

	askerID := token.UID
	if sellerID == token.UID {
		// 出品者は、質問が来たやりとりにだけ返信できる(自分から始めることはできない)
		askerID = req.AskerID
		if askerID == "" || askerID == token.UID {
			writeError(w, http.StatusBadRequest, "相手を選んでください")
			return
		}
		var one int
		err := db.QueryRowContext(ctx,
			"SELECT 1 FROM messages WHERE item_id = ? AND asker_id = ? LIMIT 1", itemID, askerID).Scan(&one)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusBadRequest, "このやりとりはまだ始まっていません")
			return
		}
		if err != nil {
			internalError(w, "check thread", err)
			return
		}
	}

	id := ulid.Make().String()
	if _, err := db.ExecContext(ctx,
		"INSERT INTO messages (id, item_id, asker_id, sender_id, body) VALUES (?, ?, ?, ?, ?)",
		id, itemID, askerID, token.UID, body); err != nil {
		internalError(w, "insert message", err)
		return
	}

	m, err := scanMessage(db.QueryRowContext(ctx, messageSelect+" WHERE m.id = ?", id))
	if err != nil {
		internalError(w, "find created message", err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

// GET /me/threads(自分が出品者、または質問した人のやりとり。新しい順)
func listMyThreadsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	rows, err := db.QueryContext(r.Context(), `
SELECT m.item_id, i.title, i.image_url, m.asker_id, ua.name, i.seller_id, us.name, m.body, m.created_at
FROM messages m
JOIN (
  SELECT item_id, asker_id, MAX(id) AS last_id
  FROM messages
  GROUP BY item_id, asker_id
) last ON last.last_id = m.id
JOIN items i ON i.id = m.item_id
JOIN users ua ON ua.id = m.asker_id
JOIN users us ON us.id = i.seller_id
WHERE i.seller_id = ? OR m.asker_id = ?
ORDER BY m.id DESC
LIMIT 100`, token.UID, token.UID)
	if err != nil {
		internalError(w, "list threads", err)
		return
	}
	defer rows.Close()

	threads := []Thread{}
	for rows.Next() {
		var t Thread
		if err := rows.Scan(&t.ItemID, &t.ItemTitle, &t.ItemImageURL, &t.AskerID, &t.AskerName,
			&t.SellerID, &t.SellerName, &t.LastBody, &t.LastAt); err != nil {
			internalError(w, "scan thread", err)
			return
		}
		threads = append(threads, t)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "rows thread", err)
		return
	}
	writeJSON(w, http.StatusOK, threads)
}
