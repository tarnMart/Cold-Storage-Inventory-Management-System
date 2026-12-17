-- 演示数据（开发/测试用）：密码均为 admin123
UPDATE base_owner SET unit_storage_rate=3.5, inbound_handling_rate=12, outbound_handling_rate=15 WHERE id=1;
INSERT INTO base_owner (owner_code, owner_name, billing_mode, unit_storage_rate, min_charge_days, inbound_handling_rate, outbound_handling_rate)
VALUES ('C001', '海联水产（代管）', 'DAILY_WEIGHT', 4.0, 15, 10, 10);

INSERT INTO base_cold_room (room_code, room_name, temp_zone, min_temp_c, max_temp_c, volume_m3, max_pallets, cost_weight_factor) VALUES
 ('CR-F01', '1号冷冻间', 'FROZEN', -20, -16, 1200, 200, 1.2),
 ('CR-C01', '1号保鲜间', 'CHILLED', 0, 4, 600, 80, 0.7);

INSERT INTO base_location (room_id, loc_code, loc_type, aisle_no, rack_no, level_no, pick_priority, svg_grid_x, svg_grid_y) VALUES
 (1, 'F01-A01-R01-L01', 'STORAGE',   'A01', 'R01', 1, 20, 0, 0),
 (1, 'F01-A01-R02-L01', 'PICK_FACE', 'A01', 'R02', 1, 10, 1, 0),
 (2, 'C01-A01-R01-L01', 'STORAGE',   'A01', 'R01', 1, 10, 0, 0);

INSERT INTO base_sku (owner_id, sku_code, sku_name, category_code, req_temp_zone, std_unit_weight_kg, tare_weight_kg, shelf_life_days) VALUES
 (1, 'BEEF-BRISKET', '冻牛腩 25kg/件', 'FROZEN_MEAT', 'FROZEN', 25.000, 0.500, 365),
 (2, 'SHRIMP-L',     '冻南美白虾 10kg/件', 'SEAFOOD', 'FROZEN', 10.000, 0.300, 540),
 (1, 'APPLE-FUJI',   '富士苹果 20kg/箱', 'PRODUCE', 'CHILLED', 20.000, 1.000, 120);

-- bcrypt('admin123')
INSERT INTO sys_user (username, display_name, password_hash, role) VALUES
 ('boss',  '老板', '$2a$10$gJAi0dNBHE5TFHUSn4otoOS.qTtlVUMljiFPj.PK8CCEIa3Rk6RIq', 'BOSS'),
 ('dock1', '磅房-小王', '$2a$10$gJAi0dNBHE5TFHUSn4otoOS.qTtlVUMljiFPj.PK8CCEIa3Rk6RIq', 'DOCK_CLERK');
