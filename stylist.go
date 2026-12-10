package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"google.golang.org/genai"
)

// AI スタイリスト: 「どんな服がほしいか」と予算を伝えると、販売中の服から全身コーデを2つ組む。
// 商品の詳細から開く「AI のコーデ提案」(outfits.go)と違い、最初の1着も AI が選ぶ。結果は保存しない。

// 予算として受け付ける上限(円)
const maxStylistBudget = 1000000

type stylistRequest struct {
	Request string `json:"request"` // どんな服がほしいか(例: 大学に着ていくきれいめな服)
	Budget  int    `json:"budget"`  // コーデ全体の予算(円)。0 なら指定なし
	Gender  string `json:"gender"`  // mens / womens / ""(どちらでも)
}

type StylistOutfit struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
	Items  []Item `json:"items"` // 2〜3着(上に着る服 → ボトムス → アウターの順とは限らない)
	Total  int    `json:"total"` // 合計金額
}

type stylistResponse struct {
	Outfits []StylistOutfit `json:"outfits"`
}

func checkStylistRequest(req *stylistRequest) string {
	req.Request = strings.TrimSpace(req.Request)
	if n := utf8.RuneCountInString(req.Request); n < 1 || n > 200 {
		return "どんな服がほしいかを1〜200文字で入力してください"
	}
	if req.Budget < 0 || req.Budget > maxStylistBudget {
		return "予算の指定が正しくありません"
	}
	if req.Gender != "" && req.Gender != "mens" && req.Gender != "womens" {
		return "メンズ・レディースの指定が正しくありません"
	}
	return ""
}

// AI の答えをそのまま信じず、確かめてから商品につなげる。
// おかしいもの(ない番号・重複・着数・上に着る服がない・ボトムス2着・予算オーバー・同じ組み合わせ・長すぎる文)は捨てる
func pickStylistOutfits(raw []rawOutfit, cands []Item, budget int) []StylistOutfit {
	result := []StylistOutfit{}
	seen := map[string]bool{}
	for _, r := range raw {
		title := strings.TrimSpace(r.Title)
		reason := strings.TrimSpace(r.Reason)
		if title == "" || utf8.RuneCountInString(title) > 20 || reason == "" || utf8.RuneCountInString(reason) > 150 {
			continue
		}
		if len(r.Numbers) < 2 || len(r.Numbers) > 3 { // 試着の画面で一度に着せられるのは3着まで
			continue
		}
		used := map[int]bool{}
		var items []Item
		ok := true
		bottoms, upper, onepiece, total := 0, 0, 0, 0
		for _, n := range r.Numbers {
			if n < 1 || n > len(cands) || used[n] {
				ok = false
				break
			}
			used[n] = true
			it := cands[n-1]
			switch groupOfItem(it) {
			case "pants", "skirt":
				bottoms++
			case "tops":
				upper++
			case "onepiece":
				onepiece++
			}
			total += it.Price
			items = append(items, it)
		}
		// 全身になっているか: 「トップス + ボトムス」か「ワンピース」。ボトムスは1着まで
		if !ok || bottoms > 1 || (onepiece == 0 && (upper == 0 || bottoms == 0)) {
			continue
		}
		if budget > 0 && total > budget {
			continue
		}
		nums := append([]int(nil), r.Numbers...)
		sort.Ints(nums)
		key := fmt.Sprint(nums)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, StylistOutfit{Title: title, Reason: reason, Items: items, Total: total})
		if len(result) == 2 {
			break
		}
	}
	return result
}

// 服が入る大分類(古い服で小分類がなければ、トップス/パンツに入れる)
func groupOfItem(it Item) string {
	if s, ok := subcategoryByID[it.Subcategory]; ok {
		return s.Group
	}
	if it.Category == "bottoms" {
		return "pants"
	}
	return "tops"
}

// POST /ai-stylist
func stylistHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req stylistRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if msg := checkStylistRequest(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}

	// ① 候補を DB から取り出す(販売中・自分の出品以外・予算以内・メンズ/レディース。新しい順)
	query := itemSelect + " WHERE i.status = 'on_sale' AND i.seller_id <> ?"
	args := []any{token.UID}
	if req.Budget > 0 {
		query += " AND i.price <= ?"
		args = append(args, req.Budget)
	}
	if req.Gender != "" {
		query += " AND i.gender IN (?, 'unisex')" // 男女兼用の服は、どちらでも出す
		args = append(args, req.Gender)
	}
	query += fmt.Sprintf(" ORDER BY i.created_at DESC, i.id DESC LIMIT %d", maxOutfitCandidates)
	cands, err := queryItems(ctx, query, args...)
	if err != nil {
		internalError(w, "list stylist candidates", err)
		return
	}
	if len(cands) < 2 {
		writeError(w, http.StatusBadRequest, "条件に合う服が足りません。予算や条件を変えてみてください")
		return
	}

	// ② 写真と説明を並べて、AI に渡す
	images := loadItemImages(ctx, withImages(cands))
	parts := []*genai.Part{genai.NewPartFromText("【候補】")}
	for i, c := range cands {
		parts = append(parts, genai.NewPartFromText(fmt.Sprintf("候補%d: %s", i+1, describeItem(c))))
		if i >= len(images) {
			continue // 写真を送らない候補は、説明だけ
		}
		if img := images[i]; img != nil {
			parts = append(parts, genai.NewPartFromBytes(img.data, img.typ))
		}
	}
	budgetText := "指定なし"
	if req.Budget > 0 {
		budgetText = fmt.Sprintf("合計 %d 円以内", req.Budget)
	}
	parts = append(parts, genai.NewPartFromText(fmt.Sprintf(`あなたはセレクトショップのスタイリストです。お客さまの希望に合う全身コーディネートを、【候補】の服だけで2つ組んでください。
お客さまの希望: %s
予算: %s
- 1つのコーデは2〜3着。候補の番号で答えてください
- 全身になるように、「トップス1着 + ボトムス(パンツかスカート)1着」を基本にし、必要ならアウターを1着足してください。ワンピースなら、ボトムスはなくてもかまいません
- ボトムスは1つのコーデに1着まで。予算があるときは、選んだ服の合計を予算以内にしてください
- 2つのコーデは、違う組み合わせ・違う雰囲気にしてください
- 写真を見て、色・素材感・シルエットのバランスで考えてください。写真がない候補は、説明から判断してください。写真から分からない素材などは断定しないでください
- title はコーデの名前(15文字以内)、reason はなぜ希望に合うか(です・ます調で80文字以内)

次の形の JSON だけを返してください。
{"outfits":[{"title":"コーデの名前","numbers":[2,5,9],"reason":"なぜ希望に合うか"}]}`, req.Request, budgetText)))

	// ③ AI の答えを確かめて返す
	var out struct {
		Outfits []rawOutfit `json:"outfits"`
	}
	if err := generateJSON(ctx, parts, &out); err != nil {
		writeAIError(w, "stylist", err)
		return
	}
	outfits := pickStylistOutfits(out.Outfits, cands, req.Budget)
	if len(outfits) == 0 {
		writeAIError(w, "stylist", fmt.Errorf("no valid outfit: %+v", out))
		return
	}
	log.Printf("stylist ok: user=%s budget=%d gender=%s candidates=%d outfits=%d",
		token.UID, req.Budget, req.Gender, len(cands), len(outfits))
	writeJSON(w, http.StatusOK, stylistResponse{Outfits: outfits})
}
