-- 0004 对账单收款（应收账款）
BEGIN;
ALTER TABLE fin_statement ADD COLUMN paid_amount NUMERIC(14, 2) NOT NULL DEFAULT 0;
ALTER TABLE fin_statement ADD COLUMN due_date DATE;
UPDATE fin_statement SET due_date = (issued_at::date + 30) WHERE due_date IS NULL;
ALTER TABLE fin_statement ALTER COLUMN due_date SET NOT NULL;
ALTER TABLE fin_statement ADD CONSTRAINT chk_paid_range CHECK (paid_amount >= 0 AND paid_amount <= total_amount);
-- 作废后同货主同账期可重新出账：唯一约束只约束未作废账单
ALTER TABLE fin_statement DROP CONSTRAINT fin_statement_owner_id_period_key;
CREATE UNIQUE INDEX uq_statement_owner_period_active ON fin_statement(owner_id, period) WHERE status <> 'VOID';

CREATE TABLE fin_receipt (
    id            BIGSERIAL PRIMARY KEY,
    receipt_no    VARCHAR(40) NOT NULL UNIQUE,
    statement_id  BIGINT NOT NULL REFERENCES fin_statement(id),
    amount        NUMERIC(14, 2) NOT NULL CHECK (amount > 0),
    method        VARCHAR(16) NOT NULL,          -- BANK / WECHAT / ALIPAY / CASH / OFFSET
    received_on   DATE NOT NULL,
    remark        VARCHAR(255),
    operator_id   BIGINT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_receipt_statement ON fin_receipt(statement_id);
COMMIT;
