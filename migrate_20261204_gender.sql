-- 12/4: メンズ・レディース・男女兼用を足す(今ある DB に1回だけ実行する。今ある服は男女兼用になる)
alter table items
    add column gender varchar(10) not null default 'unisex' after color,
  add index idx_items_gender (gender);