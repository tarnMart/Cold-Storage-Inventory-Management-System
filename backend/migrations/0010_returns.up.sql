-- 0010 进销存 · 退货：销售退货（客户退回 → 待检入库 → 质检放行 / 报损，冲减应收）与采购退货（退给供应商出库，冲减应付）
BEGIN;
-- 销售退货：DRAFT → APPROVED → RECEIVED（已收货待检）→ COMPLETED（全部质检完）；CANCELLED
-- 采购退货：DRAFT → APPROVED（锁定库存）→ COMPLETED（已出库）；CANCELLED（释放锁定）
CREATE TABLE ret_order (
    id             BIGSERIAL PRIMARY KEY,
    return_no      VARCHAR(40) NOT NULL UNIQUE,
    direction      VARCHAR(8) NOT NULL CHECK (direction IN ('SALES', 'PURCHASE')),
    owner_id       BIGINT NOT NULL REFERENCES base_owner(id),
    partner_id     BIGINT NOT NULL REFERENCES base_partner(id),
    ref_order_no   VARCHAR(40),                  -- 销售退货：原出库单号
    status         VARCHAR(10) NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT', 'APPROVED', 'RECEIVED', 'COMPLETED', 'CANCELLED')),
    reason         VARCHAR(32) NOT NULL,          -- 质量问题 / 包装破损 / 温度异常 / 错发多发 / 客户原因 …
    remark         VARCHAR(255),
    amount         NUMERIC(14, 2),                -- 冲减往来金额（收货 / 出库后按实重确定）
    created_by     BIGINT NOT NULL REFERENCES sys_user(id),
    approved_by    BIGINT REFERENCES sys_user(id),
    approved_at    TIMESTAMPTZ,
    done_by        BIGINT REFERENCES sys_user(id),  -- 收货 / 出库人
    done_at        TIMESTAMPTZ,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_ret_status ON ret_order(direction, status, created_at DESC);
CREATE INDEX idx_ret_ref ON ret_order(ref_order_no) WHERE ref_order_no IS NOT NULL;

CREATE TABLE ret_order_line (
    id            BIGSERIAL PRIMARY KEY,
    return_id     BIGINT NOT NULL REFERENCES ret_order(id) ON DELETE CASCADE,
    line_no       INT NOT NULL,
    sku_id        BIGINT NOT NULL REFERENCES base_sku(id),
    batch_id      BIGINT NOT NULL REFERENCES inv_batch(id),
    balance_id    BIGINT REFERENCES inv_balance(id),    -- 采购退货：出库托盘；销售退货：收货后新建的待检托盘
    qty           INT NOT NULL CHECK (qty > 0),
    unit_price    NUMERIC(14, 4) NOT NULL,              -- 销售退货：原售价；采购退货：采购单价
    locked_weight_kg NUMERIC(14, 3),                    -- 采购退货审批时锁定重量
    weight_kg     NUMERIC(14, 3),                       -- 实际过磅净重
    amount        NUMERIC(14, 2),
    lpn_code      VARCHAR(40),
    location_id   BIGINT REFERENCES base_location(id),
    qc_result     VARCHAR(4) CHECK (qc_result IN ('PASS', 'FAIL')),
    qc_remark     VARCHAR(255),
    qc_by         BIGINT REFERENCES sys_user(id),
    qc_at         TIMESTAMPTZ,
    UNIQUE (return_id, line_no)
);
CREATE INDEX idx_retline_batch ON ret_order_line(batch_id);

-- 退货冲抵记在收付款表（method = RETURN），复用按到期日核销与余额冲抵；source_no 指向退货单
ALTER TABLE fin_partner_payment ADD COLUMN source_no VARCHAR(40);
CREATE UNIQUE INDEX uq_ppay_return_source ON fin_partner_payment(source_no) WHERE method = 'RETURN';

INSERT INTO sys_role_permission (role_code, perm_code) VALUES ('KEEPER', 'return.qc');
COMMIT;
