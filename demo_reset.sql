-- Demo Day 用: デモ中に買われた服を「販売中」に戻す(Cloud SQL の hackathon で実行する)
--
-- 時刻は UTC(日本時間 - 9時間)。'2026-12-11 15:00:00' = 日本時間の 12/12 0:00。
-- この時刻より後の購入だけを取り消す(前から SOLD の「ニット(紺)」はそのまま)。
-- 試すときは、3か所の時刻を「試した日の日本時間 0:00」に変える(例: 12/2 なら '2026-12-01 15:00:00')。
--
-- 上から1つずつ選んで実行する。

-- 1. 戻す服を確認する(ここに出た服が販売中に戻る)
select i.title, p.created_at
from purchases p
join items i on i.id = p.item_id
where p.created_at >= '2026-12-11 15:00:00';

-- 2. 販売中に戻す
update items
set status = 'on_sale'
where id in (select item_id from purchases where created_at >= '2026-12-11 15:00:00');

-- 2.5 評価を消す(3 の前に実行する)
delete from reviews
where purchase_id in (select id from purchases where created_at >= '2026-12-11 15:00:00');
-- 3. 購入履歴を消す(2 のあとに実行する)
delete from purchases
where created_at >= '2026-12-11 15:00:00';
