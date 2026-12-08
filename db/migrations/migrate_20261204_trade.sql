-- 12/4: 取引の流れ(発送・受け取り)と評価、自己紹介を足す(今ある DB に1回だけ実行する)
alter table purchases
    add column shipped_at datetime null after buyer_id,
  add column received_at datetime null after shipped_at;

alter table users
    add column bio varchar(300) not null default '' after email;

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