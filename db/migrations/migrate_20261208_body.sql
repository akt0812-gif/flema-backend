-- 12/8: マイページの「サイズの設定」(身長・いつものサイズ・いつもの着方)を保存する
-- 服のページの「自分に合うか AI に聞く」に、最初から入る。本人にだけ返す
alter table users
    add column height_cm int null after role,
  add column usual_size varchar(5) not null default '' after height_cm,
  add column fit_preference varchar(10) not null default '' after usual_size;