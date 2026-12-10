package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"

	"firebase.google.com/go/v4/auth"
	_ "github.com/go-sql-driver/mysql"
)

var (
	db         *sql.DB
	authClient *auth.Client
)

func main() {
	ctx := context.Background()

	db = mustOpenDB()
	defer db.Close()

	authClient = mustNewAuthClient(ctx)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", helloHandler)

	// ユーザー
	mux.HandleFunc("POST /users", requireAuth(createUserHandler))
	mux.HandleFunc("GET /me", requireAuth(getMeHandler))
	mux.HandleFunc("GET /me/items", requireAuth(listMyItemsHandler))
	mux.HandleFunc("GET /me/purchases", requireAuth(listMyPurchasesHandler))
	mux.HandleFunc("GET /me/threads", requireAuth(listMyThreadsHandler))
	mux.HandleFunc("GET /me/unread", requireAuth(unreadCountHandler))
	mux.HandleFunc("GET /me/likes", requireAuth(listMyLikesHandler))

	// カート
	mux.HandleFunc("GET /me/cart", requireAuth(getCartHandler))
	mux.HandleFunc("POST /me/cart", requireAuth(addToCartHandler))
	mux.HandleFunc("POST /me/cart/remove", requireAuth(removeFromCartHandler))
	mux.HandleFunc("POST /me/cart/checkout", requireAuth(checkoutHandler))

	// 商品
	mux.HandleFunc("GET /items", listItemsHandler)
	mux.HandleFunc("GET /items/{id}", getItemHandler)
	mux.HandleFunc("POST /items", requireAuth(createItemHandler))
	mux.HandleFunc("POST /items/{id}/purchase", requireAuth(purchaseItemHandler))

	// 商品の編集・取り下げ
	mux.HandleFunc("POST /items/{id}/edit", requireAuth(editItemHandler))
	mux.HandleFunc("POST /items/{id}/hide", requireAuth(itemVisibilityHandler(true)))
	mux.HandleFunc("POST /items/{id}/unhide", requireAuth(itemVisibilityHandler(false)))
	mux.HandleFunc("POST /items/{id}/delete", requireAuth(deleteItemHandler))

	// お知らせ
	mux.HandleFunc("GET /me/notifications", requireAuth(listNotificationsHandler))
	mux.HandleFunc("GET /me/notifications/unread", requireAuth(unreadNotificationsHandler))
	mux.HandleFunc("POST /me/notifications/read", requireAuth(readNotificationsHandler))

	// 値下げのお願い(と AI の手伝い)
	mux.HandleFunc("GET /me/offers", requireAuth(listReceivedOffersHandler))
	mux.HandleFunc("GET /items/{id}/offers", requireAuth(listItemOffersHandler))
	mux.HandleFunc("POST /items/{id}/offers", requireAuth(createOfferHandler))
	mux.HandleFunc("POST /items/{id}/offer-assist", requireAuth(offerAssistHandler))
	mux.HandleFunc("POST /offers/{id}/accept", requireAuth(respondOfferHandler(true)))
	mux.HandleFunc("POST /offers/{id}/decline", requireAuth(respondOfferHandler(false)))
	mux.HandleFunc("POST /offers/{id}/cancel", requireAuth(cancelOfferHandler))
	mux.HandleFunc("POST /offers/{id}/assist", requireAuth(offerReplyAssistHandler))

	// いいね
	mux.HandleFunc("POST /items/{id}/like", requireAuth(likeItemHandler))
	mux.HandleFunc("POST /items/{id}/unlike", requireAuth(unlikeItemHandler))

	// DM
	mux.HandleFunc("GET /items/{id}/messages", requireAuth(listMessagesHandler))
	mux.HandleFunc("POST /items/{id}/messages", requireAuth(sendMessageHandler))
	mux.HandleFunc("GET /ws", wsHandler) // リアルタイム(WebSocket)。ログインの確認はつないだあと

	// サイズ(AI による実寸の目安・合うかのアドバイス)
	mux.HandleFunc("GET /items/{id}/size-estimate", getSizeEstimateHandler)
	mux.HandleFunc("POST /items/{id}/size-estimate", requireAuth(createSizeEstimateHandler))
	mux.HandleFunc("POST /items/{id}/fit-advice", requireAuth(fitAdviceHandler))

	// AI 試着・コーデ提案
	mux.HandleFunc("POST /tryon", requireAuth(tryOnHandler))
	mux.HandleFunc("POST /items/{id}/outfits", requireAuth(outfitSuggestHandler))
	mux.HandleFunc("POST /ai-stylist", requireAuth(stylistHandler))
	mux.HandleFunc("POST /listing-assist", requireAuth(listingAssistHandler))
	mux.HandleFunc("POST /ai-search", requireAuth(aiSearchHandler))
	mux.HandleFunc("POST /ai-search/photo", requireAuth(photoSearchHandler))
	mux.HandleFunc("GET /items/{id}/trade", requireAuth(getTradeHandler))
	mux.HandleFunc("POST /items/{id}/trade/ship", requireAuth(shipHandler))
	mux.HandleFunc("POST /items/{id}/trade/receive", requireAuth(receiveHandler))
	mux.HandleFunc("POST /items/{id}/trade/review", requireAuth(reviewHandler))
	mux.HandleFunc("GET /users/{id}", userProfileHandler)
	mux.HandleFunc("POST /me/profile", requireAuth(updateProfileHandler))
	mux.HandleFunc("POST /me/body", requireAuth(updateBodyProfileHandler))
	mux.HandleFunc("POST /items/{id}/report", requireAuth(reportItemHandler))
	mux.HandleFunc("GET /admin/items", requireAdmin(adminPendingItemsHandler))
	mux.HandleFunc("GET /admin/reports", requireAdmin(adminReportsHandler))
	mux.HandleFunc("POST /admin/items/{id}/approve", requireAdmin(adminApproveHandler))
	mux.HandleFunc("POST /admin/items/{id}/reject", requireAdmin(adminRejectHandler))
	mux.HandleFunc("POST /admin/items/{id}/resolve-reports", requireAdmin(adminResolveReportsHandler))
	// Cloud Run は環境変数 PORT でポート番号を渡すため、それを優先する。ローカル実行時は 8080 を使う。
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, withCORS(mux)))
}

func mustOpenDB() *sql.DB {
	user := os.Getenv("MYSQL_USER")
	pwd := os.Getenv("MYSQL_PWD")
	host := os.Getenv("MYSQL_HOST")
	database := os.Getenv("MYSQL_DATABASE")

	// パスワードはログに出さない
	log.Printf("db config: user=%q host=%q database=%q", user, host, database)

	dsn := fmt.Sprintf("%s:%s@%s/%s?parseTime=true", user, pwd, host, database)
	d, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("fail: sql.Open: %v", err)
	}
	if err := d.Ping(); err != nil {
		log.Fatalf("fail: db.Ping: %v", err)
	}
	return d
}

func helloHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, "Hello World")
}
