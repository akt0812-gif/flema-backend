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

// 11/28 にスタジオで試して、うまくいった依頼文
const tryOnPrompt = `1枚目の人物が、2枚目の服を着ている写真を作ってください。
人物の顔、髪型、体型、ポーズ、背景は変えないでください。
服の色、柄、形は2枚目のとおりにしてください。`

var tryOnImageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true}

type tryOnRequest struct {
	ItemID      string `json:"item_id"`
	PersonImage []byte `json:"person_image"` // base64 の文字列で届き、自動で []byte になる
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

// Gemini の接続は、最初に試着が使われたときに作る
// (パソコンで認証の準備がなくても、試着以外の機能は動くように)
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

	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()

	item, err := findItem(ctx, req.ItemID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for tryon", err)
		return
	}
	// 商品の写真が、出品者のフォルダのものか確かめてから取りに行く(変な URL にアクセスしないため)
	if !isOwnImageURL(item.ImageURL, item.SellerID) {
		writeError(w, http.StatusBadRequest, "この商品の写真は試着に使えません")
		return
	}
	itemImage, itemType, err := fetchItemImage(ctx, item.ImageURL)
	if err != nil {
		internalError(w, "fetch item image", err)
		return
	}
	if !tryOnImageTypes[itemType] {
		writeError(w, http.StatusBadRequest, "この商品の写真は試着に使えません")
		return
	}

	client, err := getGenAIClient(ctx)
	if err != nil {
		log.Printf("fail: genai client: %v", err)
		writeError(w, http.StatusServiceUnavailable, "AI 試着の準備ができていません")
		return
	}

	contents := []*genai.Content{
		genai.NewContentFromParts([]*genai.Part{
			genai.NewPartFromBytes(req.PersonImage, personType),
			genai.NewPartFromBytes(itemImage, itemType),
			genai.NewPartFromText(tryOnPrompt),
		}, genai.RoleUser),
	}

	start := time.Now()
	resp, err := client.Models.GenerateContent(ctx, tryOnEnv("TRYON_MODEL", "gemini-nano-banana-2.1"), contents,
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
				log.Printf("tryon ok: user=%s item=%s %s", token.UID, item.ID, time.Since(start).Round(time.Millisecond))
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
