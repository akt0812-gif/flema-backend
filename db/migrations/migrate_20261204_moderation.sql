-- 12/4: 出品の AI チェック(確認待ち・却下)、管理者のロール、通報を足す(今ある DB に1回だけ実行する)
alter table users
    add column role varchar(10) not null default 'user' after bio;      -- user / admin

alter table items
    add column moderation_note varchar(200) not null default '' after status;  -- 確認待ち・却下の理由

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