-- 12/7: 商品の状態(メルカリと同じ6段階)を選べるようにする
-- condition は MySQL の予約語なので、item_condition という名前にする
-- (status に 'deleted' を入れるのは、今の varchar(10) のままで入るので変更なし)
alter table items
    add column item_condition varchar(10) not null default '' after size_label;