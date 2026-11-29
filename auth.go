package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"strings"

	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/auth"
	"google.golang.org/api/option"
)

func mustNewAuthClient(ctx context.Context) *auth.Client {
	projectID := os.Getenv("FIREBASE_PROJECT_ID")
	if projectID == "" {
		projectID = "uttc-c10-akito-hagiwara-ad132b"
	}
	// ID トークンの確認には Google の公開鍵しか使わないため、サービスアカウントの鍵は不要
	app, err := firebase.NewApp(ctx, &firebase.Config{ProjectID: projectID}, option.WithoutAuthentication())
	if err != nil {
		log.Fatalf("fail: firebase.NewApp, %v", err)
	}
	client, err := app.Auth(ctx)
	if err != nil {
		log.Fatalf("fail: app.Auth, %v", err)
	}
	return client
}

// ログインが必要な API の前に付ける。確認できたら、本人の情報(token)を渡して次へ進む
func requireAuth(next func(http.ResponseWriter, *http.Request, *auth.Token)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		idToken, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || idToken == "" {
			writeError(w, http.StatusUnauthorized, "ログインが必要です")
			return
		}
		token, err := authClient.VerifyIDToken(r.Context(), idToken)
		if err != nil {
			log.Printf("fail: VerifyIDToken, %v", err)
			writeError(w, http.StatusUnauthorized, "ログイン情報が無効です")
			return
		}
		next(w, r, token)
	}
}
