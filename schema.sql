-- flema のテーブル定義
-- 何度実行しても大丈夫なように、すでにあれば作らない(if not exists)

create table if not exists users (
                                     id varchar(128) not null primary key,  -- Firebase のユーザー ID
    name varchar(50) not null,
    email varchar(255) not null,
    created_at datetime not null default current_timestamp
    );

create table if not exists items (
                                     id char(26) not null primary key,      -- ULID
    seller_id varchar(128) not null,
    title varchar(100) not null,
    description text not null,
    price int not null,
    size_label varchar(10) not null,       -- S / M / L / XL / フリー(必須)
    brand varchar(50) null,                -- 任意
    length_cm int null,                    -- 着丈(任意)
    width_cm int null,                     -- 身幅(任意)
    shoulder_cm int null,                  -- 肩幅(任意)
    sleeve_cm int null,                    -- 袖丈(任意)
    image_url varchar(1024) not null,
    status varchar(10) not null default 'on_sale',  -- on_sale / sold
    created_at datetime not null default current_timestamp,
    foreign key (seller_id) references users(id),
    index idx_items_created_at (created_at)
    );