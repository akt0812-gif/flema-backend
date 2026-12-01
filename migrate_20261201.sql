-- 12/1: ボトムスの実寸と、AI による実寸の目安を足す(今ある DB に1回だけ実行する)

create table if not exists size_estimates (
                                              item_id char(26) not null primary key,
    measures_json text not null,
    note varchar(300) not null,
    created_at datetime not null default current_timestamp,
    foreign key (item_id) references items(id)
    );

alter table items
    add column category varchar(10) not null default 'tops' after description,
  add column inseam_cm int null after sleeve_cm,
  add column rise_cm int null after inseam_cm,
  add column waist_min_cm int null after rise_cm,
  add column waist_max_cm int null after waist_min_cm,
  add column hip_cm int null after waist_max_cm,
  add column thigh_cm int null after hip_cm,
  add column hem_cm int null after thigh_cm;

-- すでに出品したスラックスを、ボトムスにする
update items set category = 'bottoms' where title like '%スラックス%';