-- 0009 进销存 · 自营往来账：客户应收（销售出库生成）/ 供应商应付（采购收货生成）、收付款与核销、信用额度
BEGIN;
ALTER TABLE base_partner ADD COLUMN credit_limit NUMERIC(14, 2) NOT NULL DEFAULT 0 CHECK (credit_limit >= 0);  -- 0 = 不控制

-- 往来单据：一张出库单 / 一车收货一张；状态由已核销金额推导
CREATE TABLE fin_partner_bill (
    id           BIGSERIAL PRIMARY KEY,
    bill_no      VARCHAR(40) NOT NULL UNIQUE,
    direction    VARCHAR(2) NOT NULL CHECK (direction IN ('AR', 'AP')),
    partner_id   BIGINT NOT NULL REFERENCES base_partner(id),
    owner_id     BIGINT NOT NULL REFERENCES base_owner(id),
    source_type  VARCHAR(12) NOT NULL,                -- OUTBOUND 销售出库 / INBOUND 采购收货
    source_no    VARCHAR(40) NOT NULL,                -- 出库单号 / 批次号
    order_no     VARCHAR(40),                         -- 关联销售单 / 采购单号
    bill_date    DATE NOT NULL,
    due_date     DATE NOT NULL,
    amount       NUMERIC(14, 2) NOT NULL CHECK (amount > 0),
    paid_amount  NUMERIC(14, 2) NOT NULL DEFAULT 0,
    status       VARCHAR(8) NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN', 'PARTIAL', 'PAID')),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (direction, source_type, source_no),
    CHECK (paid_amount >= 0 AND paid_amount <= amount)
);
CREATE INDEX idx_pbill_open ON fin_partner_bill(direction, partner_id, owner_id, due_date) WHERE status <> 'PAID';

-- 收款（AR）/ 付款（AP）；未核销部分即预收 / 预付余额，新单据生成时自动冲抵
CREATE TABLE fin_partner_payment (
    id            BIGSERIAL PRIMARY KEY,
    payment_no    VARCHAR(40) NOT NULL UNIQUE,
    direction     VARCHAR(2) NOT NULL CHECK (direction IN ('AR', 'AP')),
    partner_id    BIGINT NOT NULL REFERENCES base_partner(id),
    owner_id      BIGINT NOT NULL REFERENCES base_owner(id),
    amount        NUMERIC(14, 2) NOT NULL CHECK (amount > 0),
    unapplied     NUMERIC(14, 2) NOT NULL CHECK (unapplied >= 0),
    method        VARCHAR(16) NOT NULL,               -- BANK / WECHAT / ALIPAY / CASH / OFFSET
    paid_on       DATE NOT NULL,
    remark        VARCHAR(255),
    status        VARCHAR(8) NOT NULL DEFAULT 'NORMAL' CHECK (status IN ('NORMAL', 'VOID')),
    void_reason   VARCHAR(255),
    operator_id   BIGINT NOT NULL REFERENCES sys_user(id),
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (unapplied <= amount)
);
CREATE INDEX idx_ppay_unapplied ON fin_partner_payment(direction, partner_id, owner_id) WHERE unapplied > 0 AND status = 'NORMAL';

CREATE TABLE fin_partner_alloc (
    id          BIGSERIAL PRIMARY KEY,
    payment_id  BIGINT NOT NULL REFERENCES fin_partner_payment(id),
    bill_id     BIGINT NOT NULL REFERENCES fin_partner_bill(id),
    amount      NUMERIC(14, 2) NOT NULL CHECK (amount > 0),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_palloc_bill ON fin_partner_alloc(bill_id);
CREATE INDEX idx_palloc_payment ON fin_partner_alloc(payment_id);

-- 超信用额度审批放行人（仅超级管理员）
ALTER TABLE so_order ADD COLUMN credit_override_by BIGINT REFERENCES sys_user(id);

INSERT INTO sys_role_permission (role_code, perm_code) VALUES
    ('FINANCE', 'partner_ar.view'), ('FINANCE', 'partner_ar.receive'), ('FINANCE', 'partner_ap.view'), ('FINANCE', 'partner_ap.pay'), ('FINANCE', 'partner_fin.void');
COMMIT;
