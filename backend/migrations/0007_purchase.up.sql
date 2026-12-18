-- 0007 进销存 · 往来单位与采购订单
BEGIN;
CREATE TABLE base_partner (
    id              BIGSERIAL PRIMARY KEY,
    partner_code    VARCHAR(32) NOT NULL UNIQUE,
    partner_name    VARCHAR(128) NOT NULL UNIQUE,
    partner_type    VARCHAR(10) NOT NULL CHECK (partner_type IN ('SUPPLIER', 'CUSTOMER', 'BOTH')),
    contact_name    VARCHAR(32),
    contact_phone   VARCHAR(32),
    address         VARCHAR(255),
    tax_no          VARCHAR(32),               -- 统一社会信用代码 / 税号
    payment_days    INT NOT NULL DEFAULT 30 CHECK (payment_days BETWEEN 0 AND 365),  -- 账期
    remark          VARCHAR(255),
    status          SMALLINT NOT NULL DEFAULT 1,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 采购订单：DRAFT 草稿 → APPROVED 已审批 → PARTIAL 部分到货 → RECEIVED 已收齐；CLOSED 手工关闭（少送）；CANCELLED 作废
CREATE TABLE pur_order (
    id              BIGSERIAL PRIMARY KEY,
    po_no           VARCHAR(40) NOT NULL UNIQUE,
    owner_id        BIGINT NOT NULL REFERENCES base_owner(id),
    supplier_id     BIGINT NOT NULL REFERENCES base_partner(id),
    status          VARCHAR(10) NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'PARTIAL', 'RECEIVED', 'CLOSED', 'CANCELLED')),
    order_date      DATE NOT NULL,
    expected_date   DATE,
    remark          VARCHAR(255),
    close_reason    VARCHAR(255),
    created_by      BIGINT NOT NULL REFERENCES sys_user(id),
    approved_by     BIGINT REFERENCES sys_user(id),
    approved_at     TIMESTAMPTZ,
    closed_by       BIGINT REFERENCES sys_user(id),
    closed_at       TIMESTAMPTZ,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_po_status ON pur_order(status, order_date DESC);

-- 冷链按件下单、按实重结算：单价为 元/kg，金额按到货实重结算（下单时按标准件重预估）
CREATE TABLE pur_order_line (
    id                  BIGSERIAL PRIMARY KEY,
    po_id               BIGINT NOT NULL REFERENCES pur_order(id) ON DELETE CASCADE,
    line_no             INT NOT NULL,
    sku_id              BIGINT NOT NULL REFERENCES base_sku(id),
    order_qty           INT NOT NULL CHECK (order_qty > 0),
    est_weight_kg       NUMERIC(14, 3) NOT NULL CHECK (est_weight_kg >= 0),
    unit_price          NUMERIC(10, 4) NOT NULL CHECK (unit_price > 0),
    received_qty        INT NOT NULL DEFAULT 0 CHECK (received_qty >= 0),
    received_weight_kg  NUMERIC(14, 3) NOT NULL DEFAULT 0 CHECK (received_weight_kg >= 0),
    UNIQUE (po_id, line_no),
    CHECK (received_qty <= order_qty)
);

ALTER TABLE inv_batch ADD COLUMN po_line_id BIGINT REFERENCES pur_order_line(id);
ALTER TABLE inv_batch ADD COLUMN supplier_id BIGINT REFERENCES base_partner(id);
CREATE INDEX idx_batch_po_line ON inv_batch(po_line_id) WHERE po_line_id IS NOT NULL;

-- 新权限点：财务可查看采购单（核对成本与应付）
INSERT INTO sys_role_permission (role_code, perm_code) VALUES ('FINANCE', 'purchase.view');
COMMIT;
