package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

type cartAddRequest struct {
	ItemIDs []string `json:"item_ids"`
}

type cartRemoveRequest struct {
	ItemID string `json:"item_id"`
}

// カートの商品(値下げが受け入れられていれば、その値段も付ける)
type cartItem struct {
	Item
	OfferPrice *int `json:"offer_price,omitempty"` // この人だけの値段(値下げが受け入れられたとき)
}

type checkoutResponse struct {
	Purchased []cartItem `json:"purchased"`
}

// カートの中身(新しく入れた順。売り切れになった商品もそのまま入っている)
func listCart(ctx context.Context, uid string) ([]Item, error) {
	return queryItems(ctx,
		itemSelect+" JOIN cart_items c ON c.item_id = i.id WHERE c.user_id = ? ORDER BY c.created_at DESC, i.id DESC", uid)
}

// 受け入れられた値下げの値段を付ける
func withOfferPrices(ctx context.Context, uid string, items []Item) ([]cartItem, error) {
	prices, err := acceptedOfferPrices(ctx, uid)
	if err != nil {
		return nil, err
	}
	out := make([]cartItem, len(items))
	for i, it := range items {
		out[i] = cartItem{Item: it}
		if p, ok := prices[it.ID]; ok && p < it.Price {
			out[i].OfferPrice = &p
		}
	}
	return out, nil
}

func writeCart(w http.ResponseWriter, r *http.Request, uid string) {
	items, err := listCart(r.Context(), uid)
	if err != nil {
		internalError(w, "list cart", err)
		return
	}
	withPrices, err := withOfferPrices(r.Context(), uid, items)
	if err != nil {
		internalError(w, "cart offer prices", err)
		return
	}
	writeJSON(w, http.StatusOK, withPrices)
}

// GET /me/cart
func getCartHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	writeCart(w, r, token.UID)
}

// POST /me/cart(カートに入れる。まとめて入れられる)
func addToCartHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	var req cartAddRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if len(req.ItemIDs) == 0 || len(req.ItemIDs) > 10 {
		writeError(w, http.StatusBadRequest, "カートに入れる商品を選んでください")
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

	// 先に全部確かめてから入れる(1つでもだめなら、何も入れない)
	for _, id := range req.ItemIDs {
		it, err := findItem(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "商品が見つかりません")
			return
		}
		if err != nil {
			internalError(w, "find item for cart", err)
			return
		}
		if it.SellerID == token.UID {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("「%s」はあなたの出品なので、カートに入れられません", it.Title))
			return
		}
		if it.Status != "on_sale" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("「%s」は売り切れです", it.Title))
			return
		}
	}
	for _, id := range req.ItemIDs {
		// すでに入っていれば何もしない
		if _, err := db.ExecContext(ctx,
			"INSERT IGNORE INTO cart_items (user_id, item_id) VALUES (?, ?)", token.UID, id); err != nil {
			internalError(w, "insert cart item", err)
			return
		}
	}
	writeCart(w, r, token.UID)
}

// POST /me/cart/remove(カートから外す)
func removeFromCartHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req cartRemoveRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ItemID == "" {
		writeError(w, http.StatusBadRequest, "外す商品を選んでください")
		return
	}
	if _, err := db.ExecContext(r.Context(),
		"DELETE FROM cart_items WHERE user_id = ? AND item_id = ?", token.UID, req.ItemID); err != nil {
		internalError(w, "delete cart item", err)
		return
	}
	writeCart(w, r, token.UID)
}

type cartLine struct {
	ID       string
	Title    string
	SellerID string
	Status   string
}

// POST /me/cart/checkout(カートの中身をまとめて購入する。全部買えるときだけ買う)
func checkoutHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()

	ok, err := userExists(ctx, token.UID)
	if err != nil {
		internalError(w, "check user", err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "ユーザー登録が完了していません")
		return
	}

	// トランザクション: 全部の購入を、全部成功か全部なしにする
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		internalError(w, "begin checkout", err)
		return
	}
	defer tx.Rollback() // Commit が成功したあとは何もしない

	// カートの商品に鍵をかける(同時に買われないように)。id の順に鍵をかけて、取り合いを防ぐ
	rows, err := tx.QueryContext(ctx, `
SELECT i.id, i.title, i.seller_id, i.status
FROM cart_items c
JOIN items i ON i.id = c.item_id
WHERE c.user_id = ?
ORDER BY i.id
FOR UPDATE`, token.UID)
	if err != nil {
		internalError(w, "select cart for checkout", err)
		return
	}
	var lines []cartLine
	for rows.Next() {
		var l cartLine
		if err := rows.Scan(&l.ID, &l.Title, &l.SellerID, &l.Status); err != nil {
			rows.Close()
			internalError(w, "scan cart line", err)
			return
		}
		lines = append(lines, l)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		internalError(w, "rows cart line", err)
		return
	}

	if len(lines) == 0 {
		writeError(w, http.StatusBadRequest, "カートが空です")
		return
	}
	for _, l := range lines {
		if l.SellerID == token.UID {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("「%s」はあなたの出品なので購入できません。カートから削除してください", l.Title))
			return
		}
		if l.Status != "on_sale" {
			writeError(w, http.StatusConflict, fmt.Sprintf("「%s」はすでに売り切れです。カートから削除してから購入してください", l.Title))
			return
		}
	}

	for _, l := range lines {
		if _, err := tx.ExecContext(ctx, "INSERT INTO purchases (id, item_id, buyer_id) VALUES (?, ?, ?)",
			ulid.Make().String(), l.ID, token.UID); err != nil {
			internalError(w, "insert purchase in checkout", err)
			return
		}
		if _, err := tx.ExecContext(ctx, "UPDATE items SET status = 'sold' WHERE id = ?", l.ID); err != nil {
			internalError(w, "update item in checkout", err)
			return
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM cart_items WHERE user_id = ?", token.UID); err != nil {
		internalError(w, "clear cart", err)
		return
	}
	if err := tx.Commit(); err != nil {
		internalError(w, "commit checkout", err)
		return
	}
	for _, l := range lines {
		notifySold(ctx, l.SellerID, l.ID, l.Title)
	}

	purchased := []Item{}
	for _, l := range lines {
		if it, err := findItem(ctx, l.ID); err == nil {
			purchased = append(purchased, it)
		}
	}
	withPrices, err := withOfferPrices(ctx, token.UID, purchased)
	if err != nil {
		internalError(w, "checkout offer prices", err)
		return
	}
	writeJSON(w, http.StatusOK, checkoutResponse{Purchased: withPrices})
}
