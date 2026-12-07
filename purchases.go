package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/oklog/ulid/v2"
)

import (
	"database/sql"

	"firebase.google.com/go/v4/auth"
) // POST /items/{id}/purchase(購入。本物の支払いはしない)

func purchaseItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	itemID := r.PathValue("id")

	ok, err := userExists(ctx, token.UID)
	if err != nil {
		internalError(w, "check user", err)
		return
	}
	if !ok {
		writeError(w, http.StatusBadRequest, "ユーザー登録が完了していません")
		return
	}

	// トランザクション: 「購入履歴を残す」と「SOLD にする」を、全部成功か全部なしにする
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		internalError(w, "begin tx", err)
		return
	}
	defer tx.Rollback() // Commit が成功したあとは何もしない

	// FOR UPDATE: 2人が同時に買おうとしても、1人ずつ順番に処理する
	var sellerID, status string
	err = tx.QueryRowContext(ctx, "SELECT seller_id, status FROM items WHERE id = ? FOR UPDATE", itemID).
		Scan(&sellerID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "select item for purchase", err)
		return
	}
	if sellerID == token.UID {
		writeError(w, http.StatusBadRequest, "自分の商品は購入できません")
		return
	}
	if status != "on_sale" {
		writeError(w, http.StatusConflict, "この商品はすでに売り切れです")
		return
	}

	if _, err := tx.ExecContext(ctx, "INSERT INTO purchases (id, item_id, buyer_id) VALUES (?, ?, ?)",
		ulid.Make().String(), itemID, token.UID); err != nil {
		internalError(w, "insert purchase", err)
		return
	}
	if _, err := tx.ExecContext(ctx, "UPDATE items SET status = 'sold' WHERE id = ?", itemID); err != nil {
		internalError(w, "update item status", err)
		return
	}
	if err := tx.Commit(); err != nil {
		internalError(w, "commit purchase", err)
		return
	}

	it, err := findItem(ctx, itemID)
	if err != nil {
		internalError(w, "find purchased item", err)
		return
	}
	notifySold(ctx, sellerID, itemID, it.Title)
	writeJSON(w, http.StatusOK, it)
}

// 売れたことを出品者に知らせる(お知らせが作れなくても、購入は終わっているのでログだけ残す)
func notifySold(ctx context.Context, sellerID, itemID, title string) {
	body := fmt.Sprintf("「%s」が購入されました。服を発送したら、商品ページの「発送しました」を押してください", title)
	if err := createNotification(ctx, sellerID, "sold", itemID, body); err != nil {
		log.Printf("fail: notify sold: %v", err)
	}
}

// GET /me/purchases(自分が購入した商品。新しく買った順)
func listMyPurchasesHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	items, err := queryItems(r.Context(),
		itemSelect+" JOIN purchases p ON p.item_id = i.id WHERE p.buyer_id = ? ORDER BY p.created_at DESC, p.id DESC",
		token.UID)
	if err != nil {
		internalError(w, "list my purchases", err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
