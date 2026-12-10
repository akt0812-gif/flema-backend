package main

import (
	"sort"
	"strings"
)

// 普通の検索(q=)の言葉から、色と分類を読み取る。
//   「黒いトップス」→ 色: black、分類: tops、残りの言葉: なし
//   「黒のニット」  → 色: black、残りの言葉: ニット(商品名・ブランド・説明から探す)
// 色や分類の言葉が入っていなければ、今までどおり言葉のまま探す。

// 色の言い方 → 色の ID(catalog.go の colors と同じ ID)
var colorWords = map[string]string{
	"ブラック": "black", "黒い": "black", "黒": "black",
	"ホワイト": "white", "白い": "white", "白": "white",
	"グレー": "gray", "グレイ": "gray", "灰色": "gray",
	"ベージュ": "beige",
	"ブラウン": "brown", "茶色": "brown", "茶": "brown",
	"カーキ":  "khaki",
	"グリーン": "green", "緑": "green",
	"ネイビー": "navy", "紺": "navy",
	"ブルー": "blue", "青い": "blue", "青": "blue",
	"パープル": "purple", "紫": "purple",
	"イエロー": "yellow", "黄色": "yellow",
	"ピンク": "pink",
	"レッド": "red", "赤い": "red", "赤": "red",
	"オレンジ": "orange",
}

// 分類の言い方 → 大分類の ID(catalog.go の groups と同じ ID。ボトムスはパンツとスカートの両方)
var groupWords = map[string][]string{
	"トップス":  {"tops"},
	"アウター":  {"outer"},
	"上着":    {"outer"},
	"ワンピース": {"onepiece"},
	"パンツ":   {"pants"},
	"ズボン":   {"pants"},
	"スカート":  {"skirt"},
	"ボトムス":  {"pants", "skirt"},
}

// 色や分類の言葉を取ったあと、前後に残っても意味のない文字(「黒の」「青系」「赤色」など)
const leftoverChars = "のな系色、・"

type searchWords struct {
	Words  []string // 商品名・ブランド・説明から探す言葉(すべて入っているものを出す)
	Colors []string // 色の ID(どれかに当てはまれば出す)
	Groups []string // 大分類の ID(どれかに当てはまれば出す)
}

// 長い言い方から先に探す(「黒い」を「黒」より先に見つけて、「い」が残らないように)
var knownWords = func() []string {
	var list []string
	for w := range colorWords {
		list = append(list, w)
	}
	for w := range groupWords {
		list = append(list, w)
	}
	sort.Slice(list, func(i, j int) bool {
		if len([]rune(list[i])) != len([]rune(list[j])) {
			return len([]rune(list[i])) > len([]rune(list[j]))
		}
		return list[i] < list[j]
	})
	return list
}()

func parseSearchWords(q string) searchWords {
	var res searchWords
	seenColor := map[string]bool{}
	seenGroup := map[string]bool{}
	for _, token := range strings.Fields(q) { // 半角・全角のスペースで区切る
		rest := token
		found := false
		for _, w := range knownWords {
			for strings.Contains(rest, w) {
				found = true
				rest = strings.Replace(rest, w, " ", 1)
				if id, ok := colorWords[w]; ok && !seenColor[id] {
					seenColor[id] = true
					res.Colors = append(res.Colors, id)
				}
				for _, g := range groupWords[w] {
					if !seenGroup[g] {
						seenGroup[g] = true
						res.Groups = append(res.Groups, g)
					}
				}
			}
		}
		if !found {
			res.Words = append(res.Words, token) // 色も分類もない言葉は、そのまま探す
			continue
		}
		for _, part := range strings.Fields(rest) {
			if part = strings.Trim(part, leftoverChars); part != "" {
				res.Words = append(res.Words, part)
			}
		}
	}
	return res
}
