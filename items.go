package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"github.com/oklog/ulid/v2"
)

type Item struct {
	ID          string  `json:"id"`
	SellerID    string  `json:"seller_id"`
	SellerName  string  `json:"seller_name"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Category    string  `json:"category"`    // tops / bottoms(試着・サイズで使う。小分類から決まる)
	Subcategory string  `json:"subcategory"` // 小分類(knit・slacks など。catalog.go)
	Color       string  `json:"color"`       // 色(black など。古い商品は "")
	Gender      string  `json:"gender"`      // mens / womens / unisex
	Price       int     `json:"price"`
	SizeLabel   string  `json:"size_label"`
	Condition   string  `json:"condition"` // 商品の状態(new・good など。catalog.go。古い商品は "")
	Brand       *string `json:"brand"`
	// トップスの実寸(cm、任意)
	LengthCm   *int `json:"length_cm"`
	WidthCm    *int `json:"width_cm"`
	ShoulderCm *int `json:"shoulder_cm"`
	SleeveCm   *int `json:"sleeve_cm"`
	// ボトムスの実寸(cm、任意。ウエスト・ヒップ・もも・裾は一周の長さ)
	InseamCm       *int      `json:"inseam_cm"`
	RiseCm         *int      `json:"rise_cm"`
	WaistMinCm     *int      `json:"waist_min_cm"`
	WaistMaxCm     *int      `json:"waist_max_cm"`
	HipCm          *int      `json:"hip_cm"`
	ThighCm        *int      `json:"thigh_cm"`
	HemCm          *int      `json:"hem_cm"`
	ImageURL       string    `json:"image_url"`
	Status         string    `json:"status"`          // on_sale / sold / hidden(取り下げ)/ pending(確認待ち)/ rejected(却下)/ deleted(出品者が削除。どこにも出さない)
	ModerationNote string    `json:"moderation_note"` // 確認待ち・却下の理由(AI か管理者が書く)
	CreatedAt      time.Time `json:"created_at"`
	LikeCount      int       `json:"like_count"` // いいねの数
}

type createItemRequest struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Category    string  `json:"category"` // 送られてきても使わず、小分類から決める
	Subcategory string  `json:"subcategory"`
	Color       string  `json:"color"`
	Gender      string  `json:"gender"`
	Price       int     `json:"price"`
	SizeLabel   string  `json:"size_label"`
	Condition   string  `json:"condition"`
	Brand       *string `json:"brand"`
	LengthCm    *int    `json:"length_cm"`
	WidthCm     *int    `json:"width_cm"`
	ShoulderCm  *int    `json:"shoulder_cm"`
	SleeveCm    *int    `json:"sleeve_cm"`
	InseamCm    *int    `json:"inseam_cm"`
	RiseCm      *int    `json:"rise_cm"`
	WaistMinCm  *int    `json:"waist_min_cm"`
	WaistMaxCm  *int    `json:"waist_max_cm"`
	HipCm       *int    `json:"hip_cm"`
	ThighCm     *int    `json:"thigh_cm"`
	HemCm       *int    `json:"hem_cm"`
	ImageURL    string  `json:"image_url"`
}

var validSizes = map[string]bool{"S": true, "M": true, "L": true, "XL": true, "フリー": true}
var validCategories = map[string]bool{"tops": true, "bottoms": true}

// 商品と出品者の名前(と、いいねの数)をまとめて取る SELECT(後ろに WHERE などを足して使う)
const itemSelect = `
SELECT i.id, i.seller_id, u.name, i.title, i.description, i.category, i.subcategory, i.color, i.gender, i.price, i.size_label, i.item_condition, i.brand,
       i.length_cm, i.width_cm, i.shoulder_cm, i.sleeve_cm,
       i.inseam_cm, i.rise_cm, i.waist_min_cm, i.waist_max_cm, i.hip_cm, i.thigh_cm, i.hem_cm,
       i.image_url, i.status, i.moderation_note, i.created_at,
       (SELECT COUNT(*) FROM likes l WHERE l.item_id = i.id) AS like_count
FROM items i
JOIN users u ON u.id = i.seller_id`

// 検索文字に % や _ が入っていても、ただの文字として探す
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type rowScanner interface {
	Scan(dest ...any) error
}

func scanItem(s rowScanner) (Item, error) {
	var it Item
	err := s.Scan(&it.ID, &it.SellerID, &it.SellerName, &it.Title, &it.Description, &it.Category, &it.Subcategory, &it.Color, &it.Gender, &it.Price,
		&it.SizeLabel, &it.Condition, &it.Brand,
		&it.LengthCm, &it.WidthCm, &it.ShoulderCm, &it.SleeveCm,
		&it.InseamCm, &it.RiseCm, &it.WaistMinCm, &it.WaistMaxCm, &it.HipCm, &it.ThighCm, &it.HemCm,
		&it.ImageURL, &it.Status, &it.ModerationNote, &it.CreatedAt, &it.LikeCount)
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

// 一覧の並べ替え(sort=)と、それに使う ORDER BY。同じ値のときは新しい順
var itemSorts = map[string]string{
	"":           "i.created_at DESC, i.id DESC",
	"new":        "i.created_at DESC, i.id DESC",
	"price_asc":  "i.price ASC, i.created_at DESC, i.id DESC",
	"price_desc": "i.price DESC, i.created_at DESC, i.id DESC",
	"likes":      "like_count DESC, i.created_at DESC, i.id DESC",
}

// 一覧で一度に返す服の数の上限。トップページの棚と、試着の「一緒に着る服」もこの一覧を使うので、
// 出品されている服がすべて入るように余裕を持たせる
const maxListItems = 300

// 価格の入力を読む(空なら nil)
func parsePrice(s string) (*int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return nil, false
	}
	return &n, true
}

// 一覧の検索・絞り込み・並べ替えの条件から SQL を作る。
// 入力の値は SQL に直接書かず、? で渡す(SQL インジェクション対策)。
// 問題があれば、画面に出すメッセージを返す
func buildListQuery(v url.Values) (string, []any, string) {
	conds := []string{"i.status IN ('on_sale', 'sold')"} // 取り下げ中・確認待ち・却下の商品は、一覧・検索に出さない
	var args []any

	// 検索の言葉: 色(「黒い」など)と分類(「トップス」など)は絞り込みに変えて、残った言葉で商品名などを探す
	if q := strings.TrimSpace(v.Get("q")); q != "" {
		parsed := parseSearchWords(q)
		for _, w := range parsed.Words {
			like := "%" + likeEscaper.Replace(w) + "%"
			conds = append(conds, "(i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?)")
			args = append(args, like, like, like)
		}
		if len(parsed.Colors) > 0 {
			conds = append(conds, "i.color IN (?"+strings.Repeat(", ?", len(parsed.Colors)-1)+")")
			for _, c := range parsed.Colors {
				args = append(args, c)
			}
		}
		if len(parsed.Groups) > 0 {
			var ids []string
			for _, g := range parsed.Groups {
				ids = append(ids, subcategoriesOfGroup(g)...)
			}
			conds = append(conds, "i.subcategory IN (?"+strings.Repeat(", ?", len(ids)-1)+")")
			for _, id := range ids {
				args = append(args, id)
			}
		}
	}
	if c := v.Get("category"); c != "" {
		if !validCategories[c] {
			return "", nil, "種類の指定が正しくありません"
		}
		conds = append(conds, "i.category = ?")
		args = append(args, c)
	}
	// 分類: sub=(小分類)があればそれ、なければ group=(大分類)に入る小分類のどれか
	if sub := v.Get("sub"); sub != "" {
		if _, ok := subcategoryByID[sub]; !ok {
			return "", nil, "分類の指定が正しくありません"
		}
		conds = append(conds, "i.subcategory = ?")
		args = append(args, sub)
	} else if g := v.Get("group"); g != "" {
		if _, ok := groupByID[g]; !ok {
			return "", nil, "分類の指定が正しくありません"
		}
		ids := subcategoriesOfGroup(g)
		conds = append(conds, "i.subcategory IN (?"+strings.Repeat(", ?", len(ids)-1)+")")
		for _, id := range ids {
			args = append(args, id)
		}
	}
	// メンズ・レディース: 男女兼用の服は、どちらを選んでも出す
	if g := v.Get("gender"); g != "" {
		if _, ok := genderLabels[g]; !ok {
			return "", nil, "メンズ・レディースの指定が正しくありません"
		}
		if g == "unisex" {
			conds = append(conds, "i.gender = ?")
			args = append(args, g)
		} else {
			conds = append(conds, "i.gender IN (?, ?)")
			args = append(args, g, "unisex")
		}
	}
	// 色: color=black,navy のようにいくつでも(どれかに当てはまれば出す)
	if c := strings.TrimSpace(v.Get("color")); c != "" {
		var picked []any
		seen := map[string]bool{}
		for _, id := range strings.Split(c, ",") {
			if _, ok := colorLabels[id]; !ok {
				return "", nil, "色の指定が正しくありません"
			}
			if !seen[id] {
				seen[id] = true
				picked = append(picked, id)
			}
		}
		conds = append(conds, "i.color IN (?"+strings.Repeat(", ?", len(picked)-1)+")")
		args = append(args, picked...)
	}
	if size := v.Get("size"); size != "" {
		if !validSizes[size] {
			return "", nil, "サイズの指定が正しくありません"
		}
		conds = append(conds, "i.size_label = ?")
		args = append(args, size)
	}
	minPrice, ok1 := parsePrice(v.Get("min_price"))
	maxPrice, ok2 := parsePrice(v.Get("max_price"))
	if !ok1 || !ok2 {
		return "", nil, "価格は0以上の数字で入力してください"
	}
	if minPrice != nil && maxPrice != nil && *minPrice > *maxPrice {
		return "", nil, "価格は「下限〜上限」の順に入力してください"
	}
	if minPrice != nil {
		conds = append(conds, "i.price >= ?")
		args = append(args, *minPrice)
	}
	if maxPrice != nil {
		conds = append(conds, "i.price <= ?")
		args = append(args, *maxPrice)
	}
	if v.Get("on_sale") == "1" {
		conds = append(conds, "i.status = 'on_sale'")
	}
	order, ok := itemSorts[v.Get("sort")]
	if !ok {
		return "", nil, "並べ替えの指定が正しくありません"
	}

	query := itemSelect
	if len(conds) > 0 {
		query += " WHERE " + strings.Join(conds, " AND ")
	}
	query += " ORDER BY " + order + " LIMIT " + strconv.Itoa(maxListItems)
	return query, args, ""
}

// GET /items(?q= 検索、category・size・min_price・max_price・on_sale=1 で絞り込み、sort= で並べ替え)
func listItemsHandler(w http.ResponseWriter, r *http.Request) {
	query, args, msg := buildListQuery(r.URL.Query())
	if msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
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
	// 削除した商品は、だれにも見せない
	if it.Status == "deleted" {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	// 取り下げ中・確認待ち・却下の商品は、出品者と管理者にだけ見せる
	if it.Status != "on_sale" && it.Status != "sold" {
		uid := optionalUID(r)
		if uid != it.SellerID && userRole(r.Context(), uid) != "admin" {
			writeError(w, http.StatusNotFound, "商品が見つかりません")
			return
		}
	}
	writeJSON(w, http.StatusOK, it)
}

// GET /me/items(自分が出品した商品)
func listMyItemsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	items, err := queryItems(r.Context(),
		itemSelect+" WHERE i.seller_id = ? AND i.status <> 'deleted' ORDER BY i.created_at DESC, i.id DESC", token.UID)
	if err != nil {
		internalError(w, "list my items", err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// POST /items(出品)
func createItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req createItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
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
	if msg := validateItem(&req, token.UID); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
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

	// AI のチェック: ng なら出品させない。review なら確認待ちにする
	mod := moderateListing(ctx, &req)
	if mod.Verdict == "ng" {
		writeError(w, http.StatusBadRequest, "出品できませんでした: "+mod.Reason)
		return
	}

	id := ulid.Make().String()
	_, err = db.ExecContext(ctx, `
INSERT INTO items (id, seller_id, title, description, category, subcategory, color, gender, price, size_label, item_condition, brand,
                   length_cm, width_cm, shoulder_cm, sleeve_cm,
                   inseam_cm, rise_cm, waist_min_cm, waist_max_cm, hip_cm, thigh_cm, hem_cm, image_url, status, moderation_note)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, token.UID, req.Title, req.Description, req.Category, req.Subcategory, req.Color, req.Gender, req.Price, req.SizeLabel, req.Condition, req.Brand,
		req.LengthCm, req.WidthCm, req.ShoulderCm, req.SleeveCm,
		req.InseamCm, req.RiseCm, req.WaistMinCm, req.WaistMaxCm, req.HipCm, req.ThighCm, req.HemCm, req.ImageURL,
		statusAfterModeration(mod), mod.Reason)
	if err != nil {
		internalError(w, "insert item", err)
		return
	}

	it, err := findItem(ctx, id)
	if err != nil {
		internalError(w, "find created item", err)
		return
	}
	writeJSON(w, http.StatusCreated, it)
}

// 入力のチェックと整理。問題があれば画面に出すメッセージを返す
func validateItem(req *createItemRequest, uid string) string {
	if n := utf8.RuneCountInString(req.Title); n < 1 || n > 100 {
		return "商品名は1〜100文字で入力してください"
	}
	if n := utf8.RuneCountInString(req.Description); n < 1 || n > 1000 {
		return "商品の説明は1〜1000文字で入力してください"
	}
	// tops / bottoms は小分類から決める
	req.Category = categoryOfSubcategory(req.Subcategory)
	if req.Category == "" {
		return "服の分類を選んでください"
	}
	if _, ok := colorLabels[req.Color]; !ok {
		return "服の色を選んでください"
	}
	if _, ok := genderLabels[req.Gender]; !ok {
		return "メンズ・レディース・男女兼用のどれかを選んでください"
	}
	if req.Price < 300 || req.Price > 9999999 {
		return "価格は300〜9,999,999円で入力してください"
	}
	if !validSizes[req.SizeLabel] {
		return "サイズを選んでください"
	}
	if _, ok := conditionLabels[req.Condition]; !ok {
		return "商品の状態を選んでください"
	}
	if req.Brand != nil && utf8.RuneCountInString(*req.Brand) > 50 {
		return "ブランドは50文字以内で入力してください"
	}

	// 種類に合わない実寸は使わない
	if req.Category == "tops" {
		req.InseamCm, req.RiseCm, req.WaistMinCm, req.WaistMaxCm, req.HipCm, req.ThighCm, req.HemCm = nil, nil, nil, nil, nil, nil, nil
	} else {
		req.LengthCm, req.WidthCm, req.ShoulderCm, req.SleeveCm = nil, nil, nil, nil
	}
	// ウエストが1つだけなら「最小」に入れる
	if req.WaistMinCm == nil && req.WaistMaxCm != nil {
		req.WaistMinCm, req.WaistMaxCm = req.WaistMaxCm, nil
	}
	for _, m := range []*int{req.LengthCm, req.WidthCm, req.ShoulderCm, req.SleeveCm,
		req.InseamCm, req.RiseCm, req.WaistMinCm, req.WaistMaxCm, req.HipCm, req.ThighCm, req.HemCm} {
		if m != nil && (*m < 1 || *m > 300) {
			return "実寸は1〜300cmで入力してください"
		}
	}
	if req.WaistMinCm != nil && req.WaistMaxCm != nil {
		if *req.WaistMaxCm < *req.WaistMinCm {
			return "ウエストは「小さいほう〜大きいほう」の順に入力してください"
		}
		if *req.WaistMaxCm == *req.WaistMinCm {
			req.WaistMaxCm = nil
		}
	}

	if !isOwnImageURL(req.ImageURL, uid) {
		return "商品の写真が正しくありません"
	}
	return ""
}

// 写真の URL が、Firebase Storage の「自分のフォルダ」のものか確かめる
func isOwnImageURL(u, uid string) bool {
	bucket := os.Getenv("FIREBASE_STORAGE_BUCKET")
	if bucket == "" {
		bucket = "uttc-c10-akito-hagiwara-ad132b.firebasestorage.app"
	}
	prefix := "https://firebasestorage.googleapis.com/v0/b/" + bucket + "/o/items%2F" + uid + "%2F"
	return strings.HasPrefix(u, prefix) && len(u) <= 1024
}
