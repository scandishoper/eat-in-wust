-- Only loaded by cmd/local, after rebuilding an empty disposable cluster.
-- The numbered migrations contain an earlier announcement. Never show it in demos.
UPDATE announcements SET status = 'ARCHIVED', popup_enabled = false
WHERE slug = 'about-eat-in-wust-new-logo-2026-09';

INSERT INTO announcements (slug, status, title, summary, body, published_at)
VALUES ('local-demo', 'PUBLISHED', '欢迎试用本地演示', '从食堂和菜品开始逛逛。',
        '这里的菜单、价格和评价均为虚构。演示账号由本机共享，请只使用示例内容。退出服务会清除数据库和照片。', now());

INSERT INTO canteens (external_id, name, short_name, sort_order) VALUES
  ('demo-garden', '青禾食堂', '青禾食堂', 1),
  ('demo-lake', '云湖食堂', '云湖食堂', 2);

INSERT INTO floors (external_id, canteen_id, name, level)
SELECT v.id, c.id, v.name, v.level FROM (VALUES
  ('garden-ground', 'demo-garden', '一楼', 1),
  ('garden-upper', 'demo-garden', '二楼', 2),
  ('lake-ground', 'demo-lake', '一楼', 1)
) AS v(id, hall, name, level) JOIN canteens c ON c.external_id = v.hall;

INSERT INTO stalls (external_id, floor_id, name, primary_category, address, open_time)
SELECT v.id, f.id, v.name, v.kind::stall_primary_category, v.address, '07:00–19:00' FROM (VALUES
  ('garden-noodles', 'garden-ground', '一碗面', 'noodles', '青禾食堂一楼 03 号窗口'),
  ('garden-rice', 'garden-upper', '小禾盖饭', 'rice', '青禾食堂二楼 08 号窗口'),
  ('lake-breakfast', 'lake-ground', '早安小铺', 'snack', '云湖食堂一楼 02 号窗口'),
  ('lake-noodles', 'lake-ground', '清汤面馆', 'noodles', '云湖食堂一楼 05 号窗口')
) AS v(id, floor, name, kind, address) JOIN floors f ON f.external_id = v.floor;

INSERT INTO dishes (external_id, stall_id, name, price, category, description, sort_order)
SELECT v.id, s.id, v.name, v.price, v.category, v.description, v.rank FROM (VALUES
  ('sesame-noodles', 'garden-noodles', '芝麻热干面', 5.50, '粉面', '芝麻酱、葱花和脆萝卜丁。', 1),
  ('tomato-noodles', 'garden-noodles', '番茄鸡蛋面', 8, '粉面', '酸甜汤底，现煮细面。', 2),
  ('tomato-rice', 'garden-rice', '番茄鸡蛋盖饭', 9.50, '米饭', '番茄炒蛋搭配米饭和时蔬。', 1),
  ('mushroom-rice', 'garden-rice', '香菇青菜饭', 8, '米饭', '时蔬与香菇，清淡少油。', 2),
  ('potato-rice', 'garden-rice', '土豆烧牛肉盖饭', 14, '米饭', '土豆软糯，配一份青菜。', 3),
  ('rice-roll', 'lake-breakfast', '糯米烧麦', 4, '小吃', '每份两只，早餐时段供应。', 1),
  ('bean-skin', 'lake-breakfast', '三鲜豆皮', 7, '小吃', '外皮酥脆，糯米软香。', 2),
  ('lake-tomato', 'lake-noodles', '番茄鸡蛋面', 7, '粉面', '宽面配清汤，另加少许葱花。', 1)
) AS v(id, stall, name, price, category, description, rank) JOIN stalls s ON s.external_id = v.stall;

INSERT INTO users (nickname) VALUES ('演示同学甲'), ('演示同学乙'), ('演示同学丙');

INSERT INTO ratings (user_id, dish_id, score)
SELECT u.id, d.id, v.score FROM (VALUES
  ('演示同学甲', 'sesame-noodles', 4.5), ('演示同学乙', 'sesame-noodles', 5),
  ('演示同学丙', 'sesame-noodles', 4), ('演示同学甲', 'tomato-rice', 4),
  ('演示同学乙', 'rice-roll', 3.5), ('演示同学丙', 'lake-tomato', 4)
) AS v(student, dish, score)
JOIN users u ON u.nickname = v.student JOIN dishes d ON d.external_id = v.dish;

INSERT INTO comments (user_id, dish_id, content, rating_snapshot)
SELECT u.id, d.id, '芝麻酱很香，趁热拌开更好吃。', 4.5
FROM users u CROSS JOIN dishes d
WHERE u.nickname = '演示同学甲' AND d.external_id = 'sesame-noodles';
UPDATE comments SET status = 'PUBLISHED', published_at = now()
WHERE user_id = (SELECT id FROM users WHERE nickname = '演示同学甲');

INSERT INTO homepage_layouts (scope_key, draft, published)
VALUES ('all', '{}', '{"recommendationMode":"MIXED","dishIds":["sesame-noodles","tomato-rice","rice-roll"],"stallMode":"DEFAULT","stallIds":[]}');
