package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"google.golang.org/genai"
)

type listingAssistRequest struct {
	Image    []byte `json:"image"`     // 出品する服の写真(base64 で届く。保存しない)
	ImageURL string `json:"image_url"` // 編集のとき: すでに出品している写真の URL(image がないときに使う)
}

// AI の出品の下書き
type ListingDraft struct {
	IsClothing  bool   `json:"is_clothing"` // 服の写真か
	Title       string `json:"title"`
	Description string `json:"description"`
	Category    string `json:"category"`    // tops / bottoms(小分類から Go で決める)
	Subcategory string `json:"subcategory"` // 小分類(catalog.go)
	Color       string `json:"color"`       // 色(catalog.go)
	Gender      string `json:"gender"`      // mens / womens / unisex
	Brand       string `json:"brand"`       // 分からなければ ""
	MarketAdvice
}

// AI の下書きを確かめて、前後の空白を取る(おかしければ false)
// 説明から「【状態】…」の行を消す(状態は選ぶ欄があるので、説明には書かない。AI が書いてしまったときの念のため)
func removeConditionLines(s string) string {
	var kept []string
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "【状態】") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}
func checkListingDraft(d *ListingDraft) bool {
	d.Title = strings.TrimSpace(d.Title)
	d.Description = removeConditionLines(d.Description)
	d.Brand = strings.TrimSpace(d.Brand)
	d.MarketReason = strings.TrimSpace(d.MarketReason)
	if n := utf8.RuneCountInString(d.Title); n < 1 || n > 40 {
		return false
	}
	if n := utf8.RuneCountInString(d.Description); n < 1 || n > 500 {
		return false
	}
	d.Category = categoryOfSubcategory(d.Subcategory)
	if d.Category == "" {
		return false
	}
	if _, ok := colorLabels[d.Color]; !ok {
		return false
	}
	if _, ok := genderLabels[d.Gender]; !ok {
		return false
	}
	if utf8.RuneCountInString(d.Brand) > 50 {
		return false
	}
	return validMarket(d.MarketAdvice)
}

// POST /listing-assist(写真から、商品名・説明・種類・ブランド・値段の目安を下書きする)
func listingAssistHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)

	var req listingAssistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "写真を読み取れませんでした")
		return
	}
	// 編集のときは、すでに出品している写真(自分のフォルダのものだけ)を Storage から取ってきて使う
	if len(req.Image) == 0 && req.ImageURL != "" {
		if !isOwnImageURL(req.ImageURL, token.UID) {
			writeError(w, http.StatusBadRequest, "自分の出品の写真だけ使えます")
			return
		}
		img, _, err := fetchItemImage(ctx, req.ImageURL)
		if err != nil {
			log.Printf("fail: fetch image for listing assist: %v", err)
			writeError(w, http.StatusBadGateway, "写真を読み込めませんでした。時間をおいてもう一度お試しください")
			return
		}
		req.Image = img
	}
	if len(req.Image) == 0 {
		writeError(w, http.StatusBadRequest, "写真を読み取れませんでした")
		return
	}
	imageType := http.DetectContentType(req.Image)
	if !tryOnImageTypes[imageType] {
		writeError(w, http.StatusBadRequest, "JPEG か PNG の写真を選んでください")
		return
	}

	// 値段の目安の手がかりに、このアプリの服の値段を DB から取り出して渡す
	recent, err := queryItems(ctx,
		itemSelect+" WHERE i.status IN ('on_sale', 'sold') ORDER BY i.created_at DESC, i.id DESC LIMIT 20")
	if err != nil {
		internalError(w, "list items for listing assist", err)
		return
	}
	var lines []string
	for _, it := range recent {
		state := "販売中"
		if it.Status == "sold" {
			state = "売り切れ"
		}
		lines = append(lines, fmt.Sprintf("- %s %s", describeItem(it), state))
	}
	if len(lines) == 0 {
		lines = append(lines, "- (なし)")
	}

	parts := []*genai.Part{
		genai.NewPartFromText("【出品する服の写真】"),
		genai.NewPartFromBytes(req.Image, imageType),
		genai.NewPartFromText("【このアプリの服と値段】\n" + strings.Join(lines, "\n")),
		genai.NewPartFromText(`あなたは古着のフリマに詳しいアドバイザーです。写真の服を出品するための下書きを作ってください。
- is_clothing: 写真が服(トップス・アウター・パンツ・スカート)なら true。服でない・人が写っていて服が分からない・不適切な写真なら false
- title: 商品名(25文字以内)。色と服の種類が分かる名前に。「美品」など写真で確かめられない言葉は入れない
- description: 商品の説明(250文字以内、です・ます調)。写真から分かる色・形・素材感・合わせ方を書く。商品の状態(着用回数・汚れ・傷)は別の欄で選ぶので、説明には書かない。写真から分からないこと(素材の名前・サイズ)は断定しない
- subcategory: 服の分類。次の中から1つ選び、英語の値だけを書く: ` + subcategoryChoices() + `
- color: いちばん広く使われている色。次の中から1つ選び、英語の値だけを書く(柄物や3色以上なら multi): ` + colorChoices() + `
- gender: 形やサイズ感から、"mens"(メンズ)・"womens"(レディース)・"unisex"(男女兼用)のどれか。はっきり分からなければ "unisex"
- brand: タグやロゴから読み取れたブランド名。分からなければ ""
- market_low・market_high: 古着として売れそうな値段の幅(円・整数)。【このアプリの服と値段】も参考にする
- market_reason: 値段の根拠(80文字以内)。言い切らず「〜と考えられます」のように書く

次の形の JSON だけを返してください。
{"is_clothing":true,"title":"商品名","description":"説明","subcategory":"knit","color":"black","gender":"unisex","brand":"","market_low":3000,"market_high":4000,"market_reason":"根拠"}`),
	}

	var d ListingDraft
	if err := generateJSON(ctx, parts, &d); err != nil {
		writeAIError(w, "listing assist", err)
		return
	}
	if !d.IsClothing {
		writeError(w, http.StatusBadRequest, "服の写真に見えませんでした。服全体が写った写真を選んでください")
		return
	}
	if !checkListingDraft(&d) {
		writeAIError(w, "listing assist", fmt.Errorf("invalid listing draft: %+v", d))
		return
	}
	log.Printf("listing assist ok: user=%s subcategory=%s color=%s gender=%s", token.UID, d.Subcategory, d.Color, d.Gender)
	writeJSON(w, http.StatusOK, d)
}
