create table if not exists users (
                                     id varchar(128) not null primary key,      -- Firebase のユーザー ID
                                     name varchar(50) not null,
                                     email varchar(255) not null,
                                     bio varchar(300) not null default '',      -- 自己紹介
                                     role varchar(10) not null default 'user',  -- user / admin(管理者)status
                                     height_cm int null,                         -- 身長(マイページのサイズの設定)
                                     usual_size varchar(5) not null default '',  -- いつものサイズ S / M / L / XL
                                     fit_preference varchar(10) not null default '', -- いつもの着方 tight / regular / loose
                                     created_at datetime not null default current_timestamp
);

create table if not exists items (
                                     id char(26) not null primary key,          -- ULID
                                     seller_id varchar(128) not null,
                                     title varchar(100) not null,
                                     description text not null,
                                     category varchar(10) not null default 'tops',  -- tops / bottoms
                                     subcategory varchar(20) not null default '', -- 小分類(knit・slacks など)
                                     color varchar(10) not null default '',       -- 色(black など)
                                     gender varchar(10) not null default 'unisex', -- mens / womens / unisex
                                     price int not null,
                                     size_label varchar(10) not null,           -- S / M / L / XL / フリー
                                     size_label varchar(10) not null,           -- S / M / L / XL / フリー
                                     item_condition varchar(10) not null default '',  -- 商品の状態(new / like_new / good / fair / poor / bad。古い商品は '')
                                     brand varchar(50) null,                    -- 任意
                                     length_cm int null,                        -- 着丈(トップス・任意)
                                     width_cm int null,                         -- 身幅(トップス・任意)
                                     shoulder_cm int null,                      -- 肩幅(トップス・任意)
                                     sleeve_cm int null,                        -- 袖丈(トップス・任意)
                                     inseam_cm int null,                        -- 股下(ボトムス・任意)
                                     rise_cm int null,                          -- 股上(ボトムス・任意)
                                     waist_min_cm int null,                     -- ウエスト周り 最小(ボトムス・任意)
                                     waist_max_cm int null,                     -- ウエスト周り 最大(伸びる場合だけ)
                                     hip_cm int null,                           -- ヒップ周り(ボトムス・任意)
                                     thigh_cm int null,                         -- もも周り(ボトムス・任意)
                                     hem_cm int null,                           -- 裾周り(ボトムス・任意)
                                     image_url varchar(1024) not null,
                                     status varchar(10) not null default 'on_sale',  -- on_sale / sold / hidden / pending(確認待ち)/ rejected(却下)/ deleted(出品者が削除)
                                     moderation_note varchar(200) not null default '', -- 確認待ち・却下の理由
                                     created_at datetime not null default current_timestamp,
                                     foreign key (seller_id) references users(id),
                                     index idx_items_created_at (created_at)
);

create table if not exists purchases (
                                         id char(26) not null primary key,
                                         item_id char(26) not null,
                                         buyer_id varchar(128) not null,
                                         shipped_at datetime null,              -- 発送した時刻
                                         received_at datetime null,             -- 受け取った時刻
                                         created_at datetime not null default current_timestamp,
                                         unique key uq_purchases_item (item_id),
                                         foreign key (item_id) references items(id),
                                         foreign key (buyer_id) references users(id),
                                         index idx_purchases_buyer (buyer_id, created_at)
);

create table if not exists messages (
                                        id char(26) not null primary key,
                                        item_id char(26) not null,
                                        asker_id varchar(128) not null,
                                        sender_id varchar(128) not null,
                                        body text not null,
                                        created_at datetime not null default current_timestamp,
                                        foreign key (item_id) references items(id),
                                        foreign key (asker_id) references users(id),
                                        foreign key (sender_id) references users(id),
                                        index idx_messages_thread (item_id, asker_id, id)
);

create table if not exists size_estimates (
                                              item_id char(26) not null primary key,     -- 1商品につき1件
                                              measures_json text not null,               -- [{"label":"着丈","cm":68}, ...]
                                              note varchar(300) not null,                -- AI が推定した根拠のひとこと
                                              created_at datetime not null default current_timestamp,
                                              foreign key (item_id) references items(id)
);

create table if not exists cart_items (
                                          user_id varchar(128) not null,
                                          item_id char(26) not null,
                                          created_at datetime not null default current_timestamp,
                                          primary key (user_id, item_id),            -- 同じ商品は1人1回だけ
                                          foreign key (user_id) references users(id),
                                          foreign key (item_id) references items(id),
                                          index idx_cart_user (user_id, created_at)
);

create table if not exists likes (
  user_id varchar(128) not null,
  item_id char(26) not null,
  created_at datetime not null default current_timestamp,
  primary key (user_id, item_id),            -- 同じ商品は1人1回だけ
  foreign key (user_id) references users(id),
  foreign key (item_id) references items(id),
  index idx_likes_item (item_id),            -- 商品ごとの数を数えるため
  index idx_likes_user (user_id, created_at)
);

create table if not exists thread_reads (
                                            user_id varchar(128) not null,
                                            item_id char(26) not null,
                                            asker_id varchar(128) not null,
                                            last_read_id char(26) not null,            -- 最後に読んだメッセージの id
                                            primary key (user_id, item_id, asker_id),  -- 1人 × 1つのやりとりにつき1行
                                            foreign key (user_id) references users(id),
                                            foreign key (item_id) references items(id)
);

create table if not exists offers (
                                      id char(26) not null primary key,
                                      item_id char(26) not null,
                                      buyer_id varchar(128) not null,
                                      price int not null,                        -- お願いした値段
                                      message varchar(500) not null,
                                      status varchar(10) not null default 'pending',  -- pending / accepted / declined / canceled
                                      reply varchar(500) null,                   -- 出品者の返事
                                      created_at datetime not null default current_timestamp,
                                      foreign key (item_id) references items(id),
                                      foreign key (buyer_id) references users(id),
                                      index idx_offers_item (item_id, status),
                                      index idx_offers_buyer (buyer_id, status)
);

create table if not exists notifications (
                                               id char(26) not null primary key,
                                               user_id varchar(128) not null,             -- 知らせる相手
                                               kind varchar(20) not null,                 -- price_drop など
                                               item_id char(26) not null,
                                               body varchar(300) not null,
                                               read_at datetime null,                     -- 読んだ時刻(まだなら null)
                                               created_at datetime not null default current_timestamp,
                                               foreign key (user_id) references users(id),
                                               foreign key (item_id) references items(id),
                                               index idx_notifications_user (user_id, id)
  );


create table if not exists reviews (
                                       id char(26) not null primary key,
                                       purchase_id char(26) not null,
                                       item_id char(26) not null,
                                       reviewer_id varchar(128) not null,       -- 評価した人
                                       reviewee_id varchar(128) not null,       -- 評価された人
                                       role varchar(10) not null,               -- 評価した人が buyer(購入者)か seller(出品者)か
                                       rating varchar(10) not null,             -- good / bad
                                       comment varchar(200) not null default '',
                                       created_at datetime not null default current_timestamp,
                                       unique key uq_reviews_purchase_reviewer (purchase_id, reviewer_id),
                                       index idx_reviews_reviewee (reviewee_id, created_at),
                                       foreign key (item_id) references items(id)
);

create table if not exists reports (
                                       id char(26) not null primary key,
                                       item_id char(26) not null,
                                       reporter_id varchar(128) not null,
                                       reason varchar(20) not null,              -- fake / inappropriate / personal / other
                                       comment varchar(200) not null default '',
                                       status varchar(10) not null default 'open',  -- open / resolved
                                       created_at datetime not null default current_timestamp,
                                       unique key uq_reports_item_reporter (item_id, reporter_id),
                                       index idx_reports_status (status, created_at),
                                       foreign key (item_id) references items(id)
);