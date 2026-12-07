package main

import (
	"strings"
	"testing"
)

const testBucket = "uttc-c10-akito-hagiwara-ad132b.firebasestorage.app"

func imageURL(uid string) string {
	return "https://firebasestorage.googleapis.com/v0/b/" + testBucket + "/o/items%2F" + uid + "%2Fphoto.jpg?alt=media"
}

func intPtr(v int) *int { return &v }

func TestIsOwnImageURL(t *testing.T) {
	t.Setenv("FIREBASE_STORAGE_BUCKET", "")

	tests := []struct {
		name string
		url  string
		uid  string
		want bool
	}{
		{"自分のフォルダの写真", imageURL("user1"), "user1", true},
		{"他の人のフォルダの写真", imageURL("user2"), "user1", false},
		{"名前が前だけ同じ人のフォルダ", imageURL("user10"), "user1", false},
		{"外部のサイトの写真", "https://example.com/items%2Fuser1%2Fphoto.jpg", "user1", false},
		{"別のバケットの写真", "https://firebasestorage.googleapis.com/v0/b/other.app/o/items%2Fuser1%2Fphoto.jpg", "user1", false},
		{"長すぎる URL", imageURL("user1") + strings.Repeat("a", 1024), "user1", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isOwnImageURL(tt.url, tt.uid); got != tt.want {
				t.Errorf("isOwnImageURL() = %v, want %v", got, tt.want)
			}
		})
	}
}

// 問題のない出品の内容(テストごとに一部だけ変えて使う)
func validRequest(uid string) createItemRequest {
	return createItemRequest{
		Title:       "ニット",
		Description: "白いニットです",
		Subcategory: "knit",
		Color:       "white",
		Gender:      "unisex",
		Price:       3000,
		SizeLabel:   "M",
		Condition:   "good",
		ImageURL:    imageURL(uid),
	}
}

func TestValidateItemErrors(t *testing.T) {
	t.Setenv("FIREBASE_STORAGE_BUCKET", "")

	tests := []struct {
		name   string
		change func(r *createItemRequest)
		want   string // 空なら OK
	}{
		{"問題なし", func(r *createItemRequest) {}, ""},
		{"商品名が空", func(r *createItemRequest) { r.Title = "" }, "商品名は1〜100文字で入力してください"},
		{"商品名が101文字", func(r *createItemRequest) { r.Title = strings.Repeat("あ", 101) }, "商品名は1〜100文字で入力してください"},
		{"説明が空", func(r *createItemRequest) { r.Description = "" }, "商品の説明は1〜1000文字で入力してください"},
		{"分類がない", func(r *createItemRequest) { r.Subcategory = "shoes" }, "服の分類を選んでください"},
		{"分類が空", func(r *createItemRequest) { r.Subcategory = "" }, "服の分類を選んでください"},
		{"色がない", func(r *createItemRequest) { r.Color = "gold" }, "服の色を選んでください"},
		{"色が空", func(r *createItemRequest) { r.Color = "" }, "服の色を選んでください"},
		{"メンズ・レディースがない", func(r *createItemRequest) { r.Gender = "kids" }, "メンズ・レディース・男女兼用のどれかを選んでください"},
		{"価格が安すぎる", func(r *createItemRequest) { r.Price = 299 }, "価格は300〜9,999,999円で入力してください"},
		{"価格が高すぎる", func(r *createItemRequest) { r.Price = 10000000 }, "価格は300〜9,999,999円で入力してください"},
		{"サイズがない", func(r *createItemRequest) { r.SizeLabel = "XXL" }, "サイズを選んでください"},
		{"状態が空", func(r *createItemRequest) { r.Condition = "" }, "商品の状態を選んでください"},
		{"状態がない", func(r *createItemRequest) { r.Condition = "broken" }, "商品の状態を選んでください"},
		{"実寸が大きすぎる", func(r *createItemRequest) { r.LengthCm = intPtr(301) }, "実寸は1〜300cmで入力してください"},
		{"実寸が0", func(r *createItemRequest) { r.LengthCm = intPtr(0) }, "実寸は1〜300cmで入力してください"},
		{"ウエストが逆の順番", func(r *createItemRequest) {
			r.Subcategory = "slacks"
			r.WaistMinCm, r.WaistMaxCm = intPtr(80), intPtr(70)
		}, "ウエストは「小さいほう〜大きいほう」の順に入力してください"},
		{"他の人の写真", func(r *createItemRequest) { r.ImageURL = imageURL("someone") }, "商品の写真が正しくありません"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest("user1")
			tt.change(&req)
			if got := validateItem(&req, "user1"); got != tt.want {
				t.Errorf("validateItem() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidateItemDropsMeasuresOfOtherCategory(t *testing.T) {
	t.Setenv("FIREBASE_STORAGE_BUCKET", "")

	// トップスなのにボトムスの実寸が送られてきたら、捨てる
	req := validRequest("user1")
	req.LengthCm = intPtr(68)
	req.InseamCm = intPtr(70)
	req.WaistMinCm = intPtr(72)
	if msg := validateItem(&req, "user1"); msg != "" {
		t.Fatalf("validateItem() = %q, want OK", msg)
	}
	if req.LengthCm == nil || *req.LengthCm != 68 {
		t.Errorf("着丈が消えてしまった: %v", req.LengthCm)
	}
	if req.InseamCm != nil || req.WaistMinCm != nil {
		t.Errorf("ボトムスの実寸が残っている: inseam=%v waist=%v", req.InseamCm, req.WaistMinCm)
	}

	// ボトムスなのにトップスの実寸が送られてきたら、捨てる
	req = validRequest("user1")
	req.Subcategory = "slacks"
	req.LengthCm = intPtr(68)
	req.InseamCm = intPtr(70)
	if msg := validateItem(&req, "user1"); msg != "" {
		t.Fatalf("validateItem() = %q, want OK", msg)
	}
	if req.LengthCm != nil {
		t.Errorf("トップスの実寸が残っている: %v", *req.LengthCm)
	}
	if req.InseamCm == nil || *req.InseamCm != 70 {
		t.Errorf("股下が消えてしまった: %v", req.InseamCm)
	}
}

// category は小分類から決まる(送られてきた category は使わない)
func TestValidateItemSetsCategory(t *testing.T) {
	t.Setenv("FIREBASE_STORAGE_BUCKET", "")

	tests := []struct{ sub, want string }{
		{"knit", "tops"},
		{"coat", "tops"}, // アウターも上に着る服
		{"denim", "bottoms"},
		{"skirt", "bottoms"},
	}
	for _, tt := range tests {
		req := validRequest("user1")
		req.Subcategory = tt.sub
		req.Category = "shoes"
		if msg := validateItem(&req, "user1"); msg != "" {
			t.Fatalf("%s: validateItem() = %q, want OK", tt.sub, msg)
		}
		if req.Category != tt.want {
			t.Errorf("%s: category = %q, want %q", tt.sub, req.Category, tt.want)
		}
	}
}
func TestValidateItemWaist(t *testing.T) {
	t.Setenv("FIREBASE_STORAGE_BUCKET", "")

	tests := []struct {
		name             string
		min, max         *int
		wantMin, wantMax *int
	}{
		{"幅あり", intPtr(70), intPtr(80), intPtr(70), intPtr(80)},
		{"左だけ", intPtr(72), nil, intPtr(72), nil},
		{"右だけなら左に移す", nil, intPtr(72), intPtr(72), nil},
		{"同じ値なら幅なし", intPtr(75), intPtr(75), intPtr(75), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := validRequest("user1")
			req.Subcategory = "slacks"
			req.WaistMinCm, req.WaistMaxCm = tt.min, tt.max
			if msg := validateItem(&req, "user1"); msg != "" {
				t.Fatalf("validateItem() = %q, want OK", msg)
			}
			if !sameInt(req.WaistMinCm, tt.wantMin) || !sameInt(req.WaistMaxCm, tt.wantMax) {
				t.Errorf("waist = %v〜%v, want %v〜%v", show(req.WaistMinCm), show(req.WaistMaxCm), show(tt.wantMin), show(tt.wantMax))
			}
		})
	}
}

func sameInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func show(p *int) any {
	if p == nil {
		return "なし"
	}
	return *p
}

func TestLikeEscaper(t *testing.T) {
	// 検索の % や _ を、ただの文字として探すための置き換え
	got := likeEscaper.Replace(`100%_off\`)
	want := `100\%\_off\\`
	if got != want {
		t.Errorf("likeEscaper = %q, want %q", got, want)
	}
}
