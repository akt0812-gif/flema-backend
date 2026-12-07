package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

// ログインしていれば、その人の ID を返す(していなければ "")。ログインしていなくても見られる API で使う
func optionalUID(r *http.Request) string {
	idToken, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || idToken == "" {
		return ""
	}
	token, err := authClient.VerifyIDToken(r.Context(), idToken)
	if err != nil {
		return ""
	}
	return token.UID
}

// ---------- 商品の編集 ----------

// 前後の空白を取る(ブランドが空なら null)
func trimItemRequest(req *createItemRequest) {
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)
	if req.Brand != nil {
		b := strings.TrimSpace(*req.Brand)
		if b == "" {
			req.Brand = nil
		} else {
			req.Brand = &b
		}
	}
}

// POST /items/{id}/edit(出品者が商品を直す。写真も変えられる)
func editItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req createItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	trimItemRequest(&req)

	before, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for edit", err)
		return
	}
	if before.SellerID != token.UID {
		writeError(w, http.StatusForbidden, "自分の出品だけ編集できます")
		return
	}
	if before.Status == "deleted" {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if before.Status == "sold" {
		writeError(w, http.StatusBadRequest, "売れた商品は編集できません")
		return
	}
	// 出品のときと同じチェック(写真が自分のフォルダのものかも確かめる)
	if msg := validateItem(&req, token.UID); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// 編集した内容も AI がもう一度チェックする(公開してから中身を書きかえるのを防ぐ)
	mod := moderateListing(ctx, &req)
	if mod.Verdict == "ng" {
		writeError(w, http.StatusBadRequest, "保存できませんでした: "+mod.Reason)
		return
	}
	status, note := statusAfterEdit(before.Status, mod)

	res, err := db.ExecContext(ctx, `
UPDATE items SET title = ?, description = ?, category = ?, subcategory = ?, color = ?, gender = ?, price = ?, size_label = ?, item_condition = ?, brand = ?,
       length_cm = ?, width_cm = ?, shoulder_cm = ?, sleeve_cm = ?,
       inseam_cm = ?, rise_cm = ?, waist_min_cm = ?, waist_max_cm = ?, hip_cm = ?, thigh_cm = ?, hem_cm = ?, image_url = ?,
       status = ?, moderation_note = ?
WHERE id = ? AND seller_id = ? AND status NOT IN ('sold', 'deleted')`,
		req.Title, req.Description, req.Category, req.Subcategory, req.Color, req.Gender, req.Price, req.SizeLabel, req.Condition, req.Brand,
		req.LengthCm, req.WidthCm, req.ShoulderCm, req.SleeveCm,
		req.InseamCm, req.RiseCm, req.WaistMinCm, req.WaistMaxCm, req.HipCm, req.ThighCm, req.HemCm, req.ImageURL,
		status, note, before.ID, token.UID)
	if err != nil {
		internalError(w, "update item", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// 内容が前と同じだったときも 0 になるので、売れていないか確かめ直す
		if now, err := findItem(ctx, before.ID); err == nil && now.Status == "sold" {
			writeError(w, http.StatusConflict, "この商品は売れたため、編集できませんでした")
			return
		}
	}
	// 確認待ちになったら、みんなのカートから外す(確認が終わるまで買えないため)
	if status == "pending" {
		if _, err := db.ExecContext(ctx, "DELETE FROM cart_items WHERE item_id = ?", before.ID); err != nil {
			log.Printf("fail: remove pending item from carts: %v", err)
		}
	}
	// 写真やサイズが変わったかもしれないので、AI の実寸の目安は次に開いたときに作り直す
	if _, err := db.ExecContext(ctx, "DELETE FROM size_estimates WHERE item_id = ?", before.ID); err != nil {
		log.Printf("fail: delete size estimate: %v", err)
	}

	after, err := findItem(ctx, before.ID)
	if err != nil {
		internalError(w, "find edited item", err)
		return
	}
	if after.Price < before.Price && after.Status == "on_sale" {
		notifyPriceDrop(ctx, after, before.Price)
	}
	writeJSON(w, http.StatusOK, after)
}

// ---------- 取り下げ・公開に戻す ----------

// POST /items/{id}/hide・/items/{id}/unhide
func itemVisibilityHandler(hide bool) func(http.ResponseWriter, *http.Request, *auth.Token) {
	from, to := "hidden", "on_sale"
	wrongState := "取り下げ中の商品だけ、公開に戻せます"
	if hide {
		from, to = "on_sale", "hidden"
		wrongState = "販売中の商品だけ、取り下げられます"
	}
	return func(w http.ResponseWriter, r *http.Request, token *auth.Token) {
		ctx := r.Context()
		id := r.PathValue("id")

		res, err := db.ExecContext(ctx,
			"UPDATE items SET status = ? WHERE id = ? AND seller_id = ? AND status = ?", to, id, token.UID, from)
		if err != nil {
			internalError(w, "update item visibility", err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			it, err := findItem(ctx, id)
			switch {
			case errors.Is(err, sql.ErrNoRows):
				writeError(w, http.StatusNotFound, "商品が見つかりません")
			case err != nil:
				internalError(w, "find item for visibility", err)
			case it.SellerID != token.UID:
				writeError(w, http.StatusForbidden, "自分の出品だけ変えられます")
			default:
				writeError(w, http.StatusConflict, wrongState)
			}
			return
		}
		// 取り下げたら、みんなのカートからも外す(買えない服がカートに残らないように)
		if hide {
			if _, err := db.ExecContext(ctx, "DELETE FROM cart_items WHERE item_id = ?", id); err != nil {
				log.Printf("fail: remove hidden item from carts: %v", err)
			}
		}
		it, err := findItem(ctx, id)
		if err != nil {
			internalError(w, "find item after visibility", err)
			return
		}
		writeJSON(w, http.StatusOK, it)
	}
}

// POST /items/{id}/delete(出品者が削除する。売れた服のほかは、どの状態でも消せる)
// 本当に行を消すと、いいね・お知らせなどとのつながりが切れるので、status を deleted にして、どこにも出さなくする
func deleteItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	id := r.PathValue("id")

	res, err := db.ExecContext(ctx,
		"UPDATE items SET status = 'deleted' WHERE id = ? AND seller_id = ? AND status NOT IN ('sold', 'deleted')", id, token.UID)
	if err != nil {
		internalError(w, "delete item", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		it, err := findItem(ctx, id)
		switch {
		case errors.Is(err, sql.ErrNoRows) || (err == nil && it.Status == "deleted"):
			writeError(w, http.StatusNotFound, "商品が見つかりません")
		case err != nil:
			internalError(w, "find item for delete", err)
		case it.SellerID != token.UID:
			writeError(w, http.StatusForbidden, "自分の出品だけ削除できます")
		default:
			writeError(w, http.StatusConflict, "売れた商品は削除できません")
		}
		return
	}
	// あと片付け(失敗しても、削除そのものは終わっているのでログだけ残す)
	for _, q := range []string{
		"DELETE FROM cart_items WHERE item_id = ?",                                       // カートから外す
		"UPDATE offers SET status = 'canceled' WHERE item_id = ? AND status = 'pending'", // 返事待ちの値下げのお願いを取り消す
		"UPDATE reports SET status = 'resolved' WHERE item_id = ? AND status = 'open'",   // 通報は片付いたことにする
	} {
		if _, err := db.ExecContext(ctx, q, id); err != nil {
			log.Printf("fail: cleanup deleted item: %v", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- お知らせ ----------

type Notification struct {
	ID           string    `json:"id"`
	Kind         string    `json:"kind"` // price_drop など
	ItemID       string    `json:"item_id"`
	ItemTitle    string    `json:"item_title"`
	ItemImageURL string    `json:"item_image_url"`
	Body         string    `json:"body"`
	Unread       bool      `json:"unread"`
	CreatedAt    time.Time `json:"created_at"`
}

// お知らせを1件作り、その人が開いている画面に WebSocket で知らせる
func createNotification(ctx context.Context, userID, kind, itemID, body string) error {
	if _, err := db.ExecContext(ctx,
		"INSERT INTO notifications (id, user_id, kind, item_id, body) VALUES (?, ?, ?, ?, ?)",
		ulid.Make().String(), userID, kind, itemID, body); err != nil {
		return err
	}
	hub.sendTo(userID, map[string]string{"type": "notification"})
	return nil
}

// 値下げのお知らせの文
func priceDropBody(title string, oldPrice, newPrice int) string {
	return fmt.Sprintf("気になっている「%s」が %s → %s に値下げされました", title, formatYen(oldPrice), formatYen(newPrice))
}

// 値下げされたら、いいね・カートに入れている人に知らせる(出品者は除く)
func notifyPriceDrop(ctx context.Context, it Item, oldPrice int) {
	// いいねした人と、カートに入れている人(両方している人には1回だけ。UNION は重なりを消す)
	rows, err := db.QueryContext(ctx, `
SELECT user_id FROM likes WHERE item_id = ? AND user_id <> ?
UNION
SELECT user_id FROM cart_items WHERE item_id = ? AND user_id <> ?`, it.ID, it.SellerID, it.ID, it.SellerID)
	if err != nil {
		log.Printf("fail: list likers: %v", err)
		return
	}
	var users []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err == nil {
			users = append(users, uid)
		}
	}
	rows.Close()

	body := priceDropBody(it.Title, oldPrice, it.Price)
	for _, uid := range users {
		if err := createNotification(ctx, uid, "price_drop", it.ID, body); err != nil {
			log.Printf("fail: create notification: %v", err)
		}
	}
}

// GET /me/notifications(新しい順に50件)
func listNotificationsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	rows, err := db.QueryContext(r.Context(), `
SELECT n.id, n.kind, n.item_id, i.title, i.image_url, n.body, n.read_at IS NULL, n.created_at
FROM notifications n
JOIN items i ON i.id = n.item_id
WHERE n.user_id = ? AND i.status <> 'deleted'
ORDER BY n.id DESC
LIMIT 50`, token.UID)
	if err != nil {
		internalError(w, "list notifications", err)
		return
	}
	defer rows.Close()

	list := []Notification{}
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Kind, &n.ItemID, &n.ItemTitle, &n.ItemImageURL, &n.Body, &n.Unread, &n.CreatedAt); err != nil {
			internalError(w, "scan notification", err)
			return
		}
		list = append(list, n)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "rows notification", err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

// GET /me/notifications/unread(まだ読んでいないお知らせの数)
func unreadNotificationsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	var n int
	if err := db.QueryRowContext(r.Context(),
		"SELECT COUNT(*) FROM notifications WHERE user_id = ? AND read_at IS NULL", token.UID).Scan(&n); err != nil {
		internalError(w, "count notifications", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": n})
}

// POST /me/notifications/read(全部読んだことにする)
func readNotificationsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	if _, err := db.ExecContext(r.Context(),
		"UPDATE notifications SET read_at = NOW() WHERE user_id = ? AND read_at IS NULL", token.UID); err != nil {
		internalError(w, "read notifications", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"count": 0})
}
