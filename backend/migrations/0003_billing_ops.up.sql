-- 0003 月结对账单、主数据状态
BEGIN;

CREATE TABLE fin_statement (
    id               BIGSERIAL PRIMARY KEY,
    statement_no     VARCHAR(40) NOT NULL UNIQUE,
    owner_id         BIGINT NOT NULL REFERENCES base_owner(id),
    period           CHAR(7) NOT NULL,                 -- YYYY-MM
    storage_fee      NUMERIC(14, 2) NOT NULL,
    min_charge_topup NUMERIC(14, 2) NOT NULL DEFAULT 0,
    overflow_fee     NUMERIC(14, 2) NOT NULL DEFAULT 0,
    handling_fee     NUMERIC(14, 2) NOT NULL,
    total_amount     NUMERIC(14, 2) NOT NULL,
    detail           JSONB NOT NULL,                   -- 出账时的明细快照，事后改合同不影响已出账单
    status           VARCHAR(16) NOT NULL DEFAULT 'ISSUED', -- ISSUED / PAID / VOID
    issued_by        BIGINT NOT NULL,
    issued_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (owner_id, period)
);
ALTER TABLE fin_handling_charge ADD COLUMN statement_id BIGINT REFERENCES fin_statement(id);
ALTER TABLE base_sku ADD COLUMN status SMALLINT NOT NULL DEFAULT 1;

COMMIT;
