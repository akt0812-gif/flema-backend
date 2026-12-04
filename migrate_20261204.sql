-- 12/4: 服の小分類と色を足す(今ある DB に1回だけ実行する)
alter table items
    add column subcategory varchar(20) not null default '' after category,
  add column color varchar(10) not null default '' after subcategory,
  add index idx_items_subcategory (subcategory),
  add index idx_items_color (color);

-- 今ある服は「その他トップス / その他パンツ」にしておく(色は編集画面で選ぶ)
update items set subcategory = if(category = 'bottoms', 'pants_other', 'tops_other') where subcategory = '';