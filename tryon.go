package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"firebase.google.com/go/v4/auth"
	"google.golang.org/genai"
)

// 1着だけ着せるときの依頼文(11/28 にスタジオで試して、うまくいったもの)
const tryOnPrompt = `1枚目の人物が、2枚目の服を着ている写真を作ってください。
人物の顔、髪型、体型、ポーズ、背景は変えないでください。
服の色、柄、形は2枚目のとおりにしてください。`

// 2〜3着を組み合わせて着せるときの依頼文
const outfitPrompt = `1枚目の人物が、2〜%d枚目の服をすべて着ている写真を作ってください。
%s
トップスとボトムスは上下に着せてください。トップスが2枚以上あるときは、自然な重ね着にしてください(インナー → シャツ → アウターの順に外側へ。アウターや前開きの服がいちばん外側)。
人物の顔、髪型、体型、ポーズ、背景は変えないでください。
服の色、柄、形は、それぞれの写真のとおりにしてください。`

const maxExtraItems = 2

var tryOnImageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

type tryOnRequest struct {
	ItemID       string   `json:"item_id"`
	ExtraItemIDs []string `json:"extra_item_ids"` // 一緒に着る服(任意・2着まで)
	PersonImage  []byte   `json:"person_image"`   // base64 の文字列で届き、自動で []byte になる
}

type tryOnResponse struct {
	Image    []byte `json:"image"` // JSON では base64 の文字列になる
	MimeType string `json:"mime_type"`
}

func tryOnEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// Gemini の接続は、最初に AI が使われたときに作る
// (パソコンで認証の準備がなくても、AI 以外の機能は動くように)
var (
	genaiMu     sync.Mutex
	genaiClient *genai.Client
)

func getGenAIClient(ctx context.Context) (*genai.Client, error) {
	genaiMu.Lock()
	defer genaiMu.Unlock()
	if genaiClient != nil {
		return genaiClient, nil
	}
	c, err := genai.NewClient(ctx, &genai.ClientConfig{
		Backend:  genai.BackendVertexAI,
		Project:  tryOnEnv("GOOGLE_CLOUD_PROJECT", "uttc-c10-akito-hagiwara-ad132b"),
		Location: tryOnEnv("TRYON_LOCATION", "global"),
	})
	if err != nil {
		return nil, err
	}
	genaiClient = c
	return c, nil
}

var imageHTTPClient = &http.Client{Timeout: 20 * time.Second}

// 商品の写真を Firebase Storage から取ってくる
func fetchItemImage(ctx context.Context, url string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := imageHTTPClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 10<<20))
	if err != nil {
		return nil, "", err
	}
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !tryOnImageTypes[mt] {
		mt = http.DetectContentType(data)
	}
	return data, mt, nil
}

var errBadItemImage = errors.New("bad item image")

// 商品の写真が出品者のフォルダのものか確かめてから取ってくる(変な URL にアクセスしないため)
func loadItemImage(ctx context.Context, it Item) ([]byte, string, error) {
	if !isOwnImageURL(it.ImageURL, it.SellerID) {
		return nil, "", errBadItemImage
	}
	data, typ, err := fetchItemImage(ctx, it.ImageURL)
	if err != nil {
		return nil, "", err
	}
	if !tryOnImageTypes[typ] {
		return nil, "", errBadItemImage
	}
	return data, typ, nil
}

// POST /tryon(試着画像を作る。人物の写真も結果も保存しない)
func tryOnHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)

	var req tryOnRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "写真を読み取れませんでした")
		return
	}
	if len(req.PersonImage) == 0 {
		writeError(w, http.StatusBadRequest, "人物の写真を選んでください")
		return
	}
	personType := http.DetectContentType(req.PersonImage)
	if !tryOnImageTypes[personType] {
		writeError(w, http.StatusBadRequest, "JPEG か PNG の写真を選んでください")
		return
	}
	if len(req.ExtraItemIDs) > maxExtraItems {
		writeError(w, http.StatusBadRequest, "一緒に着る服は2着まで選べます")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 180*time.Second)
	defer cancel()

	// 試着する服
	item, err := findItem(ctx, req.ItemID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for tryon", err)
		return
	}
	itemImage, itemType, err := loadItemImage(ctx, item)
	if errors.Is(err, errBadItemImage) {
		writeError(w, http.StatusBadRequest, "この商品の写真は試着に使えません")
		return
	}
	if err != nil {
		internalError(w, "fetch item image", err)
		return
	}

	garments := []Item{item}
	images := [][]byte{itemImage}
	types := []string{itemType}
	seen := map[string]bool{item.ID: true}

	// 一緒に着る服(任意)
	for _, id := range req.ExtraItemIDs {
		if seen[id] {
			writeError(w, http.StatusBadRequest, "同じ服は組み合わせられません")
			return
		}
		seen[id] = true
		ex, err := findItem(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "組み合わせる服が見つかりません")
			return
		}
		if err != nil {
			internalError(w, "find extra item for tryon", err)
			return
		}
		if ex.Status != "on_sale" {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("「%s」は売り切れなので組み合わせられません", ex.Title))
			return
		}
		img, typ, err := loadItemImage(ctx, ex)
		if errors.Is(err, errBadItemImage) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("「%s」の写真は試着に使えません", ex.Title))
			return
		}
		if err != nil {
			internalError(w, "fetch extra item image", err)
			return
		}
		garments = append(garments, ex)
		images = append(images, img)
		types = append(types, typ)
	}

	bottoms := 0
	for _, g := range garments {
		if g.Category == "bottoms" {
			bottoms++
		}
	}
	if bottoms > 1 {
		writeError(w, http.StatusBadRequest, "ボトムスは1着だけ選んでください")
		return
	}

	client, err := getGenAIClient(ctx)
	if err != nil {
		log.Printf("fail: genai client: %v", err)
		writeError(w, http.StatusServiceUnavailable, "AI 試着の準備ができていません")
		return
	}

	parts := []*genai.Part{genai.NewPartFromBytes(req.PersonImage, personType)}
	for i := range garments {
		parts = append(parts, genai.NewPartFromBytes(images[i], types[i]))
	}
	prompt := tryOnPrompt
	if len(garments) > 1 {
		lines := make([]string, len(garments))
		for i, g := range garments {
			lines[i] = fmt.Sprintf("%d枚目: 「%s」(%s)", i+2, g.Title, categoryLabels[g.Category])
		}
		prompt = fmt.Sprintf(outfitPrompt, len(garments)+1, strings.Join(lines, "\n"))
	}
	parts = append(parts, genai.NewPartFromText(prompt))

	start := time.Now()
	resp, err := client.Models.GenerateContent(ctx, tryOnEnv("TRYON_MODEL", "gemini-nano-banana-2.1"),
		[]*genai.Content{genai.NewContentFromParts(parts, genai.RoleUser)},
		&genai.GenerateContentConfig{ResponseModalities: []string{"TEXT", "IMAGE"}})
	if err != nil {
		log.Printf("fail: tryon generate: %v", err)
		writeError(w, http.StatusBadGateway, "画像の作成に失敗しました。時間をおいてもう一度お試しください")
		return
	}

	// 写真の中身はログに出さない(かかった時間だけ残す)
	var texts []string
	for _, cand := range resp.Candidates {
		if cand.Content == nil {
			continue
		}
		for _, part := range cand.Content.Parts {
			if part.InlineData != nil && len(part.InlineData.Data) > 0 {
				log.Printf("tryon ok: user=%s item=%s extras=%s %s", token.UID, item.ID,
					strings.Join(req.ExtraItemIDs, ","), time.Since(start).Round(time.Millisecond))
				writeJSON(w, http.StatusOK, tryOnResponse{Image: part.InlineData.Data, MimeType: part.InlineData.MIMEType})
				return
			}
			if part.Text != "" {
				texts = append(texts, part.Text)
			}
		}
	}
	log.Printf("fail: tryon no image: %s", strings.Join(texts, " "))
	writeError(w, http.StatusUnprocessableEntity, "画像を作れませんでした。別の写真で試してください")
}
