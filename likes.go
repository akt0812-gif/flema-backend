package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"

	"firebase.google.com/go/v4/auth"
)

type likeResponse struct {
	Liked     bool `json:"liked"`
	LikeCount int  `json:"like_count"`
}

func countLikes(ctx context.Context, itemID string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, "SELECT COUNT(*) FROM likes WHERE item_id = ?", itemID).Scan(&n)
	return n, err
}

func writeLikeState(w http.ResponseWriter, r *http.Request, itemID string, liked bool) {
	n, err := countLikes(r.Context(), itemID)
	if err != nil {
		internalError(w, "count likes", err)
		return
	}
	writeJSON(w, http.StatusOK, likeResponse{Liked: liked, LikeCount: n})
}

// POST /items/{id}/like(いいねする)
func likeItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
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

	it, err := findItem(ctx, itemID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for like", err)
		return
	}
	if it.SellerID == token.UID {
		writeError(w, http.StatusBadRequest, "自分の出品にはいいねできません")
		return
	}

	// すでにいいねしていれば何もしない
	if _, err := db.ExecContext(ctx,
		"INSERT IGNORE INTO likes (user_id, item_id) VALUES (?, ?)", token.UID, itemID); err != nil {
		internalError(w, "insert like", err)
		return
	}
	writeLikeState(w, r, itemID, true)
}

// POST /items/{id}/unlike(いいねを取り消す)
func unlikeItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	itemID := r.PathValue("id")
	if _, err := db.ExecContext(r.Context(),
		"DELETE FROM likes WHERE user_id = ? AND item_id = ?", token.UID, itemID); err != nil {
		internalError(w, "delete like", err)
		return
	}
	writeLikeState(w, r, itemID, false)
}

// GET /me/likes(自分がいいねした商品。新しくいいねした順)
func listMyLikesHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	items, err := queryItems(r.Context(),
		itemSelect+" JOIN likes lk ON lk.item_id = i.id WHERE lk.user_id = ? AND i.status <> 'deleted' ORDER BY lk.created_at DESC, i.id DESC",
		token.UID)
	if err != nil {
		internalError(w, "list my likes", err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}
