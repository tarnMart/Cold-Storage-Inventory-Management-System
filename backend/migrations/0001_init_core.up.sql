-- 0001 核心表结构（源自《产品说明与技术开发总文档》v2.0.0 第四部分）
BEGIN;
-- 1. 货主与计费合同主表 (内置 id=1 为自营内部默认货主)
CREATE TABLE base_owner (
    id                  BIGSERIAL PRIMARY KEY,
    owner_code          VARCHAR(32) NOT NULL UNIQUE,
    owner_name          VARCHAR(128) NOT NULL,
    is_self_operated    BOOLEAN NOT NULL DEFAULT FALSE,   -- TRUE:自营商贸 FALSE:3PL外部代管货主
    billing_mode        VARCHAR(24) NOT NULL DEFAULT 'DAILY_WEIGHT', -- DAILY_WEIGHT(按日按吨) / FIXED_PALLET(包托) / FIXED_AREA(包面积)
    unit_storage_rate   NUMERIC(12, 4) NOT NULL DEFAULT 0,-- 冷藏费单价 (元/吨·天 或 元/托·月)
    contract_pallets    INT NOT NULL DEFAULT 0,           -- 包仓约定托盘上限
    min_charge_days     INT NOT NULL DEFAULT 1,           -- 最低起租天数 (如行规不足15天按15天计)
    inbound_handling_rate  NUMERIC(12, 4) NOT NULL DEFAULT 0, -- 入库装卸费率 (元/吨)
    outbound_handling_rate NUMERIC(12, 4) NOT NULL DEFAULT 0, -- 出库装卸费率 (元/吨)
    contact_phone       VARCHAR(32),
    status              SMALLINT NOT NULL DEFAULT 1,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 2. 冷间与温区定义表
CREATE TABLE base_cold_room (
    id                  BIGSERIAL PRIMARY KEY,
    room_code           VARCHAR(32) NOT NULL UNIQUE,      -- 如 CR-F01
    room_name           VARCHAR(64) NOT NULL,             -- 如 1号深冷急冻间
    temp_zone           VARCHAR(16) NOT NULL,             -- DEEP_FREEZE(-25) / FROZEN(-18) / CHILLED(0~4) / STAGING(月台)
    min_temp_c          NUMERIC(5, 2) NOT NULL,
    max_temp_c          NUMERIC(5, 2) NOT NULL,
    volume_m3           NUMERIC(10, 2) NOT NULL,          -- 冷间有效容积 (用于总表电费一级分摊)
    max_pallets         INT NOT NULL DEFAULT 0,
    cost_weight_factor  NUMERIC(5, 2) NOT NULL DEFAULT 1.00, -- 温区制冷能耗权重 (-25℃取1.5, -18℃取1.2, 0~4℃取0.7)
    meter_device_id     VARCHAR(64),                      -- 独立智能电表ID (可为空)
    status              SMALLINT NOT NULL DEFAULT 1,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 3. 立体库位拓扑表 (支持 SVG 2D 平面热力图坐标映射)
CREATE TABLE base_location (
    id                  BIGSERIAL PRIMARY KEY,
    room_id             BIGINT NOT NULL REFERENCES base_cold_room(id),
    loc_code            VARCHAR(32) NOT NULL UNIQUE,      -- 如 F01-A01-R05-L01
    loc_type            VARCHAR(16) NOT NULL DEFAULT 'STORAGE', -- STORAGE / PICK_FACE(黄金拆零位) / STAGING
    aisle_no            VARCHAR(8),                       -- 巷道
    rack_no             VARCHAR(8),                       -- 排
    level_no            INT NOT NULL DEFAULT 1,           -- 层
    svg_grid_x          INT NOT NULL DEFAULT 0,           -- 2D 库位热力图 X 网格坐标
    svg_grid_y          INT NOT NULL DEFAULT 0,           -- 2D 库位热力图 Y 网格坐标
    pick_priority       INT NOT NULL DEFAULT 100,         -- 拣货路径优先级 (数值越小离月台越近)
    max_weight_kg       NUMERIC(10, 2) NOT NULL DEFAULT 1500.00,
    max_pallets         INT NOT NULL DEFAULT 1,
    is_locked           BOOLEAN NOT NULL DEFAULT FALSE    -- 局部动态盲盘锁或维修锁
);

-- 4. 双单位商品主档案表
CREATE TABLE base_sku (
    id                      BIGSERIAL PRIMARY KEY,
    owner_id                BIGINT NOT NULL REFERENCES base_owner(id),
    sku_code                VARCHAR(32) NOT NULL,
    sku_name                VARCHAR(128) NOT NULL,
    category_code           VARCHAR(32) NOT NULL,             -- FROZEN_MEAT / SEAFOOD / POULTRY / PRODUCE
    req_temp_zone           VARCHAR(16) NOT NULL,             -- 强制要求存储温区
    uom_qty                 VARCHAR(16) NOT NULL DEFAULT '件',
    is_catch_weight         BOOLEAN NOT NULL DEFAULT TRUE,    -- TRUE:非标抄码过磅品 FALSE:定重标品
    std_unit_weight_kg      NUMERIC(10, 3) NOT NULL,          -- 标准单件净重 (kg)
    tare_weight_kg          NUMERIC(10, 3) NOT NULL DEFAULT 0,-- 单件包装/周转筐标准皮重 (kg)
    weight_tolerance_pct    NUMERIC(5, 2) NOT NULL DEFAULT 5.00, -- 过磅浮动预警阈值 (%)
    std_monthly_shrink_pct  NUMERIC(5, 3) NOT NULL DEFAULT 0.300,-- 品类行业标准月自然干耗率基线 (%)
    shelf_life_days         INT NOT NULL,
    warn_days_before_exp    INT NOT NULL DEFAULT 30,
    UNIQUE(owner_id, sku_code)
);
-- 5. 批次主表 (贯穿效期、检疫溯源与自营采购成本)
CREATE TABLE inv_batch (
    id                  BIGSERIAL PRIMARY KEY,
    batch_no            VARCHAR(40) NOT NULL UNIQUE,      -- 如 B202612150001
    owner_id            BIGINT NOT NULL REFERENCES base_owner(id),
    sku_id              BIGINT NOT NULL REFERENCES base_sku(id),
    supplier_name       VARCHAR(128),
    inbound_order_no    VARCHAR(40) NOT NULL,
    prod_date           DATE NOT NULL,
    exp_date            DATE NOT NULL,
    inbound_date        DATE NOT NULL,
    carriage_temp_c     NUMERIC(5, 2),                    -- 到车车厢实测温度 (℃)
    cargo_center_temp_c NUMERIC(5, 2),                    -- 商品中心实测温度 (℃)
    quarantine_cert_no  VARCHAR(64),                      -- 动检证/报关单号
    unit_purchase_cost  NUMERIC(14, 4) NOT NULL DEFAULT 0,-- 采购入库成本单价 (元/kg，自营毛利核算用)
    ref_market_price    NUMERIC(14, 4) NOT NULL DEFAULT 0,-- 当前参考市场售价 (元/kg，用于压货盈亏平衡预警)
    init_qty            INT NOT NULL,
    init_weight_kg      NUMERIC(14, 3) NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_inv_batch_fefo ON inv_batch(owner_id, sku_id, exp_date ASC, inbound_date ASC);

-- 6. 实时库存余额表 (最小颗粒度：货主+商品+批次+库位+托盘LPN+状态)
CREATE TABLE inv_balance (
    id                  BIGSERIAL PRIMARY KEY,
    owner_id            BIGINT NOT NULL REFERENCES base_owner(id),
    sku_id              BIGINT NOT NULL REFERENCES base_sku(id),
    batch_id            BIGINT NOT NULL REFERENCES inv_batch(id),
    location_id         BIGINT NOT NULL REFERENCES base_location(id),
    lpn_code            VARCHAR(32) NOT NULL DEFAULT '',  -- 托盘条码 (LPN)
    inv_status          VARCHAR(16) NOT NULL DEFAULT 'AVAILABLE', -- AVAILABLE / HOLD / DAMAGED
    qty                 INT NOT NULL DEFAULT 0,
    locked_qty          INT NOT NULL DEFAULT 0,
    weight_kg           NUMERIC(14, 3) NOT NULL DEFAULT 0,
    locked_weight_kg    NUMERIC(14, 3) NOT NULL DEFAULT 0,
    version             INT NOT NULL DEFAULT 1,
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT chk_inv_qty_non_negative CHECK (qty >= 0 AND locked_qty >= 0 AND qty >= locked_qty),
    CONSTRAINT chk_inv_weight_non_negative CHECK (weight_kg >= 0 AND locked_weight_kg >= 0),
    UNIQUE(owner_id, sku_id, batch_id, location_id, lpn_code, inv_status)
);

-- 7. 双单位库存事务流水账 (追加写模式，含过磅防弊审计标记)
CREATE TABLE inv_ledger (
    id                  BIGSERIAL PRIMARY KEY,
    tx_no               VARCHAR(48) NOT NULL UNIQUE,      -- 全局幂等流水号
    tx_type             VARCHAR(24) NOT NULL,             -- INBOUND / OUTBOUND / MOVE / CYCLE_ADJUST / SHRINKAGE_AUTO / DAMAGE
    ref_order_no        VARCHAR(40) NOT NULL,
    owner_id            BIGINT NOT NULL,
    sku_id              BIGINT NOT NULL,
    batch_id            BIGINT NOT NULL,
    location_id         BIGINT NOT NULL,
    lpn_code            VARCHAR(32) NOT NULL DEFAULT '',
    before_qty          INT NOT NULL,
    change_qty          INT NOT NULL,
    after_qty           INT NOT NULL,
    before_weight_kg    NUMERIC(14, 3) NOT NULL,
    change_weight_kg    NUMERIC(14, 3) NOT NULL,
    after_weight_kg     NUMERIC(14, 3) NOT NULL,
    weight_source       VARCHAR(16) NOT NULL DEFAULT 'SCALE_AUTO', -- SCALE_AUTO(地磅直读) / MANUAL_INPUT(人工手输) / SYSTEM_CALC
    raw_scale_weight_kg NUMERIC(14, 3),                   -- 人工修改前的原始电子地磅读数留痕
    unit_sale_price     NUMERIC(14, 4),                   -- 若为销售出库，记录销售成交单价 (元/kg)
    operator_id         BIGINT NOT NULL,
    remark              VARCHAR(255),
    operated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_inv_ledger_batch_time ON inv_ledger(batch_id, operated_at DESC);
-- 8. 每日凌晨批次库存结存与成本分摊快照表 (每日 00:05 定时任务固化)
CREATE TABLE dw_daily_batch_snapshot (
    snap_date               DATE NOT NULL,
    owner_id                BIGINT NOT NULL,
    room_id                 BIGINT NOT NULL,
    sku_id                  BIGINT NOT NULL,
    batch_id                BIGINT NOT NULL,
    age_days                INT NOT NULL,                 -- 在库库龄(天)
    days_to_expire          INT NOT NULL,                 -- 剩余效期(天)
    eod_qty                 INT NOT NULL,                 -- 日终结存件数
    eod_weight_kg           NUMERIC(14, 3) NOT NULL,      -- 日终结存实重(kg)
    occupied_pallets        NUMERIC(8, 2) NOT NULL,       -- 占用托盘数
    daily_storage_fee       NUMERIC(12, 4) NOT NULL DEFAULT 0, -- 当日计提冷藏费(3PL应收或自营内部仓租)
    daily_elec_cost_alloc   NUMERIC(12, 4) NOT NULL DEFAULT 0, -- 当日穿透分摊的制冷电费成本(元)
    PRIMARY KEY (snap_date, batch_id, room_id)
);

-- 9. 装卸与增值作业费用流水表
CREATE TABLE fin_handling_charge (
    id                  BIGSERIAL PRIMARY KEY,
    charge_no           VARCHAR(40) NOT NULL UNIQUE,
    owner_id            BIGINT NOT NULL,
    batch_id            BIGINT,
    ref_order_no        VARCHAR(40) NOT NULL,
    charge_type         VARCHAR(24) NOT NULL,             -- INBOUND_UNLOAD / OUTBOUND_LOAD / FILM_WRAP / RELABEL / BLAST_FREEZE
    calc_basis_ton      NUMERIC(12, 3) NOT NULL,          -- 计费吨位或托数
    unit_rate           NUMERIC(12, 4) NOT NULL,
    amount              NUMERIC(14, 2) NOT NULL,
    occurred_date       DATE NOT NULL DEFAULT CURRENT_DATE,
    is_settled          BOOLEAN NOT NULL DEFAULT FALSE
);

-- 10. 冷间温湿度与智能电表高频时序超表 (TimescaleDB)
CREATE TABLE iot_room_telemetry (
    collected_at        TIMESTAMPTZ NOT NULL,
    room_id             BIGINT NOT NULL,
    temp_c              NUMERIC(5, 2) NOT NULL,
    humidity_pct        NUMERIC(5, 2),
    door_open           BOOLEAN NOT NULL DEFAULT FALSE,
    power_kwh_reading   NUMERIC(14, 3)
);
COMMIT;
