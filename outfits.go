package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
	"google.golang.org/genai"
)

// 好み(style)と、AI に伝える言葉
var outfitStyles = map[string]string{
	"auto":   "おまかせ(この服がいちばん生きる方向で、2つは違う雰囲気にする)",
	"clean":  "きれいめ(シャツ・スラックス・ジャケットなど、上品で大人っぽく)",
	"casual": "カジュアル(リラックス感があり、普段使いしやすい)",
}

// AI に見せる候補の数(写真を送るのは、そのうち新しい maxCandidateImages 着まで)
const maxOutfitCandidates = 80

type outfitRequest struct {
	Style string `json:"style"`
}

type OutfitSuggestion struct {
	Title  string `json:"title"`
	Reason string `json:"reason"`
	Items  []Item `json:"items"` // 一緒に着る服(1〜2着)
}

type outfitResponse struct {
	Suggestions []OutfitSuggestion `json:"suggestions"`
}

// AI から返ってくる1つのコーデ(服は候補の番号で受け取る)
type rawOutfit struct {
	Title   string `json:"title"`
	Numbers []int  `json:"numbers"`
	Reason  string `json:"reason"`
}

// AI の答えをそのまま信じず、確かめてから商品につなげる。
// おかしいもの(ない番号・重複・ボトムス2着・同じ組み合わせ・長すぎる文)は捨てる
func pickOutfits(raw []rawOutfit, base Item, cands []Item) []OutfitSuggestion {
	result := []OutfitSuggestion{}
	seen := map[string]bool{}
	for _, r := range raw {
		title := strings.TrimSpace(r.Title)
		reason := strings.TrimSpace(r.Reason)
		if title == "" || utf8.RuneCountInString(title) > 20 || reason == "" || utf8.RuneCountInString(reason) > 150 {
			continue
		}
		if len(r.Numbers) < 1 || len(r.Numbers) > maxExtraItems {
			continue
		}
		bottoms := 0
		if base.Category == "bottoms" {
			bottoms++
		}
		used := map[int]bool{}
		var items []Item
		ok := true
		for _, n := range r.Numbers {
			if n < 1 || n > len(cands) || used[n] {
				ok = false
				break
			}
			used[n] = true
			if cands[n-1].Category == "bottoms" {
				bottoms++
			}
			items = append(items, cands[n-1])
		}
		if !ok || bottoms > 1 {
			continue
		}
		nums := append([]int(nil), r.Numbers...)
		sort.Ints(nums)
		key := fmt.Sprint(nums)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, OutfitSuggestion{Title: title, Reason: reason, Items: items})
		if len(result) == 2 {
			break
		}
	}
	return result
}

type fetchedImage struct {
	data []byte
	typ  string
}

// 商品の写真をまとめて取ってくる(1枚ずつ待たずに、同時に取りに行く)。取れなかった写真は nil
func loadItemImages(ctx context.Context, items []Item) []*fetchedImage {
	out := make([]*fetchedImage, len(items))
	var wg sync.WaitGroup
	for i, it := range items {
		wg.Add(1)
		go func(i int, it Item) {
			defer wg.Done()
			data, typ, err := loadItemImage(ctx, it)
			if err != nil {
				return
			}
			out[i] = &fetchedImage{data: data, typ: typ}
		}(i, it)
	}
	wg.Wait()
	return out
}

func describeItem(it Item) string {
	brand := ""
	if it.Brand != nil {
		brand = " / " + *it.Brand
	}
	color := ""
	if l, ok := colorLabels[it.Color]; ok {
		color = " / " + l
	}
	gender := ""
	if l, ok := genderLabels[it.Gender]; ok {
		gender = l + " "
	}
	cond := ""
	if l, ok := conditionLabels[it.Condition]; ok {
		cond = " / " + l
	}
	return fmt.Sprintf("「%s」(%s%s%s / サイズ %s%s / ¥%d%s)", it.Title, gender, subcategoryLabel(it), color, it.SizeLabel, cond, it.Price, brand)
}

// POST /items/{id}/outfits(この服に合うコーデを、販売中の服から AI が2つ提案する。結果は保存しない)
func outfitSuggestHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req outfitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if req.Style == "" {
		req.Style = "auto"
	}
	styleText, ok := outfitStyles[req.Style]
	if !ok {
		writeError(w, http.StatusBadRequest, "好みを選んでください")
		return
	}

	base, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for outfit", err)
		return
	}

	// ① 候補を DB から取り出す(販売中・この服以外・自分の出品以外。新しい順)
	cands, err := queryItems(ctx,
		itemSelect+" WHERE i.status = 'on_sale' AND i.id <> ? AND i.seller_id <> ? ORDER BY i.created_at DESC, i.id DESC"+
			fmt.Sprintf(" LIMIT %d", maxOutfitCandidates),
		base.ID, token.UID)
	if err != nil {
		internalError(w, "list outfit candidates", err)
		return
	}
	if len(cands) == 0 {
		writeError(w, http.StatusBadRequest, "組み合わせられる服が、まだありません")
		return
	}

	// ② 写真と説明を並べて、AI に渡す
	images := loadItemImages(ctx, append([]Item{base}, withImages(cands)...))
	parts := []*genai.Part{genai.NewPartFromText("【この服】" + describeItem(base))}
	if images[0] != nil {
		parts = append(parts, genai.NewPartFromBytes(images[0].data, images[0].typ))
	}
	parts = append(parts, genai.NewPartFromText("【候補】"))
	for i, c := range cands {
		parts = append(parts, genai.NewPartFromText(fmt.Sprintf("候補%d: %s", i+1, describeItem(c))))
		if i+1 >= len(images) {
			continue // 写真を送らない候補は、説明だけ
		}
		if img := images[i+1]; img != nil {
			parts = append(parts, genai.NewPartFromBytes(img.data, img.typ))
		}
	}
	parts = append(parts, genai.NewPartFromText(fmt.Sprintf(`あなたはセレクトショップのスタイリストです。【この服】に合わせる服を【候補】から選び、コーディネートを2つ提案してください。
好み: %s
- 1つのコーデで選ぶ服は1〜2着。候補の番号で答えてください
- ボトムスは全体で1着まで(【この服】がボトムスなら、候補からボトムスは選ばない)
- 2つのコーデは、違う組み合わせ・違う雰囲気にしてください
- 写真を見て、色・素材感・シルエットのバランスで考えてください。写真がない候補は、説明から判断してください。写真から分からない素材などは断定しないでください
- title はコーデの名前(15文字以内)、reason はなぜ合うか(です・ます調で80文字以内)

次の形の JSON だけを返してください。
{"outfits":[{"title":"コーデの名前","numbers":[1,3],"reason":"なぜ合うか"}]}`, styleText)))

	// ③ AI の答えを確かめて返す
	var out struct {
		Outfits []rawOutfit `json:"outfits"`
	}
	if err := generateJSON(ctx, parts, &out); err != nil {
		writeAIError(w, "outfit suggest", err)
		return
	}
	suggestions := pickOutfits(out.Outfits, base, cands)
	if len(suggestions) == 0 {
		writeAIError(w, "outfit suggest", fmt.Errorf("no valid outfit: %+v", out))
		return
	}
	log.Printf("outfit ok: user=%s item=%s style=%s candidates=%d suggestions=%d",
		token.UID, base.ID, req.Style, len(cands), len(suggestions))
	writeJSON(w, http.StatusOK, outfitResponse{Suggestions: suggestions})
}
