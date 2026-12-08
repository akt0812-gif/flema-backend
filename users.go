package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"firebase.google.com/go/v4/auth"
)

type User struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Email         string    `json:"email"`
	Bio           string    `json:"bio"`            // 自己紹介(出品者のページに出る)
	Role          string    `json:"role"`           // user / admin(管理者)
	HeightCm      *int      `json:"height_cm"`      // 身長(マイページのサイズの設定。本人にだけ返す)
	UsualSize     string    `json:"usual_size"`     // いつものサイズ S / M / L / XL
	FitPreference string    `json:"fit_preference"` // いつもの着方 tight / regular / loose
	CreatedAt     time.Time `json:"created_at"`
}

type createUserRequest struct {
	Name string `json:"name"`
}

// POST /users: 会員登録の直後に呼ぶ。同じ人がもう一度呼んでも、名前を上書きするだけ
func createUserHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "リクエストの形式が正しくありません")
		return
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || utf8.RuneCountInString(name) > 50 {
		writeError(w, http.StatusBadRequest, "名前は1〜50文字で入力してください")
		return
	}
	email, _ := token.Claims["email"].(string)

	_, err := db.ExecContext(r.Context(),
		`INSERT INTO users (id, name, email) VALUES (?, ?, ?)
		 ON DUPLICATE KEY UPDATE name = VALUES(name), email = VALUES(email)`,
		token.UID, name, email,
	)
	if err != nil {
		log.Printf("fail: insert user, %v", err)
		writeError(w, http.StatusInternalServerError, "ユーザーの保存に失敗しました")
		return
	}

	user, err := findUser(r.Context(), token.UID)
	if err != nil {
		log.Printf("fail: findUser, %v", err)
		writeError(w, http.StatusInternalServerError, "ユーザーの取得に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

// GET /me: ログインしている本人の情報を返す
func getMeHandler(w http.ResponseWriter, r *http.Request, token *auth.Token) {
	user, err := findUser(r.Context(), token.UID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "ユーザーが登録されていません")
		return
	}
	if err != nil {
		log.Printf("fail: findUser, %v", err)
		writeError(w, http.StatusInternalServerError, "ユーザーの取得に失敗しました")
		return
	}
	writeJSON(w, http.StatusOK, user)
}

func findUser(ctx context.Context, id string) (User, error) {
	var u User
	err := db.QueryRowContext(ctx,
		"SELECT id, name, email, bio, role, height_cm, usual_size, fit_preference, created_at FROM users WHERE id = ?", id,
	).Scan(&u.ID, &u.Name, &u.Email, &u.Bio, &u.Role, &u.HeightCm, &u.UsualSize, &u.FitPreference, &u.CreatedAt)
	return u, err
}
