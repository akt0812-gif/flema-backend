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
	"google.golang.org/genai"
)

type Measure struct {
	Label string `json:"label"`
	Cm    int    `json:"cm"`
	MaxCm int    `json:"max_cm,omitempty"` // 幅があるとき(ウエストなど)の最大。なければ 0
}

type SizeEstimate struct {
	Measures  []Measure `json:"measures"`
	Note      string    `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

type FitAdvice struct {
	Verdict string `json:"verdict"` // small / just / large
	Advice  string `json:"advice"`
}

type fitAdviceRequest struct {
	HeightCm   int    `json:"height_cm"`
	UsualSize  string `json:"usual_size"`
	Preference string `json:"preference"`
}

var usualSizes = map[string]bool{"S": true, "M": true, "L": true, "XL": true}
var preferenceLabels = map[string]string{"tight": "ぴったりめ", "regular": "ふつう", "loose": "ゆったりめ"}
var verdicts = map[string]bool{"small": true, "just": true, "large": true}
var categoryLabels = map[string]string{"tops": "トップス", "bottoms": "ボトムス"}

var errAINotReady = errors.New("ai not ready")

// AI の文章を、言い切らない言い方にするための共通の指示
const hedgeRule = `文章は言い切らず、「〜と推定されます」「〜の可能性があります」「〜かもしれません」のような言い方にしてください。写真や情報から確認できないこと(ゴムかどうか、素材、伸び具合など)は、断定しないでください。「測定しました」のように、実際に測ったような書き方はしないでください。`

// Gemini に JSON で答えてもらい、out に入れる
func generateJSON(ctx context.Context, parts []*genai.Part, out any) error {
	client, err := getGenAIClient(ctx)
	if err != nil {
		log.Printf("fail: genai client: %v", err)
		return errAINotReady
	}
	resp, err := client.Models.GenerateContent(ctx, tryOnEnv("TEXT_MODEL", "gemini-3.5-flash"),
		[]*genai.Content{genai.NewContentFromParts(parts, genai.RoleUser)},
		&genai.GenerateContentConfig{ResponseMIMEType: "application/json"})
	if err != nil {
		return err
	}
	text := strings.TrimSpace(resp.Text())
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(text, "```")
	if err := json.Unmarshal([]byte(strings.TrimSpace(text)), out); err != nil {
		return fmt.Errorf("parse ai json: %w: %q", err, text)
	}
	return nil
}

func writeAIError(w http.ResponseWriter, where string, err error) {
	if errors.Is(err, errAINotReady) {
		writeError(w, http.StatusServiceUnavailable, "AI の準備ができていません")
		return
	}
	log.Printf("fail: %s: %v", where, err)
	writeError(w, http.StatusBadGateway, "AI からうまく答えをもらえませんでした。時間をおいてもう一度お試しください")
}

// 出品者が入力した実寸を、種類に合わせて並べる(なければ空)
func sellerMeasures(it Item) []Measure {
	var ms []Measure
	add := func(label string, v *int) {
		if v != nil {
			ms = append(ms, Measure{Label: label, Cm: *v})
		}
	}
	if it.Category == "bottoms" {
		if it.WaistMinCm != nil {
			m := Measure{Label: "ウエスト周り", Cm: *it.WaistMinCm}
			if it.WaistMaxCm != nil {
				m.MaxCm = *it.WaistMaxCm
			}
			ms = append(ms, m)
		}
		add("ヒップ周り", it.HipCm)
		add("股上", it.RiseCm)
		add("股下", it.InseamCm)
		add("もも周り", it.ThighCm)
		add("裾周り", it.HemCm)
	} else {
		add("着丈", it.LengthCm)
		add("身幅", it.WidthCm)
		add("肩幅", it.ShoulderCm)
		add("袖丈", it.SleeveCm)
	}
	return ms
}

func formatMeasures(ms []Measure) string {
	parts := make([]string, len(ms))
	for i, m := range ms {
		if m.MaxCm > 0 {
			parts[i] = fmt.Sprintf("%s %d〜%dcm", m.Label, m.Cm, m.MaxCm)
		} else {
			parts[i] = fmt.Sprintf("%s %dcm", m.Label, m.Cm)
		}
	}
	return strings.Join(parts, " / ")
}

func validMeasures(ms []Measure) bool {
	if len(ms) < 1 || len(ms) > 8 {
		return false
	}
	for _, m := range ms {
		n := utf8.RuneCountInString(m.Label)
		if n < 1 || n > 10 || m.Cm < 1 || m.Cm > 300 {
			return false
		}
		if m.MaxCm != 0 && (m.MaxCm < m.Cm || m.MaxCm > 300) {
			return false
		}
	}
	return true
}

func findSizeEstimate(ctx context.Context, itemID string) (*SizeEstimate, error) {
	var raw string
	var est SizeEstimate
	err := db.QueryRowContext(ctx,
		"SELECT measures_json, note, created_at FROM size_estimates WHERE item_id = ?", itemID).
		Scan(&raw, &est.Note, &est.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &est.Measures); err != nil {
		return nil, err
	}
	return &est, nil
}

// AI に実寸を推定させて保存する(すでに保存してあれば、それを返す)
func ensureSizeEstimate(ctx context.Context, it Item) (*SizeEstimate, error) {
	if est, err := findSizeEstimate(ctx, it.ID); err != nil || est != nil {
		return est, err
	}

	brand := "不明"
	if it.Brand != nil {
		brand = *it.Brand
	}
	labelsHint := "トップスなので「着丈」「身幅」「肩幅」「袖丈」で答えてください。身幅は平置きの幅です。"
	if it.Category == "bottoms" {
		labelsHint = "ボトムスなので「ウエスト周り」「ヒップ周り」「股上」「股下」「もも周り」「裾周り」で答えてください。ウエスト・ヒップ・もも・裾は一周の長さです。ウエストがゴムやアジャスターで伸びる可能性が高い服なら、cm に最小、max_cm に最大を入れてください。"
	}
	prompt := fmt.Sprintf(`あなたは古着の採寸に詳しい店員です。写真と次の情報から、この服のおおよその実寸(cm)を推定してください。
- %s
- サイズ表記とブランドの一般的なサイズ感、写真から分かる形(オーバーサイズ、丈の長さ、太さなど)を手がかりにしてください
- 自信のない項目は入れないでください
- note は推定の根拠を日本語で1文(60文字以内)。%s

商品名: %s
ブランド: %s
サイズ表記: %s
説明: %s

次の形の JSON だけを返してください。max_cm は幅がないときは 0 にしてください。
{"measures":[{"label":"項目名","cm":68,"max_cm":0}],"note":"推定の根拠"}`,
		labelsHint, hedgeRule, it.Title, brand, it.SizeLabel, it.Description)

	var parts []*genai.Part
	if isOwnImageURL(it.ImageURL, it.SellerID) {
		if img, typ, err := fetchItemImage(ctx, it.ImageURL); err == nil && tryOnImageTypes[typ] {
			parts = append(parts, genai.NewPartFromBytes(img, typ))
		}
	}
	parts = append(parts, genai.NewPartFromText(prompt))

	var out struct {
		Measures []Measure `json:"measures"`
		Note     string    `json:"note"`
	}
	if err := generateJSON(ctx, parts, &out); err != nil {
		return nil, err
	}
	for i := range out.Measures {
		out.Measures[i].Label = strings.TrimSpace(out.Measures[i].Label)
		if out.Measures[i].MaxCm == out.Measures[i].Cm {
			out.Measures[i].MaxCm = 0
		}
	}
	out.Note = strings.TrimSpace(out.Note)
	if !validMeasures(out.Measures) || out.Note == "" || utf8.RuneCountInString(out.Note) > 200 {
		return nil, fmt.Errorf("invalid estimate: %+v", out)
	}

	measuresJSON, err := json.Marshal(out.Measures)
	if err != nil {
		return nil, err
	}
	// 2人が同時に押しても1件だけ保存する(先に入ったほうを使う)
	if _, err := db.ExecContext(ctx,
		"INSERT IGNORE INTO size_estimates (item_id, measures_json, note) VALUES (?, ?, ?)",
		it.ID, string(measuresJSON), out.Note); err != nil {
		return nil, err
	}
	return findSizeEstimate(ctx, it.ID)
}

// GET /items/{id}/size-estimate(保存してある AI の目安。なければ null)
func getSizeEstimateHandler(w http.ResponseWriter, r *http.Request) {
	est, err := findSizeEstimate(r.Context(), r.PathValue("id"))
	if err != nil {
		internalError(w, "get size estimate", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"estimate": est})
}

// POST /items/{id}/size-estimate(AI に目安を作らせる。1商品につき1回だけ)
func createSizeEstimateHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()

	it, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for estimate", err)
		return
	}
	if len(sellerMeasures(it)) > 0 {
		writeError(w, http.StatusBadRequest, "この商品は、出品者が測った実寸があります")
		return
	}

	est, err := ensureSizeEstimate(ctx, it)
	if err != nil {
		writeAIError(w, "size estimate", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"estimate": est})
}

// POST /items/{id}/fit-advice(身長などから、合うかを AI に聞く。入力は保存しない)
func fitAdviceHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
	defer cancel()
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)

	var req fitAdviceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if req.HeightCm < 120 || req.HeightCm > 220 {
		writeError(w, http.StatusBadRequest, "身長は120〜220cmで入力してください")
		return
	}
	if !usualSizes[req.UsualSize] {
		writeError(w, http.StatusBadRequest, "普段のサイズを選んでください")
		return
	}
	pref, ok := preferenceLabels[req.Preference]
	if !ok {
		writeError(w, http.StatusBadRequest, "好きな着方を選んでください")
		return
	}

	it, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for fit", err)
		return
	}

	// 出品者の実寸があればそれを、なければ AI の目安を使う
	measures := sellerMeasures(it)
	source := "出品者が測った実寸"
	if len(measures) == 0 {
		est, err := ensureSizeEstimate(ctx, it)
		if err != nil {
			writeAIError(w, "size estimate for fit", err)
			return
		}
		measures = est.Measures
		source = "AI が推定した目安"
	}

	prompt := fmt.Sprintf(`あなたは服のサイズ選びに詳しい店員です。次の服が、この人に合うかを判断してください。
advice は日本語で2文以内(80文字以内)。どこがどう感じそうかを具体的に書いてください。%s

【服】
商品名: %s
種類: %s
サイズ表記: %s
実寸(%s): %s

【買う人】
身長: %dcm
普段着ているサイズ: %s
好きな着方: %s

次の形の JSON だけを返してください。
{"verdict":"small か just か large","advice":"アドバイス"}`,
		hedgeRule, it.Title, categoryLabels[it.Category], it.SizeLabel, source, formatMeasures(measures),
		req.HeightCm, req.UsualSize, pref)

	var out FitAdvice
	if err := generateJSON(ctx, []*genai.Part{genai.NewPartFromText(prompt)}, &out); err != nil {
		writeAIError(w, "fit advice", err)
		return
	}
	out.Advice = strings.TrimSpace(out.Advice)
	if !verdicts[out.Verdict] || out.Advice == "" || utf8.RuneCountInString(out.Advice) > 200 {
		writeAIError(w, "fit advice", fmt.Errorf("invalid advice: %+v", out))
		return
	}
	writeJSON(w, http.StatusOK, out)
}
