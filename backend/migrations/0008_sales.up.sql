-- 0008 进销存 · 销售订单（自营）：订单 → 分批转出库单（FEFO 配货）→ 过磅出库
BEGIN;
-- DRAFT 草稿 → APPROVED 已审批 → PARTIAL 部分发货 → SHIPPED 已发齐；CLOSED 手工关闭（客户不要剩余）；CANCELLED 作废
CREATE TABLE so_order (
    id               BIGSERIAL PRIMARY KEY,
    so_no            VARCHAR(40) NOT NULL UNIQUE,
    owner_id         BIGINT NOT NULL REFERENCES base_owner(id),
    customer_id      BIGINT NOT NULL REFERENCES base_partner(id),
    status           VARCHAR(10) NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'PARTIAL', 'SHIPPED', 'CLOSED', 'CANCELLED')),
    order_date       DATE NOT NULL,
    delivery_date    DATE,
    delivery_address VARCHAR(255),
    remark           VARCHAR(255),
    close_reason     VARCHAR(255),
    created_by       BIGINT NOT NULL REFERENCES sys_user(id),
    approved_by      BIGINT REFERENCES sys_user(id),
    approved_at      TIMESTAMPTZ,
    closed_by        BIGINT REFERENCES sys_user(id),
    closed_at        TIMESTAMPTZ,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_so_status ON so_order(status, order_date DESC);

-- 件数三段：已配货（在未发出库单里预占）+ 已发货 ≤ 订购；金额按出库实重 × 订单单价
CREATE TABLE so_order_line (
    id                 BIGSERIAL PRIMARY KEY,
    so_id              BIGINT NOT NULL REFERENCES so_order(id) ON DELETE CASCADE,
    line_no            INT NOT NULL,
    sku_id             BIGINT NOT NULL REFERENCES base_sku(id),
    order_qty          INT NOT NULL CHECK (order_qty > 0),
    unit_price         NUMERIC(10, 4) NOT NULL CHECK (unit_price > 0),
    allocated_qty      INT NOT NULL DEFAULT 0 CHECK (allocated_qty >= 0),
    shipped_qty        INT NOT NULL DEFAULT 0 CHECK (shipped_qty >= 0),
    shipped_weight_kg  NUMERIC(14, 3) NOT NULL DEFAULT 0 CHECK (shipped_weight_kg >= 0),
    shipped_amount     NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (shipped_amount >= 0),
    UNIQUE (so_id, line_no),
    UNIQUE (so_id, sku_id),            -- 同一商品合并为一行，转出库时按商品对行
    CHECK (allocated_qty + shipped_qty <= order_qty)
);

ALTER TABLE ob_order ADD COLUMN so_id BIGINT REFERENCES so_order(id);
ALTER TABLE ob_order ADD COLUMN customer_id BIGINT REFERENCES base_partner(id);
ALTER TABLE ob_allocation ADD COLUMN so_line_id BIGINT REFERENCES so_order_line(id);
CREATE INDEX idx_ob_order_so ON ob_order(so_id) WHERE so_id IS NOT NULL;

INSERT INTO sys_role_permission (role_code, perm_code) VALUES ('FINANCE', 'sales.view');
COMMIT;
