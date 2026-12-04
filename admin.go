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
)

// ---------- 権限(ロール) ----------

// その人のロール(user / admin)。見つからなければ ""
func userRole(ctx context.Context, uid string) string {
	if uid == "" {
		return ""
	}
	var role string
	if err := db.QueryRowContext(ctx, "SELECT role FROM users WHERE id = ?", uid).Scan(&role); err != nil {
		return ""
	}
	return role
}

// 管理者だけが使える API にする(ログインしていて、users.role が admin の人だけ通す)
func requireAdmin(next func(http.ResponseWriter, *http.Request, *auth.Token)) http.HandlerFunc {
	return requireAuth(func(w http.ResponseWriter, r *http.Request, token *auth.Token) {
		if userRole(r.Context(), token.UID) != "admin" {
			writeError(w, http.StatusForbidden, "管理者だけが使えます")
			return
		}
		next(w, r, token)
	})
}

// ---------- 確認待ちの出品 ----------

// GET /admin/items(AI のチェックで確認待ちになった出品。古い順)
func adminPendingItemsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	items, err := queryItems(r.Context(),
		itemSelect+" WHERE i.status = 'pending' ORDER BY i.created_at, i.id")
	if err != nil {
		internalError(w, "list pending items", err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// POST /admin/items/{id}/approve(確認待ちの出品を公開する)
func adminApproveHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	id := r.PathValue("id")
	res, err := db.ExecContext(ctx,
		"UPDATE items SET status = 'on_sale', moderation_note = '' WHERE id = ? AND status = 'pending'", id)
	if err != nil {
		internalError(w, "approve item", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "確認待ちの出品ではありません")
		return
	}
	it, err := findItem(ctx, id)
	if err != nil {
		internalError(w, "find approved item", err)
		return
	}
	if err := createNotification(ctx, it.SellerID, "approved", it.ID,
		fmt.Sprintf("「%s」の確認が終わり、公開されました", it.Title)); err != nil {
		log.Printf("fail: notify approved: %v", err)
	}
	writeJSON(w, http.StatusOK, it)
}

type rejectRequest struct {
	Reason string `json:"reason"`
}

// POST /admin/items/{id}/reject(確認待ちや通報された出品を却下する。理由は出品者に届く)
func adminRejectHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	id := r.PathValue("id")
	var req rejectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if n := utf8.RuneCountInString(reason); n < 1 || n > 100 {
		writeError(w, http.StatusBadRequest, "却下の理由を1〜100文字で入力してください")
		return
	}
	// 売れた服は却下できない(取引が進んでいるため)
	res, err := db.ExecContext(ctx,
		"UPDATE items SET status = 'rejected', moderation_note = ? WHERE id = ? AND status IN ('pending', 'on_sale', 'hidden')", reason, id)
	if err != nil {
		internalError(w, "reject item", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "この出品は却下できません(売れたか、すでに却下されています)")
		return
	}
	// 買えなくなった服をカートから外し、通報は対応済みにする
	if _, err := db.ExecContext(ctx, "DELETE FROM cart_items WHERE item_id = ?", id); err != nil {
		log.Printf("fail: remove rejected item from carts: %v", err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE reports SET status = 'resolved' WHERE item_id = ? AND status = 'open'", id); err != nil {
		log.Printf("fail: resolve reports: %v", err)
	}
	it, err := findItem(ctx, id)
	if err != nil {
		internalError(w, "find rejected item", err)
		return
	}
	if err := createNotification(ctx, it.SellerID, "rejected", it.ID,
		fmt.Sprintf("「%s」は公開できませんでした。理由: %s", it.Title, reason)); err != nil {
		log.Printf("fail: notify rejected: %v", err)
	}
	writeJSON(w, http.StatusOK, it)
}

// ---------- 通報 ----------

var reportReasons = map[string]string{
	"fake":          "偽物の疑い",
	"inappropriate": "不適切な写真・内容",
	"personal":      "個人情報・外での取引の誘い",
	"other":         "その他",
}

type reportRequest struct {
	Reason  string `json:"reason"`
	Comment string `json:"comment"`
}

// 通報の入力を確かめる(コメントは前後の空白を取る)
func checkReport(req *reportRequest) string {
	if _, ok := reportReasons[req.Reason]; !ok {
		return "通報の理由を選んでください"
	}
	req.Comment = strings.TrimSpace(req.Comment)
	if utf8.RuneCountInString(req.Comment) > 200 {
		return "コメントは200文字以内で入力してください"
	}
	return ""
}

// POST /items/{id}/report(だれかの出品を通報する。1つの出品に1人1回)
func reportItemHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	var req reportRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if msg := checkReport(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	it, err := findItem(ctx, r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && it.Status != "on_sale" && it.Status != "sold") {
		writeError(w, http.StatusNotFound, "商品が見つかりません")
		return
	}
	if err != nil {
		internalError(w, "find item for report", err)
		return
	}
	if it.SellerID == token.UID {
		writeError(w, http.StatusBadRequest, "自分の出品は通報できません")
		return
	}
	res, err := db.ExecContext(ctx,
		"INSERT IGNORE INTO reports (id, item_id, reporter_id, reason, comment) VALUES (?, ?, ?, ?, ?)",
		ulid.Make().String(), it.ID, token.UID, req.Reason, req.Comment)
	if err != nil {
		internalError(w, "insert report", err)
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeError(w, http.StatusConflict, "この出品はすでに通報しています")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"reported": true})
}

type Report struct {
	Reason       string    `json:"reason"`
	ReasonLabel  string    `json:"reason_label"`
	Comment      string    `json:"comment"`
	ReporterName string    `json:"reporter_name"`
	CreatedAt    time.Time `json:"created_at"`
}

type ReportedItem struct {
	Item    Item     `json:"item"`
	Reports []Report `json:"reports"`
}

// GET /admin/reports(まだ対応していない通報を、出品ごとにまとめる。通報の多い順)
func adminReportsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	ctx := r.Context()
	rows, err := db.QueryContext(ctx, `
SELECT r.item_id, r.reason, r.comment, u.name, r.created_at
FROM reports r JOIN users u ON u.id = r.reporter_id
WHERE r.status = 'open'
ORDER BY r.created_at DESC, r.id DESC`)
	if err != nil {
		internalError(w, "list reports", err)
		return
	}
	defer rows.Close()

	var order []string
	byItem := map[string][]Report{}
	for rows.Next() {
		var itemID string
		var rp Report
		if err := rows.Scan(&itemID, &rp.Reason, &rp.Comment, &rp.ReporterName, &rp.CreatedAt); err != nil {
			internalError(w, "scan report", err)
			return
		}
		rp.ReasonLabel = reportReasons[rp.Reason]
		if _, ok := byItem[itemID]; !ok {
			order = append(order, itemID)
		}
		byItem[itemID] = append(byItem[itemID], rp)
	}
	if err := rows.Err(); err != nil {
		internalError(w, "list reports", err)
		return
	}

	res := []ReportedItem{}
	for _, id := range order {
		it, err := findItem(ctx, id)
		if err != nil {
			continue // 消された商品などはとばす
		}
		res = append(res, ReportedItem{Item: it, Reports: byItem[id]})
	}
	// 通報の多い出品を上に(数が同じなら、新しく通報された順のまま)
	for i := 1; i < len(res); i++ {
		for j := i; j > 0 && len(res[j].Reports) > len(res[j-1].Reports); j-- {
			res[j], res[j-1] = res[j-1], res[j]
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// POST /admin/items/{id}/resolve-reports(通報を「問題なし」として片付ける)
func adminResolveReportsHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	if _, err := db.ExecContext(r.Context(),
		"UPDATE reports SET status = 'resolved' WHERE item_id = ? AND status = 'open'", r.PathValue("id")); err != nil {
		internalError(w, "resolve reports", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"resolved": true})
}
