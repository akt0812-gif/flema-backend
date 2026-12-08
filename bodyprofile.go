package main

import (
	"encoding/json"
	"net/http"

	"firebase.google.com/go/v4/auth"
)

// マイページの「サイズの設定」(身長・いつものサイズ・いつもの着方)。
// 本人の /me にだけ返し、出品者のページなどほかの人には見せない
type bodyProfileRequest struct {
	HeightCm      *int   `json:"height_cm"`      // 空なら null
	UsualSize     string `json:"usual_size"`     // S / M / L / XL(空なら未設定)
	FitPreference string `json:"fit_preference"` // tight / regular / loose(空なら未設定)
}

// 入力を確かめる(問題があれば、画面に出すメッセージを返す)
func checkBodyProfile(req *bodyProfileRequest) string {
	if req.HeightCm != nil && (*req.HeightCm < 120 || *req.HeightCm > 220) {
		return "身長は120〜220cmで入力してください"
	}
	if req.UsualSize != "" && !usualSizes[req.UsualSize] {
		return "いつものサイズを選び直してください"
	}
	if req.FitPreference != "" {
		if _, ok := preferenceLabels[req.FitPreference]; !ok {
			return "いつもの着方を選び直してください"
		}
	}
	return ""
}

// POST /me/body(サイズの設定を保存する)
func updateBodyProfileHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	var req bodyProfileRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "送られた内容を読み取れませんでした")
		return
	}
	if msg := checkBodyProfile(&req); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return
	}
	if _, err := db.ExecContext(r.Context(),
		"UPDATE users SET height_cm = ?, usual_size = ?, fit_preference = ? WHERE id = ?",
		req.HeightCm, req.UsualSize, req.FitPreference, token.UID); err != nil {
		internalError(w, "update body profile", err)
		return
	}
	user, err := findUser(r.Context(), token.UID)
	if err != nil {
		internalError(w, "find user after body profile", err)
		return
	}
	writeJSON(w, http.StatusOK, user)
}
