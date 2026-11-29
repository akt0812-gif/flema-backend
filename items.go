package main

import (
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

// 商品と出品者の名前をまとめて取るための SELECT
const itemSelect = `SELECT i.id, i.seller_id, u.name, i.title, i.description, i.price, i.size_label,
  i.brand, i.length_cm, i.width_cm, i.shoulder_cm, i.sleeve_cm, i.image_url, i.status, i.created_at
FROM items i JOIN users u ON u.id = i.seller_id`

// LIKE 検索で % や _ をただの文字として扱う
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// GET /items?q=キーワード: 新しい順に最大100件
func listItemsHandler(w http.ResponseWriter, r *http.Request) {
	query := itemSelect
	var args []any
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		like := "%" + likeEscaper.Replace(q) + "%"
		query += " WHERE i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?"
		args = append(args, like, like, like)
	}
	query += " ORDER BY i.created_at DESC, i.id DESC LIMIT 100"

	rows, err := db.QueryContext(r.Context(), query, args...)
	if err != nil {
		log.Printf("fail: list items, %v", err)
		writeError(w, http.StatusInternalServerError, "商品の取得に失敗しました")
		return
	}
	defer rows.Close()

	items := []Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			log.Printf("fail: scan item, %v", err)
			writeError(w, http.StatusInternalServerError, "商品の取得に失敗しました")
			return
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		log.Printf("fail: rows.Err, %v", err)
		writeError(w, http.StatusInternalServerError, "商品の取得に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// GET /items/{id}
func getItemHandler(w http.ResponseWriter, r *http.Request) {
	it, err := scanItem(db.QueryRowContext(r.Context(), itemSelect+" WHERE i.id = ?", r.PathValue("id")))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		log.Printf("fail: get item, %v", err)
		writeError(w, http.StatusInternalServerError, "商品の取得に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, it)
}

// POST /items: 出品
func createItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	var req createItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストの形式が正しくありません")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)
	var brand *string
	if req.Brand != nil {
		if b := strings.TrimSpace(*req.Brand); b != "" {
			brand = &b
		}
	}
	if msg := validateItem(req, brand, token.UID); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// 出品者が users に登録されているか(items は users を参照しているため)
	if _, err := findUser(r.Context(), token.UID); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusBadRequest, "ユーザー登録が完了していません")
		return
	} else if err != nil {
		log.Printf("fail: findUser, %v", err)
		writeError(w, http.StatusInternalServerError, "出品に失敗しました")
		return
	}

	id := ulid.Make().String()
	_, err := db.ExecContext(r.Context(),
		`INSERT INTO items (id, seller_id, title, description, price, size_label, brand,
		   length_cm, width_cm, shoulder_cm, sleeve_cm, image_url)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, token.UID, req.Title, req.Description, req.Price, req.SizeLabel, brand,
		req.LengthCm, req.WidthCm, req.ShoulderCm, req.SleeveCm, req.ImageURL,
	)
	if err != nil {
		log.Printf("fail: insert item, %v", err)
		writeError(w, http.StatusInternalServerError, "出品に失敗しました")
		return
	}

	it, err := scanItem(db.QueryRowContext(r.Context(), itemSelect+" WHERE i.id = ?", id))
	if err != nil {
		log.Printf("fail: get created item, %v", err)
		writeError(w, http.StatusInternalServerError, "出品に失敗しました")
		return
	}
	writeJSON(w, http.StatusCreated, it)
}

func validateItem(req createItemRequest, brand *string, uid string) string {
	n := utf8.RuneCountInString
	switch {
	case req.Title == "" || n(req.Title) > 100:
		return "商品名は1〜100文字で入力してください"
	case req.Description == "" || n(req.Description) > 1000:
		return "説明は1〜1000文字で入力してください"
	case req.Price < 300 || req.Price > 9999999:
		return "価格は300〜9,999,999円で入力してください"
	case !validSizes[req.SizeLabel]:
		return "サイズを選んでください"
	case brand != nil && n(*brand) > 50:
		return "ブランドは50文字以内で入力してください"
	case !validMeasure(req.LengthCm) || !validMeasure(req.WidthCm) ||
		!validMeasure(req.ShoulderCm) || !validMeasure(req.SleeveCm):
		return "実寸は1〜300cmで入力してください"
	case !isOwnImageURL(req.ImageURL, uid):
		return "商品の写真が正しくありません"
	}
	return ""
}

func validMeasure(v *int) bool {
	return v == nil || (*v >= 1 && *v <= 300)
}

// 写真は「自分の Firebase Storage の、自分の場所(items/{uid}/)」にあるものだけ受け付ける。
// よそのサイトの URL を登録されるのを防ぐため(あとで試着のときに Go がこの画像を取りに行く)
func isOwnImageURL(u, uid string) bool {
	bucket := os.Getenv("FIREBASE_STORAGE_BUCKET")
	if bucket == "" {
		bucket = "uttc-c10-akito-hagiwara-ad132b.firebasestorage.app"
	}
	prefix := "https://firebasestorage.googleapis.com/v0/b/" + bucket + "/o/items%2F" + uid + "%2F"
	return strings.HasPrefix(u, prefix)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanItem(s rowScanner) (Item, error) {
	var it Item
	err := s.Scan(&it.ID, &it.SellerID, &it.SellerName, &it.Title, &it.Description, &it.Price,
		&it.SizeLabel, &it.Brand, &it.LengthCm, &it.WidthCm, &it.ShoulderCm, &it.SleeveCm,
		&it.ImageURL, &it.Status, &it.CreatedAt)
	return it, err
}
