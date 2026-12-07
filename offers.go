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
	"google.golang.org/genai"
)

// 値下げのお願い
type Offer struct {
	ID           string    `json:"id"`
	ItemID       string    `json:"item_id"`
	ItemTitle    string    `json:"item_title"`
	ItemImageURL string    `json:"item_image_url"`
	ItemPrice    int       `json:"item_price"` // 今の値段
	SellerID     string    `json:"seller_id"`
	BuyerID      string    `json:"buyer_id"`
	BuyerName    string    `json:"buyer_name"`
	Price        int       `json:"price"` // お願いした値段
	Message      string    `json:"message"`
	Status       string    `json:"status"` // pending(返事待ち) / accepted / declined / canceled
	Reply        *string   `json:"reply"`  // 出品者の返事
	CreatedAt    time.Time `json:"created_at"`
}

const offerSelect = `
SELECT o.id, o.item_id, i.title, i.image_url, i.price, i.seller_id, o.buyer_id, u.name,
       o.price, o.message, o.status, o.reply, o.created_at
FROM offers o
JOIN items i ON i.id = o.item_id
JOIN users u ON u.id = o.buyer_id`

func scanOffer(s rowScanner) (Offer, error) {
	var o Offer
	err := s.Scan(&o.ID, &o.ItemID, &o.ItemTitle, &o.ItemImageURL, &o.ItemPrice, &o.SellerID, &o.BuyerID, &o.BuyerName,
		&o.Price, &o.Message, &o.Status, &o.Reply, &o.CreatedAt)
	return o, err
}

func queryOffers(ctx context.Context, query string, args ...any) ([]Offer, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	offers := []Offer{}
	for rows.Next() {
		o, err := scanOffer(rows)
		if err != nil {
			return nil, err
		}
		offers = append(offers, o)
	}
	return offers, rows.Err()
}

func findOffer(ctx context.Context, id string) (Offer, error) {
	return scanOffer(db.QueryRowContext(ctx, offerSelect+" WHERE o.id = ?", id))
}

// 「¥6,000」のように書く
func formatYen(n int) string {
	s := fmt.Sprint(n)
	var b strings.Builder
	for i, ch := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(ch)
	}
	return "¥" + b.String()
}

// お願いできるいちばん安い値段(元の値段の半分。ただし出品できる最低の300円より下にはしない)
func minOfferPrice(itemPrice int) int {
	lowest := (itemPrice + 1) / 2
	if lowest < 300 {
		lowest = 300
	}
	return lowest
}

// お願いの金額を確かめる。問題があれば画面に出すメッセージを返す
func validateOfferPrice(itemPrice, price int) string {
	if price >= itemPrice {
		return "今の値段より安い金額にしてください"
	}
	if lowest := minOfferPrice(itemPrice); price < lowest {
		return fmt.Sprintf("値下げのお願いは%s以上にしてください(元の値段の半分まで)", formatYen(lowest))
	}
	return ""
}

// 「値下げのお願い」が変わったことを WebSocket で知らせる
type offerEvent struct {
	Type   string `json:"type"` // "offer"
	ItemID string `json:"item_id"`
	Offer  Offer  `json:"offer"`
}

func notifyOffer(to string, o Offer) {
	hub.sendTo(to, offerEvent{Type: "offer", ItemID: o.ItemID, Offer: o})
}

type createOfferRequest struct {
	Price   int    `json:"price"`
	Message string `json:"message"`
}

// POST /items/{id}/offers(値下げをお願いする)
func createOfferHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

	var req createOfferRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	if n := utf8.RuneCountInString(req.Message); n < 1 || n > 500 {
		writeError(w, http.StatusBadRequest, "メッセージは1〜500文字で入力してください")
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

	it, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for offer", err)
		return
	}
	if it.SellerID == token.UID {
		writeError(w, http.StatusBadRequest, "自分の出品には値下げをお願いできません")
		return
	}
	if it.Status != "on_sale" {
		writeError(w, http.StatusBadRequest, "この商品は売り切れです")
		return
	}
	if msg := validateOfferPrice(it.Price, req.Price); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// 1人1件まで(返事待ち・受け入れ済みのお願いがあれば、新しく送れない)
	var status string
	err = db.QueryRowContext(ctx,
		"SELECT status FROM offers WHERE item_id = ? AND buyer_id = ? AND status IN ('pending', 'accepted') LIMIT 1",
		it.ID, token.UID).Scan(&status)
	if err == nil {
		if status == "accepted" {
			writeError(w, http.StatusConflict, "値下げはすでに受け入れられています")
		} else {
			writeError(w, http.StatusConflict, "返事を待っているお願いがあります")
		}
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		internalError(w, "check offer", err)
		return
	}

	id := ulid.Make().String()
	if _, err := db.ExecContext(ctx,
		"INSERT INTO offers (id, item_id, buyer_id, price, message) VALUES (?, ?, ?, ?, ?)",
		id, it.ID, token.UID, req.Price, req.Message); err != nil {
		internalError(w, "insert offer", err)
		return
	}
	o, err := findOffer(ctx, id)
	if err != nil {
		internalError(w, "find created offer", err)
		return
	}
	notifyOffer(o.SellerID, o)
	if err := createNotification(ctx, o.SellerID, "offer", o.ItemID,
		fmt.Sprintf("「%s」に %s の値下げのお願いが届きました", o.ItemTitle, formatYen(o.Price))); err != nil {
		log.Printf("fail: notify offer: %v", err)
	}
	writeJSON(w, http.StatusCreated, o)
}

// GET /items/{id}/offers(出品者は届いたお願い全部、それ以外の人は自分のお願いだけ)
func listItemOffersHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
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

	var offers []Offer
	if sellerID == token.UID {
		// 返事待ちを先に、そのあと新しい順
		offers, err = queryOffers(ctx,
			offerSelect+" WHERE o.item_id = ? ORDER BY (o.status = 'pending') DESC, o.id DESC LIMIT 50", itemID)
	} else {
		offers, err = queryOffers(ctx,
			offerSelect+" WHERE o.item_id = ? AND o.buyer_id = ? ORDER BY o.id DESC LIMIT 20", itemID, token.UID)
	}
	if err != nil {
		internalError(w, "list offers", err)
		return
	}
	writeJSON(w, http.StatusOK, offers)
}

// GET /me/offers(自分の出品に届いた、返事待ちのお願い)
func listReceivedOffersHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	offers, err := queryOffers(r.Context(),
		offerSelect+" WHERE i.seller_id = ? AND o.status = 'pending' ORDER BY o.id DESC LIMIT 50", token.UID)
	if err != nil {
		internalError(w, "list received offers", err)
		return
	}
	writeJSON(w, http.StatusOK, offers)
}

type respondOfferRequest struct {
	Reply string `json:"reply"`
}

// POST /offers/{id}/accept・/offers/{id}/decline(出品者が返事をする)
func respondOfferHandler(accept bool) func(http.ResponseWriter, *http.Request, *auth.Token) {
	return func(w http.ResponseWriter, r *http.Request, token *auth.Token) {
		ctx := r.Context()
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)

		var req respondOfferRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
			return
		}
		reply := strings.TrimSpace(req.Reply)
		if utf8.RuneCountInString(reply) > 500 {
			writeError(w, http.StatusBadRequest, "返事は500文字以内で入力してください")
			return
		}

		o, err := findOffer(ctx, r.PathValue("id"))
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "お願いが見つかりません")
			return
		}
		if err != nil {
			internalError(w, "find offer", err)
			return
		}
		if o.SellerID != token.UID {
			writeError(w, http.StatusForbidden, "この商品の出品者だけが返事できます")
			return
		}
		status := "declined"
		if accept {
			status = "accepted"
			it, err := findItem(ctx, o.ItemID)
			if err != nil {
				internalError(w, "find item for accept", err)
				return
			}
			if it.Status != "on_sale" {
				writeError(w, http.StatusBadRequest, "この商品はもう売り切れです")
				return
			}
		}

		var replyArg any
		if reply != "" {
			replyArg = reply
		}
		// 返事待ちのときだけ変える(2回押されても、1回分だけ)
		res, err := db.ExecContext(ctx,
			"UPDATE offers SET status = ?, reply = ? WHERE id = ? AND status = 'pending'", status, replyArg, o.ID)
		if err != nil {
			internalError(w, "update offer", err)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			writeError(w, http.StatusConflict, "このお願いには、もう返事をしています")
			return
		}
		o, err = findOffer(ctx, o.ID)
		if err != nil {
			internalError(w, "find updated offer", err)
			return
		}
		notifyOffer(o.BuyerID, o)
		if err := createNotification(ctx, o.BuyerID, "offer_"+o.Status, o.ItemID, offerReplyBody(o)); err != nil {
			log.Printf("fail: notify offer reply: %v", err)
		}
		writeJSON(w, http.StatusOK, o)
	}
}

// 値下げのお願いに返事が来たときの、お知らせの文
func offerReplyBody(o Offer) string {
	if o.Status == "accepted" {
		return fmt.Sprintf("値下げのお願いが受け入れられました。「%s」を %s で買えます", o.ItemTitle, formatYen(o.Price))
	}
	return fmt.Sprintf("「%s」の値下げのお願い(%s)は見送られました", o.ItemTitle, formatYen(o.Price))
}

// POST /offers/{id}/cancel(お願いした人が取り消す)
func cancelOfferHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	o, err := findOffer(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "お願いが見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find offer", err)
		return
	}
	if o.BuyerID != token.UID {
		writeError(w, http.StatusForbidden, "お願いした人だけが取り消せます")
		return
	}
	res, err := db.ExecContext(ctx, "UPDATE offers SET status = 'canceled' WHERE id = ? AND status = 'pending'", o.ID)
	if err != nil {
		internalError(w, "cancel offer", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "このお願いには、もう返事が来ています")
		return
	}
	o.Status = "canceled"
	notifyOffer(o.SellerID, o)
	writeJSON(w, http.StatusOK, o)
}

// 受け入れられた値下げの値段(商品 ID → 値段)。カートで使う
func acceptedOfferPrices(ctx context.Context, buyerID string) (map[string]int, error) {
	rows, err := db.QueryContext(ctx,
		"SELECT item_id, MIN(price) FROM offers WHERE buyer_id = ? AND status = 'accepted' GROUP BY item_id", buyerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices := map[string]int{}
	for rows.Next() {
		var id string
		var p int
		if err := rows.Scan(&id, &p); err != nil {
			return nil, err
		}
		prices[id] = p
	}
	return prices, rows.Err()
}

// ---------- AI の手伝い(結果は保存しない) ----------

// 相場の目安
type MarketAdvice struct {
	MarketLow    int    `json:"market_low"`
	MarketHigh   int    `json:"market_high"`
	MarketReason string `json:"market_reason"`
}

// 買う側: 相場と、お願いの文の下書き
type buyerAssist struct {
	MarketAdvice
	Draft string `json:"draft"`
}

// 売る側: 相場と、受けるかの目安と、返事の下書き
type sellerAssist struct {
	MarketAdvice
	Recommendation string `json:"recommendation"` // accept か decline
	Reply          string `json:"reply"`
}

// AI の相場の答えを確かめる
func validMarket(m MarketAdvice) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(m.MarketReason))
	return m.MarketLow >= 300 && m.MarketHigh <= 9999999 && m.MarketLow <= m.MarketHigh && n >= 1 && n <= 150
}

func validText(s string, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(s))
	return n >= 1 && n <= max
}

// 相場を考えるための材料(このアプリの、同じ種類の服の値段)を DB から取り出して、AI に渡す形にする
func marketParts(ctx context.Context, it Item) ([]*genai.Part, error) {
	similar, err := queryItems(ctx,
		itemSelect+" WHERE i.category = ? AND i.id <> ? ORDER BY i.created_at DESC, i.id DESC LIMIT 15", it.Category, it.ID)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, s := range similar {
		state := "販売中"
		if s.Status == "sold" {
			state = "売り切れ"
		}
		lines = append(lines, fmt.Sprintf("- %s %s", describeItem(s), state))
	}
	if len(lines) == 0 {
		lines = append(lines, "- (なし)")
	}

	parts := []*genai.Part{genai.NewPartFromText("【この服】" + describeItem(it) + "\n説明: " + it.Description)}
	if data, typ, err := loadItemImage(ctx, it); err == nil {
		parts = append(parts, genai.NewPartFromBytes(data, typ))
	}
	parts = append(parts, genai.NewPartFromText("【このアプリの、同じ種類の服】\n"+strings.Join(lines, "\n")))
	return parts, nil
}

const marketRule = `相場は、写真から分かる状態・ブランド・サイズ表記と、【このアプリの、同じ種類の服】の値段を手がかりに、古着として売れそうな値段の幅を考えてください。
market_low と market_high は円(整数)、market_reason は根拠を日本語で1〜2文(80文字以内)。言い切らず「〜と考えられます」のように書いてください。`

type offerAssistRequest struct {
	Price int `json:"price"`
}

// POST /items/{id}/offer-assist(買う側: 相場と、お願いの文の下書き)
func offerAssistHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req offerAssistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	it, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for offer assist", err)
		return
	}
	if msg := validateOfferPrice(it.Price, req.Price); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	parts, err := marketParts(ctx, it)
	if err != nil {
		internalError(w, "market parts", err)
		return
	}
	parts = append(parts, genai.NewPartFromText(fmt.Sprintf(`あなたはフリマに詳しいアドバイザーです。買いたい人が、この服(今の値段 %s)を %s に値下げしてほしいと考えています。
%s
draft は、出品者に送る値下げのお願いの文です。丁寧で、相手が気持ちよく考えられる日本語で、です・ます調の3文以内(150文字以内)。金額 %s をはっきり書き、無理なら断ってもよいことも添えてください。

次の形の JSON だけを返してください。
{"market_low":4000,"market_high":5000,"market_reason":"根拠","draft":"お願いの文"}`,
		formatYen(it.Price), formatYen(req.Price), marketRule, formatYen(req.Price))))

	var out buyerAssist
	if err := generateJSON(ctx, parts, &out); err != nil {
		writeAIError(w, "offer assist", err)
		return
	}
	out.MarketReason = strings.TrimSpace(out.MarketReason)
	out.Draft = strings.TrimSpace(out.Draft)
	if !validMarket(out.MarketAdvice) || !validText(out.Draft, 300) {
		writeAIError(w, "offer assist", fmt.Errorf("invalid offer assist: %+v", out))
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// POST /offers/{id}/assist(売る側: 相場と、受けるかの目安と、返事の下書き)
func offerReplyAssistHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	o, err := findOffer(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "お願いが見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find offer", err)
		return
	}
	if o.SellerID != token.UID {
		writeError(w, http.StatusForbidden, "この商品の出品者だけが使えます")
		return
	}
	it, err := findItem(ctx, o.ItemID)
	if err != nil {
		internalError(w, "find item for reply assist", err)
		return
	}

	parts, err := marketParts(ctx, it)
	if err != nil {
		internalError(w, "market parts", err)
		return
	}
	parts = append(parts, genai.NewPartFromText(fmt.Sprintf(`あなたはフリマに詳しいアドバイザーです。この服の出品者に、%s さんから値下げのお願いが届きました。
今の値段: %s / お願いの値段: %s
お願いの文: 「%s」
%s
recommendation は、相場から見て受けてもよさそうなら "accept"、安すぎるなら "decline"。
reply は、その目安に合わせた出品者の返事の下書きです。丁寧な日本語で、です・ます調の3文以内(150文字以内)。decline のときは、相場から見て受けられそうな金額を1つ提案してください。最後に決めるのは出品者です。

次の形の JSON だけを返してください。
{"market_low":4000,"market_high":5000,"market_reason":"根拠","recommendation":"accept","reply":"返事の文"}`,
		o.BuyerName, formatYen(it.Price), formatYen(o.Price), o.Message, marketRule)))

	var out sellerAssist
	if err := generateJSON(ctx, parts, &out); err != nil {
		writeAIError(w, "offer reply assist", err)
		return
	}
	out.MarketReason = strings.TrimSpace(out.MarketReason)
	out.Reply = strings.TrimSpace(out.Reply)
	if !validMarket(out.MarketAdvice) || !validText(out.Reply, 300) ||
		(out.Recommendation != "accept" && out.Recommendation != "decline") {
		writeAIError(w, "offer reply assist", fmt.Errorf("invalid reply assist: %+v", out))
		return
	}
	log.Printf("offer assist ok: user=%s offer=%s recommendation=%s", token.UID, o.ID, out.Recommendation)
	writeJSON(w, http.StatusOK, out)
}
