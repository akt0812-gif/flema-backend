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
	mux.HandleFunc("POST /users", requireAuth(createUserHandler))
	mux.HandleFunc("GET /me", requireAuth(getMeHandler))
	mux.HandleFunc("GET /items", listItemsHandler)
	mux.HandleFunc("GET /items/{id}", getItemHandler)
	mux.HandleFunc("POST /items", requireAuth(createItemHandler))

	// Cloud Run は環境変数 PORT でポート番号を渡すため、それを優先する。
	// ローカル実行時は 8080 を使う。
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, withCORS(mux)))
}

// 接続先は環境変数で切り替える(ローカル: tcp(localhost:3306)、Cloud Run: unix(/cloudsql/接続名))
func mustOpenDB() *sql.DB {
	dsn := fmt.Sprintf("%s:%s@%s/%s?parseTime=true",
		os.Getenv("MYSQL_USER"),
		os.Getenv("MYSQL_PWD"),
		os.Getenv("MYSQL_HOST"),
		os.Getenv("MYSQL_DATABASE"),
	)
	d, err := sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("fail: sql.Open, %v", err)
	}
	if err := d.Ping(); err != nil {
		log.Fatalf("fail: db.Ping, %v", err)
	}
	return d
}

func helloHandler(w http.ResponseWriter, r *http.Request) {
	fmt.Fprint(w, "Hello World")
}
