# MIRRA(ミラ)— バックエンド

**まだ知らない、自分に似合う服。** 買う前に、自分が着た雰囲気を確認できる服のフリマアプリ「MIRRA」の API サーバーです。

- アプリ: https://flema-frontend.vercel.app
- フロントエンド: https://github.com/akt0812-gif/flema-frontend(アプリの説明と画面はこちらの README に)
- バックエンド(このリポジトリ): Go / Cloud Run / Cloud SQL(MySQL)/ Vertex AI

## 構成

```mermaid
flowchart LR
  B[ブラウザ<br>React / Vercel] -- "API(Firebase の ID トークン付き)" --> G[Go<br>Cloud Run]
  B <-- WebSocket --> G
  G -- ID トークンの確認 --> FA[Firebase<br>Authentication]
  G --> DB[(MySQL<br>Cloud SQL)]
  G -- サービスアカウント --> AI[Vertex AI<br>Gemini]
  G -- 自分の写真か確認して読む --> FS[Firebase<br>Storage]
```

| | |
|---|---|
| 言語 | Go(標準の `net/http` のルーター。外部の Web フレームワークは使っていない) |
| DB | MySQL 8(Cloud SQL)。`database/sql` + go-sql-driver/mysql |
| 認証 | Firebase Authentication の ID トークン(JWT)を、Firebase Admin SDK で確認 |
| AI | Vertex AI の Gemini(Google Gen AI SDK)。API キーは使わず、Cloud Run のサービスアカウントで呼ぶ |
| リアルタイム | WebSocket(メッセージ・お知らせ・値下げのお願いを、開いている画面にすぐ届ける) |
| デプロイ | Cloud Run(main に push すると自動でビルド・公開)。Dockerfile は2段階で、最後は distroless の小さなイメージ |
| テスト・CI | `go test` / `go vet` を GitHub Actions で push のたびに実行 |

## AI の使いどころ

| 機能 | ファイル | 中身 |
|---|---|---|
| AI 試着 | `tryon.go` | 服の写真を、モデルや本人の写真に着せた画像を作る(最大3着のコーデ)。本人の写真も、できた画像も保存しない |
| サイズの目安 | `sizes.go` | 写真とサイズ表記から実寸の目安を出す。1つの服につき1回だけ作って `size_estimates` に保存し、2回目からは AI を呼ばない |
| 自分に合うか | `sizes.go` | 実寸と身長・いつものサイズ・着方から「小さめ・ちょうど・大きめ」を判定する(言い切らない言い方) |
| 出品の下書き | `listingassist.go` | 写真から商品名・説明・分類・色・性別・ブランド・売れそうな値段の幅を作る |
| 出品のチェック | `moderation.go` | 不適切な写真・説明や偽物の疑いを確かめ、ok → 公開 / 迷う → 確認待ち(管理者が判断)/ ng → 出品できない |
| AI 検索 | `aisearch.go` | 文章の注文に合う服を、販売中の服の一覧(新しい順に80着、写真は16着まで)から選ぶ(RAG) |
| 写真で探す | `aiphotosearch.go` | 写真から「似た服」「合う服」を選ぶ |
| コーデ提案 | `outfits.go` | その服に合う組み合わせを、販売中の服から選ぶ |
| AI スタイリスト | `stylist.go` | 「どんな服がほしいか」と予算から、販売中の服で全身のコーデ(トップス+ボトムス、必要ならアウター)を2つ組む。全身になっているか・合計が予算以内かを Go で確かめてから返す |
| 値下げの文面 | `offers.go` | 値下げのお願いと、その返事の文面の下書き |

AI の答えは JSON で受け取り、分類・色・値段などは Go 側でもう一度確かめてから使います(AI が一覧にない値を返しても入らない)。

## ファイルの構成

すべて `package main` で、**機能ごとにファイルを分けています**。

| ファイル | 役割 |
|---|---|
| `main.go` | 起動・DB の接続・API の一覧(ルーティング) |
| `auth.go`, `http.go` | ID トークンの確認(`requireAuth`)、CORS、JSON の返し方 |
| `users.go`, `bodyprofile.go` | 会員・自分の情報・サイズの設定(身長・いつものサイズ・着方) |
| `items.go`, `itemedit.go` | 出品・一覧・検索の条件・詳細・編集・取り下げ・削除・お知らせ |
| `searchwords.go` | キーワード検索の言葉から色(「黒い」など)と分類(「トップス」など)を読み取り、絞り込みに変える |
| `catalog.go` | 分類(5つの大分類・26の小分類)・色・性別・商品の状態の一覧 |
| `purchases.go`, `carts.go`, `trades.go` | 購入・カート(まとめて購入)・取引(発送 → 受け取り → 評価)・出品者のページ |
| `likes.go`, `messages.go`, `offers.go` | いいね・質問のメッセージ・値下げのお願い |
| `realtime.go` | WebSocket(つないでいる人に、すぐ届ける) |
| `admin.go`, `moderation.go` | 管理者(確認待ちの公開・却下、通報)・AI の出品チェック |
| `tryon.go`, `sizes.go`, `outfits.go`, `stylist.go`, `listingassist.go`, `aisearch.go`, `aiphotosearch.go` | AI の機能(上の表) |
| `*_test.go` | テスト |
| `db/schema.sql` | テーブルの完成形 |
| `db/migrations/` | 本番の DB に列やテーブルを足したときの SQL(日付順) |
| `db/demo_reset.sql` | デモで買われた服を販売中に戻す SQL |

## API(主なもの)

ログインが必要なものは `Authorization: Bearer <Firebase の ID トークン>` を付けます。

| | |
|---|---|
| 会員 | `POST /users` `GET /me` `POST /me/profile` `POST /me/body` `GET /users/{id}` |
| 商品 | `GET /items`(`q` `group` `sub` `color` `size` `min_price` `max_price` `gender` `on_sale` `sort`)`GET /items/{id}` `POST /items` `POST /items/{id}/edit` `/hide` `/unhide` `/delete` |
| 購入・取引 | `GET /me/cart` `POST /me/cart` `POST /me/cart/checkout` `POST /items/{id}/purchase` `GET /items/{id}/trade` `POST /items/{id}/trade/ship` `/receive` `/review` |
| やりとり | `POST /items/{id}/like` `/unlike` `GET·POST /items/{id}/messages` `POST /items/{id}/offers` `POST /offers/{id}/accept` `/decline` `/cancel` `GET /ws` |
| お知らせ | `GET /me/notifications` `GET /me/notifications/unread` `POST /me/notifications/read` |
| AI | `POST /tryon` `GET·POST /items/{id}/size-estimate` `POST /items/{id}/fit-advice` `POST /items/{id}/outfits` `POST /ai-stylist` `POST /listing-assist` `POST /ai-search` `POST /ai-search/photo` `POST /items/{id}/offer-assist` |
| 管理者 | `GET /admin/items` `GET /admin/reports` `POST /admin/items/{id}/approve` `/reject` `/resolve-reports` |

全部の一覧は `main.go` にあります。

## DB

`users` `items` `purchases` `cart_items` `likes` `messages` `thread_reads` `offers` `notifications` `reviews` `reports` `size_estimates`(定義は `db/schema.sql`)

- ID は ULID(時刻の順に並ぶ ID)
- よく使う絞り込み・並び替えにはインデックス(一覧・購入履歴・メッセージ・カート・いいね・お知らせ・値下げのお願い など)
- 二重の購入・評価・通報は、ユニークキーと「まだ売れていないときだけ更新する」条件付きの UPDATE で防ぐ
- 出品の削除は、行を消さずに `status = 'deleted'` にする(いいね・お知らせなどとのつながりを残すため)

## セキュリティ

- ログインが必要な API は、Firebase の ID トークン(JWT)を毎回確認する。管理者の API は `users.role` も確認する
- Vertex AI は API キーを使わず、Cloud Run のサービスアカウントの権限で呼ぶ
- DB はアプリ用のユーザー(このアプリの DB だけを使える)で接続する
- 出品の写真の URL は、Firebase Storage の **本人のフォルダ** のものだけを受け付ける
- リクエストの大きさに上限を付ける。CORS はフロントのドメインだけを許可する
- 確認待ち・却下・取り下げ中の服は、出品者と管理者にしか見えない

## ローカルで動かす

MySQL(Docker など)にテーブルを作ってから、環境変数を付けて起動します。

```bash
mysql -u user -p mydatabase < db/schema.sql

MYSQL_USER=user MYSQL_PWD=password MYSQL_HOST="tcp(localhost:3306)" MYSQL_DATABASE=mydatabase go run .
# http://localhost:8080(フロントの http://localhost:5173 からの呼び出しを許可)
```

| 環境変数 | |
|---|---|
| `MYSQL_USER` `MYSQL_PWD` `MYSQL_HOST` `MYSQL_DATABASE` | DB の接続先 |
| `ALLOWED_ORIGIN` | フロントの URL(なければ `http://localhost:5173`) |
| `PORT` | なければ 8080 |
| `TRYON_MODEL` `TEXT_MODEL` | AI のモデル(なければ試着は `gemini-nano-banana-2.1`、文章は `gemini-3.5-flash`) |

ローカルでは Google Cloud の認証がないので、AI の機能は「準備ができていません」と返します(ほかの機能はすべて動きます)。

```bash
go vet ./...
go test ./...
```