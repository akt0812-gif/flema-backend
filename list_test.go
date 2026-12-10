package main

import (
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func TestBuildListQuery(t *testing.T) {
	tests := []struct {
		name      string
		params    string
		wantWhere string // WHERE より後ろ・ORDER BY より前(取り下げ中を除く条件は、いつも先頭に付く)
		wantOrder string
		wantArgs  []any
	}{
		{
			name:      "条件なしは新しい順",
			params:    "",
			wantOrder: "i.created_at DESC, i.id DESC",
		},
		{
			name:      "検索の言葉から色と分類を読み取る",
			params:    "q=黒いトップス",
			wantWhere: "i.color IN (?) AND i.subcategory IN (?, ?, ?, ?, ?, ?, ?, ?, ?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"black", "tshirt", "shirt", "polo", "knit", "cardigan", "hoodie", "sweat", "vest", "tops_other"},
		},
		{
			name:      "残った言葉は商品名などから探す",
			params:    "q=黒のニット",
			wantWhere: "(i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?) AND i.color IN (?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"%ニット%", "%ニット%", "%ニット%", "black"},
		},
		{
			name:      "検索は OR をかっこでまとめる",
			params:    "q=ニット",
			wantWhere: "(i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"%ニット%", "%ニット%", "%ニット%"},
		},
		{
			name:      "全部の条件と安い順",
			params:    "q=a&category=bottoms&size=M&min_price=1000&max_price=5000&on_sale=1&sort=price_asc",
			wantWhere: "(i.title LIKE ? OR i.brand LIKE ? OR i.description LIKE ?) AND i.category = ? AND i.size_label = ? AND i.price >= ? AND i.price <= ? AND i.status = 'on_sale'",
			wantOrder: "i.price ASC, i.created_at DESC, i.id DESC",
			wantArgs:  []any{"%a%", "%a%", "%a%", "bottoms", "M", 1000, 5000},
		},
		{
			name:      "大分類はその小分類のどれか",
			params:    "group=outer",
			wantWhere: "i.subcategory IN (?, ?, ?, ?, ?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"tailored", "blouson", "denim_jacket", "coat", "down"},
		},
		{
			name:      "小分類があれば大分類より優先",
			params:    "group=tops&sub=knit",
			wantWhere: "i.subcategory = ?",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"knit"},
		},
		{
			name:      "色はいくつでも(同じ色は1つに)",
			params:    "color=black,navy,black",
			wantWhere: "i.color IN (?, ?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"black", "navy"},
		},
		{
			name:      "メンズには男女兼用も出す",
			params:    "gender=mens",
			wantWhere: "i.gender IN (?, ?)",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{"mens", "unisex"},
		},
		{
			name:      "いいねが多い順",
			params:    "sort=likes",
			wantOrder: "like_count DESC, i.created_at DESC, i.id DESC",
		},
		{
			name:      "下限だけ",
			params:    "min_price=3000",
			wantWhere: "i.price >= ?",
			wantOrder: "i.created_at DESC, i.id DESC",
			wantArgs:  []any{3000},
		},
		{
			name:      "on_sale が 1 以外なら絞らない",
			params:    "on_sale=0",
			wantOrder: "i.created_at DESC, i.id DESC",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, _ := url.ParseQuery(tt.params)
			query, args, msg := buildListQuery(v)
			if msg != "" {
				t.Fatalf("msg = %q, want OK", msg)
			}
			where := "i.status IN ('on_sale', 'sold')"
			if tt.wantWhere != "" {
				where += " AND " + tt.wantWhere
			}
			want := itemSelect + " WHERE " + where + " ORDER BY " + tt.wantOrder + " LIMIT " + strconv.Itoa(maxListItems)
			if query != want {
				t.Errorf("query の後ろ:\n got  %q\n want %q", strings.TrimPrefix(query, itemSelect), strings.TrimPrefix(want, itemSelect))
			}
			if len(args) != 0 || len(tt.wantArgs) != 0 {
				if !reflect.DeepEqual(args, tt.wantArgs) {
					t.Errorf("args = %v, want %v", args, tt.wantArgs)
				}
			}
		})
	}
}

func TestBuildListQueryErrors(t *testing.T) {
	tests := []struct {
		params string
		want   string
	}{
		{"category=shoes", "種類の指定が正しくありません"},
		{"size=XXL", "サイズの指定が正しくありません"},
		{"gender=kids", "メンズ・レディースの指定が正しくありません"},
		{"group=shoes", "分類の指定が正しくありません"},
		{"sub=sneakers", "分類の指定が正しくありません"},
		{"color=gold", "色の指定が正しくありません"},
		{"color=black,", "色の指定が正しくありません"},
		{"min_price=abc", "価格は0以上の数字で入力してください"},
		{"max_price=-1", "価格は0以上の数字で入力してください"},
		{"min_price=5000&max_price=1000", "価格は「下限〜上限」の順に入力してください"},
		{"sort=random", "並べ替えの指定が正しくありません"},
		// SQL を書き込もうとしても、並べ替えには使われない
		{"sort=price%3BDROP%20TABLE%20items", "並べ替えの指定が正しくありません"},
	}
	for _, tt := range tests {
		t.Run(tt.params, func(t *testing.T) {
			v, _ := url.ParseQuery(tt.params)
			if _, _, msg := buildListQuery(v); msg != tt.want {
				t.Errorf("msg = %q, want %q", msg, tt.want)
			}
		})
	}
}
