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
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

// 取引の流れ: 購入 → 発送(出品者が押す)→ 受け取り(購入者が押す)→ お互いに評価 → 完了

type Review struct {
	Rating       string    `json:"rating"` // good(良かった)/ bad(残念だった)
	Comment      string    `json:"comment"`
	Role         string    `json:"role"` // 評価した人が buyer(購入者)か seller(出品者)か
	ReviewerName string    `json:"reviewer_name"`
	ItemTitle    string    `json:"item_title,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type Trade struct {
	Status      string     `json:"status"` // purchased / shipped / received / completed
	Role        string     `json:"role"`   // 見ている人が buyer か seller か
	BuyerID     string     `json:"buyer_id"`
	BuyerName   string     `json:"buyer_name"`
	SellerName  string     `json:"seller_name"`
	PurchasedAt time.Time  `json:"purchased_at"`
	ShippedAt   *time.Time `json:"shipped_at"`
	ReceivedAt  *time.Time `json:"received_at"`
	MyReview    *Review    `json:"my_review"`
	TheirReview *Review    `json:"their_review"`
}

// 発送・受け取り・評価の数から、取引が今どこまで進んだかを決める
func tradeStatus(shipped, received bool, reviews int) string {
	switch {
	case received && reviews >= 2:
		return "completed"
	case received:
		return "received"
	case shipped:
		return "shipped"
	default:
		return "purchased"
	}
}

var validRatings = map[string]bool{"good": true, "bad": true}

// 評価の入力を確かめる(ひとことは前後の空白を取る。問題があれば、画面に出すメッセージを返す)
func checkReview(rating, comment string) (string, string) {
	if !validRatings[rating] {
		return "", "「良かった」か「残念だった」を選んでください"
	}
	comment = strings.TrimSpace(comment)
	if utf8.RuneCountInString(comment) > 200 {
		return "", "ひとことは200文字以内で入力してください"
	}
	return comment, ""
}

// 1つの商品の取引(購入は1商品に1件だけ)
type tradeRow struct {
	PurchaseID  string
	ItemTitle   string
	BuyerID     string
	SellerID    string
	BuyerName   string
	SellerName  string
	PurchasedAt time.Time
	ShippedAt   sql.NullTime
	ReceivedAt  sql.NullTime
}

func loadTrade(ctx context.Context, itemID string) (tradeRow, error) {
	var t tradeRow
	err := db.QueryRowContext(ctx, `
SELECT p.id, i.title, p.buyer_id, i.seller_id, b.name, s.name, p.created_at, p.shipped_at, p.received_at
FROM purchases p
JOIN items i ON i.id = p.item_id
JOIN users b ON b.id = p.buyer_id
JOIN users s ON s.id = i.seller_id
WHERE p.item_id = ?`, itemID).Scan(&t.PurchaseID, &t.ItemTitle, &t.BuyerID, &t.SellerID, &t.BuyerName, &t.SellerName,
		&t.PurchasedAt, &t.ShippedAt, &t.ReceivedAt)
	return t, err
}

// その人が、この取引の購入者か出品者か(どちらでもなければ "")
func (t tradeRow) roleOf(uid string) string {
	switch uid {
	case t.BuyerID:
		return "buyer"
	case t.SellerID:
		return "seller"
	}
	return ""
}

// 取引を読み、見ている人が購入者か出品者のときだけ返す(関係ない人には「ない」ことにする)
func loadMyTrade(w http.ResponseWriter, r *http.Request, uid string) (tradeRow, string, bool) {
	t, err := loadTrade(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "取引が見つかりません")
		return t, "", false
	}
	if err != nil {
		internalError(w, "load trade", err)
		return t, "", false
	}
	role := t.roleOf(uid)
	if role == "" {
		writeError(w, http.StatusNotFound, "取引が見つかりません")
		return t, "", false
	}
	return t, role, true
}

func nullTimePtr(t sql.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// 取引の今の様子を返す(押したあとの画面を、すぐ新しくするため)
func writeTrade(w http.ResponseWriter, r *http.Request, uid string) {
	t, role, ok := loadMyTrade(w, r, uid)
	if !ok {
		return
	}
	rows, err := db.QueryContext(r.Context(), `
SELECT r.reviewer_id, r.rating, r.comment, r.role, u.name, r.created_at
FROM reviews r JOIN users u ON u.id = r.reviewer_id
WHERE r.purchase_id = ?`, t.PurchaseID)
	if err != nil {
		internalError(w, "list trade reviews", err)
		return
	}
	defer rows.Close()

	res := Trade{
		Role: role, BuyerID: t.BuyerID, BuyerName: t.BuyerName, SellerName: t.SellerName,
		PurchasedAt: t.PurchasedAt, ShippedAt: nullTimePtr(t.ShippedAt), ReceivedAt: nullTimePtr(t.ReceivedAt),
	}
	count := 0
	for rows.Next() {
		var reviewerID string
		var rv Review
		if err := rows.Scan(&reviewerID, &rv.Rating, &rv.Comment, &rv.Role, &rv.ReviewerName, &rv.CreatedAt); err != nil {
			internalError(w, "scan trade review", err)
			return
		}
		count++
		if reviewerID == uid {
			res.MyReview = &rv
		} else {
			res.TheirReview = &rv
		}
	}
	if err := rows.Err(); err != nil {
		internalError(w, "list trade reviews", err)
		return
	}
	res.Status = tradeStatus(t.ShippedAt.Valid, t.ReceivedAt.Valid, count)
	writeJSON(w, http.StatusOK, res)
}

// GET /items/{id}/trade(購入者と出品者だけが見られる)
func getTradeHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	writeTrade(w, r, token.UID)
}

// POST /items/{id}/trade/ship(出品者が「発送しました」を押す)
func shipHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	t, role, ok := loadMyTrade(w, r, token.UID)
	if !ok {
		return
	}
	if role != "seller" {
		writeError(w, http.StatusForbidden, "発送は出品者だけが押せます")
		return
	}
	// shipped_at IS NULL: 2回押しても、最初の1回だけ記録する
	res, err := db.ExecContext(r.Context(), "UPDATE purchases SET shipped_at = NOW() WHERE id = ? AND shipped_at IS NULL", t.PurchaseID)
	if err != nil {
		internalError(w, "update shipped_at", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "すでに発送済みです")
		return
	}
	if err := createNotification(r.Context(), t.BuyerID, "shipped", r.PathValue("id"),
		fmt.Sprintf("「%s」が発送されました。届いたら中身を確かめて「受け取りました」を押してください", t.ItemTitle)); err != nil {
		log.Printf("fail: notify shipped: %v", err)
	}
	writeTrade(w, r, token.UID)
}

// POST /items/{id}/trade/receive(購入者が「受け取りました」を押す)
func receiveHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	t, role, ok := loadMyTrade(w, r, token.UID)
	if !ok {
		return
	}
	if role != "buyer" {
		writeError(w, http.StatusForbidden, "受け取りは購入者だけが押せます")
		return
	}
	if !t.ShippedAt.Valid {
		writeError(w, http.StatusConflict, "まだ発送されていません")
		return
	}
	res, err := db.ExecContext(r.Context(),
		"UPDATE purchases SET received_at = NOW() WHERE id = ? AND shipped_at IS NOT NULL AND received_at IS NULL", t.PurchaseID)
	if err != nil {
		internalError(w, "update received_at", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "すでに受け取り済みです")
		return
	}
	if err := createNotification(r.Context(), t.SellerID, "received", r.PathValue("id"),
		fmt.Sprintf("「%s」を %s さんが受け取りました。取引の評価をお願いします", t.ItemTitle, t.BuyerName)); err != nil {
		log.Printf("fail: notify received: %v", err)
	}
	writeTrade(w, r, token.UID)
}

type reviewRequest struct {
	Rating  string `json:"rating"`
	Comment string `json:"comment"`
}

// POST /items/{id}/trade/review(受け取りのあと、購入者と出品者がお互いを評価する。1人1回)
func reviewHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	t, role, ok := loadMyTrade(w, r, token.UID)
	if !ok {
		return
	}
	var req reviewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	comment, msg := checkReview(req.Rating, req.Comment)
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if !t.ReceivedAt.Valid {
		writeError(w, http.StatusConflict, "受け取りが済んでから評価できます")
		return
	}
	reviewee := t.SellerID
	if role == "seller" {
		reviewee = t.BuyerID
	}
	// INSERT IGNORE: 同じ取引で同じ人が2回評価しようとしても、2回目は入らない(unique key)
	res, err := db.ExecContext(r.Context(), `
INSERT IGNORE INTO reviews (id, purchase_id, item_id, reviewer_id, reviewee_id, role, rating, comment)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ulid.Make().String(), t.PurchaseID, r.PathValue("id"), token.UID, reviewee, role, req.Rating, comment)
	if err != nil {
		internalError(w, "insert review", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "この取引はすでに評価しました")
		return
	}
	reviewer := t.BuyerName
	if role == "seller" {
		reviewer = t.SellerName
	}
	if err := createNotification(r.Context(), reviewee, "reviewed", r.PathValue("id"),
		fmt.Sprintf("「%s」の取引で、%s さんがあなたを評価しました", t.ItemTitle, reviewer)); err != nil {
		log.Printf("fail: notify reviewed: %v", err)
	}
	writeTrade(w, r, token.UID)
}

// 出品者のページで見せる情報(メールアドレスは出さない)
type PublicProfile struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Bio       string    `json:"bio"`
	CreatedAt time.Time `json:"created_at"`
	GoodCount int       `json:"good_count"`
	BadCount  int       `json:"bad_count"`
	Reviews   []Review  `json:"reviews"` // 最近の評価(10件まで)
	Items     []Item    `json:"items"`   // 出品した服(販売中が先、取り下げ中は出さない)
}

// GET /users/{id}(だれでも見られる)
func userProfileHandler(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")

	var p PublicProfile
	err := db.QueryRowContext(ctx, "SELECT id, name, bio, created_at FROM users WHERE id = ?", id).
		Scan(&p.ID, &p.Name, &p.Bio, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "ユーザーが見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find profile", err)
		return
	}

	if err := db.QueryRowContext(ctx, `
SELECT COALESCE(SUM(rating = 'good'), 0), COALESCE(SUM(rating = 'bad'), 0)
FROM reviews WHERE reviewee_id = ?`, id).Scan(&p.GoodCount, &p.BadCount); err != nil {
		internalError(w, "count reviews", err)
		return
	}

	rows, err := db.QueryContext(ctx, `
SELECT r.rating, r.comment, r.role, u.name, i.title, r.created_at
FROM reviews r
JOIN users u ON u.id = r.reviewer_id
JOIN items i ON i.id = r.item_id
WHERE r.reviewee_id = ?
ORDER BY r.created_at DESC, r.id DESC
LIMIT 10`, id)
	if err != nil {
		internalError(w, "list profile reviews", err)
		return
	}
	defer rows.Close()
	p.Reviews = []Review{}
	for rows.Next() {
		var rv Review
		if err := rows.Scan(&rv.Rating, &rv.Comment, &rv.Role, &rv.ReviewerName, &rv.ItemTitle, &rv.CreatedAt); err != nil {
			internalError(w, "scan profile review", err)
			return
		}
		p.Reviews = append(p.Reviews, rv)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "list profile reviews", err)
		return
	}

	p.Items, err = queryItems(ctx,
		itemSelect+" WHERE i.seller_id = ? AND i.status IN ('on_sale', 'sold') ORDER BY i.status = 'sold', i.created_at DESC, i.id DESC LIMIT 60", id)
	if err != nil {
		internalError(w, "list profile items", err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

type updateProfileRequest struct {
	Bio string `json:"bio"`
}

// POST /me/profile(自己紹介文を書きかえる)
func updateProfileHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	var req updateProfileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	bio := strings.TrimSpace(req.Bio)
	if utf8.RuneCountInString(bio) > 300 {
		writeError(w, http.StatusBadRequest, "自己紹介は300文字以内で入力してください")
		return
	}
	if _, err := db.ExecContext(r.Context(), "UPDATE users SET bio = ? WHERE id = ?", bio, token.UID); err != nil {
		internalError(w, "update bio", err)
		return
	}
	user, err := findUser(r.Context(), token.UID)
	if err != nil {
		internalError(w, "find user after bio", err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}
