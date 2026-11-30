package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

type Item struct {
	ID          string    `json:"id"`
	SellerID    string    `json:"seller_id"`
	SellerName  string    `json:"seller_name"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Price       int       `json:"price"`
	SizeLabel   string    `json:"size_label"`
	Brand       *string   `json:"brand"`
	LengthCm    *int      `json:"length_cm"`
	WidthCm     *int      `json:"width_cm"`
	ShoulderCm  *int      `json:"shoulder_cm"`
	SleeveCm    *int      `json:"sleeve_cm"`
	ImageURL    string    `json:"image_url"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

type createItemRequest struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Price       int     `json:"price"`
	SizeLabel   string  `json:"size_label"`
	Brand       *string `json:"brand"`
	LengthCm    *int    `json:"length_cm"`
	WidthCm     *int    `json:"width_cm"`
	ShoulderCm  *int    `json:"shoulder_cm"`
	SleeveCm    *int    `json:"sleeve_cm"`
	ImageURL    string  `json:"image_url"`
}

var validSizes = map[string]bool{"S": true, "M": true, "L": true, "XL": true, "フリー": true}

// 商品と出品者の名前をまとめて取る SELECT(後ろに WHERE などを足して使う)
                                              const itemSelect = `
SELECT i.id, i.seller_id, u.name, i.title, i.description, i.price, i.size_label, i.brand,
       i.length_cm, i.width_cm, i.shoulder_cm, i.sleeve_cm, i.image_url, i.status, i.created_at
FROM items i
JOIN users u ON u.id = i.seller_id`

// 検索文字に % や _ が入っていても、ただの文字として探す
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanItem(s rowScanner) (Item, error) {
	var it Item
	err := s.Scan(&it.ID, &it.SellerID, &it.SellerName, &it.Title, &it.Description, &it.Price, &it.SizeLabel,
		&it.Brand, &it.LengthCm, &it.WidthCm, &it.ShoulderCm, &it.SleeveCm, &it.ImageURL, &it.Status, &it.CreatedAt)
	return it, err
}

// 複数の商品を取る(0件のときは null ではなく [] を返すため、空の配列から始める)
func queryItems(ctx context.Context, query string, args ...any) ([]Item, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

func findItem(ctx context.Context, id string) (Item, error) {
	return scanItem(db.QueryRowContext(ctx, itemSelect+" WHERE i.id = ?", id))
}

func userExists(ctx context.Context, id string) (bool, error) {
	var one int
	err := db.QueryRowContext(ctx, "SELECT 1 FROM users WHERE id = ?", id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// サーバー側の失敗はログに残し、画面には中身を出さない
func internalError(w http.ResponseWriter, where string, err error) {
	log.Printf("fail: %s: %v", where, err)
	writeError(w, http.StatusInternalServerError, "サーバーでエラーが発生しました")
}

// GET /items(?q= で検索)
    func listItemsHandler(w http.ResponseWriter, r *http.Request) {
    q := strings.TrimSpace(r.URL.Query().Get("q"))
    query := itemSelect
    var args []any
    if q != "" {
    like := "%" + likeEscaper.Replace(q) + "%"
    query += " WHERE i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?"
    args = append(args, like, like, like)
    }
    query += " ORDER BY i.created_at DESC, i.id DESC LIMIT 100"

    items, err := queryItems(r.Context(), query, args...)
    if err != nil {
    internalError(w, "list items", err)
    return
    }
    writeJSON(w, http.StatusOK, items)
    }

    // GET /items/{id}
    func getItemHandler(w http.ResponseWriter, r *http.Request) {
    it, err := findItem(r.Context(), r.PathValue("id"))
    if errors.Is(err, sql.ErrNoRows) {
    writeError(w, http.StatusNotFound, "商品が見つかりません")
    return
    }
    if err != nil {
    internalError(w, "get item", err)
    return
    }
    writeJSON(w, http.StatusOK, it)
    }

    // GET /me/items(自分が出品した商品)
    func listMyItemsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
    items, err := queryItems(r.Context(),
    itemSelect+" WHERE i.seller_id = ? ORDER BY i.created_at DESC, i.id DESC", token.UID)
    if err != nil {
    internalError(w, "list my items", err)
    return
    }
    writeJSON(w, http.StatusOK, items)
    }

    // POST