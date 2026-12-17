-- 0002 文档未覆盖但落地必需的表与防护
BEGIN;

-- 内置自营默认货主 id=1
INSERT INTO base_owner (id, owner_code, owner_name, is_self_operated)
VALUES (1, 'SELF', '内部自营', TRUE) ON CONFLICT DO NOTHING;
SELECT setval('base_owner_id_seq', GREATEST((SELECT MAX(id) FROM base_owner), 1));

CREATE TABLE sys_user (
    id            BIGSERIAL PRIMARY KEY,
    username      VARCHAR(64) NOT NULL UNIQUE,
    display_name  VARCHAR(64) NOT NULL,
    password_hash VARCHAR(128) NOT NULL,
    role          VARCHAR(24) NOT NULL,            -- BOSS / FINANCE / DOCK_CLERK / KEEPER / OWNER_PORTAL
    owner_id      BIGINT REFERENCES base_owner(id), -- OWNER_PORTAL 角色绑定的货主 (数据隔离)
    status        SMALLINT NOT NULL DEFAULT 1,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 出库单与 FEFO 预占明细 (软锁落点，过磅时据此硬扣)
CREATE TABLE ob_order (
    id             BIGSERIAL PRIMARY KEY,
    order_no       VARCHAR(40) NOT NULL UNIQUE,
    owner_id       BIGINT NOT NULL REFERENCES base_owner(id),
    customer_name  VARCHAR(128),
    vehicle_plate  VARCHAR(16),
    status         VARCHAR(16) NOT NULL DEFAULT 'ALLOCATED', -- ALLOCATED / SHIPPED / CANCELLED
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE ob_allocation (
    id                BIGSERIAL PRIMARY KEY,
    order_id          BIGINT NOT NULL REFERENCES ob_order(id),
    balance_id        BIGINT NOT NULL REFERENCES inv_balance(id),
    sku_id            BIGINT NOT NULL,
    batch_id          BIGINT NOT NULL,
    locked_qty        INT NOT NULL CHECK (locked_qty > 0),
    locked_weight_kg  NUMERIC(14, 3) NOT NULL,
    unit_sale_price   NUMERIC(14, 4),
    shipped           BOOLEAN NOT NULL DEFAULT FALSE
);

-- 幂等键落库兜底 (Redis 丢失时仍可防重)
CREATE TABLE sys_idempotency (
    idem_key     VARCHAR(64) PRIMARY KEY,
    route        VARCHAR(128) NOT NULL,
    status_code  INT NOT NULL,
    response     JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 园区每日电费 (一级分摊输入；有独立电表的冷间单独一行)
CREATE TABLE fin_daily_electricity (
    bill_date   DATE NOT NULL,
    room_id     BIGINT NOT NULL DEFAULT 0,   -- 0 = 共用总表
    kwh         NUMERIC(14, 3) NOT NULL,
    amount      NUMERIC(14, 4) NOT NULL,
    PRIMARY KEY (bill_date, room_id)
);

-- 流水表追加写：数据库层禁止 UPDATE/DELETE
CREATE FUNCTION fn_ledger_append_only() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'inv_ledger is append-only';
END $$ LANGUAGE plpgsql;
CREATE TRIGGER trg_ledger_append_only BEFORE UPDATE OR DELETE ON inv_ledger
  FOR EACH ROW EXECUTE FUNCTION fn_ledger_append_only();

CREATE INDEX idx_inv_balance_alloc ON inv_balance(owner_id, sku_id, inv_status) WHERE qty > locked_qty;
CREATE INDEX idx_ledger_operator_src ON inv_ledger(operator_id, weight_source, operated_at);

-- TimescaleDB 可选：扩展存在时才转超表
DO $$ BEGIN
  IF EXISTS (SELECT 1 FROM pg_available_extensions WHERE name = 'timescaledb') THEN
    CREATE EXTENSION IF NOT EXISTS timescaledb;
    PERFORM create_hypertable('iot_room_telemetry', 'collected_at', if_not_exists => TRUE);
  END IF;
END $$;

COMMIT;
