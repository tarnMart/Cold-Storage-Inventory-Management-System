package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

type BillingService struct{ DB *pgxpool.Pool }

type StatementLine struct {
	Kind   string          `json:"kind"` // STORAGE / MIN_TOPUP / OVERFLOW / HANDLING
	Ref    string          `json:"ref"`
	Desc   string          `json:"desc"`
	Basis  string          `json:"basis"`
	Amount decimal.Decimal `json:"amount"`
}

type Statement struct {
	OwnerID     int64           `json:"owner_id"`
	OwnerName   string          `json:"owner_name"`
	Period      string          `json:"period"`
	BillingMode string          `json:"billing_mode"`
	StorageFee  decimal.Decimal `json:"storage_fee"`
	MinTopUp    decimal.Decimal `json:"min_charge_topup"`
	OverflowFee decimal.Decimal `json:"overflow_fee"`
	HandlingFee decimal.Decimal `json:"handling_fee"`
	Total       decimal.Decimal `json:"total_amount"`
	Lines       []StatementLine `json:"lines"`
	Issued      *IssuedInfo     `json:"issued,omitempty"`
	chargeIDs   []int64
}

type IssuedInfo struct {
	StatementNo string    `json:"statement_no"`
	IssuedAt    time.Time `json:"issued_at"`
	Status      string    `json:"status"`
}

type StatementReq struct {
	OwnerID int64  `json:"owner_id"`
	Period  string `json:"period"` // YYYY-MM
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Build 计算（不落库）。已出账则直接返回出账时的快照，保证账单不可被事后改动。
func (s *BillingService) Build(ctx context.Context, r StatementReq) (*Statement, error) {
	return s.build(ctx, s.DB, r)
}

func (s *BillingService) build(ctx context.Context, q querier, r StatementReq) (*Statement, error) {
	start, err := time.Parse("2006-01", r.Period)
	if err != nil {
		return nil, biz("账期格式应为 YYYY-MM")
	}
	end := start.AddDate(0, 1, 0)
	days := int(end.Sub(start).Hours() / 24)

	st := &Statement{OwnerID: r.OwnerID, Period: r.Period}
	var self bool
	var rate decimal.Decimal
	var contract, minDays int
	if err := q.QueryRow(ctx, `SELECT owner_name, is_self_operated, billing_mode, unit_storage_rate, contract_pallets, min_charge_days FROM base_owner WHERE id=$1`, r.OwnerID).
		Scan(&st.OwnerName, &self, &st.BillingMode, &rate, &contract, &minDays); err != nil {
		return nil, biz("货主不存在")
	}
	if self {
		return nil, biz("自营货主为内部核算，不出具对账单")
	}
	var detail []byte
	var issued IssuedInfo
	err = q.QueryRow(ctx, `SELECT statement_no, issued_at, status, detail FROM fin_statement WHERE owner_id=$1 AND period=$2 AND status<>'VOID'`, r.OwnerID, r.Period).
		Scan(&issued.StatementNo, &issued.IssuedAt, &issued.Status, &detail)
	if err == nil {
		var saved Statement
		if err := json.Unmarshal(detail, &saved); err != nil {
			return nil, err
		}
		saved.Issued = &issued
		return &saved, nil
	} else if err != pgx.ErrNoRows {
		return nil, err
	}

	switch st.BillingMode {
	case "DAILY_WEIGHT":
		rows, err := q.Query(ctx, `SELECT ib.batch_no, s.sku_name, COUNT(DISTINCT d.snap_date)::int, SUM(d.daily_storage_fee), AVG(d.eod_weight_kg)
			FROM dw_daily_batch_snapshot d JOIN inv_batch ib ON ib.id=d.batch_id JOIN base_sku s ON s.id=d.sku_id
			WHERE d.owner_id=$1 AND d.snap_date >= $2 AND d.snap_date < $3 GROUP BY ib.batch_no, s.sku_name ORDER BY ib.batch_no`, r.OwnerID, start, end)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var bn, name string
			var n int
			var fee, avgW decimal.Decimal
			if err := rows.Scan(&bn, &name, &n, &fee, &avgW); err != nil {
				rows.Close()
				return nil, err
			}
			fee = fee.Round(2)
			st.StorageFee = st.StorageFee.Add(fee)
			st.Lines = append(st.Lines, StatementLine{Kind: "STORAGE", Ref: bn, Desc: name,
				Basis: n2s(n) + " 天 × 日均 " + avgW.Div(decimal.NewFromInt(1000)).Round(3).String() + " 吨 × " + rate.String() + " 元/吨·天", Amount: fee})
		}
		rows.Close()

		// 本期出清（最后一笔出库/干耗在本期，且全部库位已无件数）的批次做最低起租补差
		crow, err := q.Query(ctx, `SELECT ib.id, ib.batch_no, ib.init_weight_kg,
				(SELECT COUNT(DISTINCT snap_date) FROM dw_daily_batch_snapshot WHERE batch_id=ib.id)::int,
				COALESCE((SELECT SUM(daily_storage_fee) FROM dw_daily_batch_snapshot WHERE batch_id=ib.id),0)
			FROM inv_batch ib
			WHERE ib.owner_id=$1
			  AND NOT EXISTS (SELECT 1 FROM inv_balance b WHERE b.batch_id=ib.id AND b.qty>0)
			  AND (SELECT MAX(operated_at) FROM inv_ledger l WHERE l.batch_id=ib.id AND l.tx_type='OUTBOUND') >= $2
			  AND (SELECT MAX(operated_at) FROM inv_ledger l WHERE l.batch_id=ib.id AND l.tx_type='OUTBOUND') < $3
			ORDER BY ib.batch_no`, r.OwnerID, start, end)
		if err != nil {
			return nil, err
		}
		for crow.Next() {
			var b domain.ClearedBatch
			var bn string
			if err := crow.Scan(&b.BatchID, &bn, &b.InitWeightKg, &b.ChargedDays, &b.ChargedFee); err != nil {
				crow.Close()
				return nil, err
			}
			if v := domain.MinChargeTopUpFor(b, minDays, rate); v.IsPositive() {
				st.MinTopUp = st.MinTopUp.Add(v)
				st.Lines = append(st.Lines, StatementLine{Kind: "MIN_TOPUP", Ref: bn, Desc: "最低起租补差",
					Basis: "已计 " + n2s(b.ChargedDays) + " 天，合同最低 " + n2s(minDays) + " 天", Amount: v})
			}
		}
		crow.Close()

	case "FIXED_PALLET":
		st.StorageFee = rate.Mul(decimal.NewFromInt(int64(contract))).Round(2)
		st.Lines = append(st.Lines, StatementLine{Kind: "STORAGE", Ref: r.Period, Desc: "包仓托位月租",
			Basis: n2s(contract) + " 托 × " + rate.String() + " 元/托·月", Amount: st.StorageFee})
		prow, err := q.Query(ctx, `SELECT SUM(occupied_pallets) FROM dw_daily_batch_snapshot WHERE owner_id=$1 AND snap_date >= $2 AND snap_date < $3
			GROUP BY snap_date ORDER BY snap_date`, r.OwnerID, start, end)
		if err != nil {
			return nil, err
		}
		var daily []decimal.Decimal
		peak := decimal.Zero
		for prow.Next() {
			var p decimal.Decimal
			if err := prow.Scan(&p); err != nil {
				prow.Close()
				return nil, err
			}
			daily = append(daily, p)
			peak = decimal.Max(peak, p)
		}
		prow.Close()
		if v := domain.PalletOverflowFee(daily, contract, rate, days); v.IsPositive() {
			st.OverflowFee = v
			st.Lines = append(st.Lines, StatementLine{Kind: "OVERFLOW", Ref: r.Period, Desc: "超仓临时托位费", Basis: "峰值 " + peak.String() + " 托，超出部分按日计", Amount: v})
		}

	case "FIXED_AREA":
		st.StorageFee = rate.Round(2)
		st.Lines = append(st.Lines, StatementLine{Kind: "STORAGE", Ref: r.Period, Desc: "包面积月租", Basis: "合同月租", Amount: st.StorageFee})
	}

	hrow, err := q.Query(ctx, `SELECT id, charge_type, ref_order_no, calc_basis_ton, unit_rate, amount, occurred_date FROM fin_handling_charge
		WHERE owner_id=$1 AND occurred_date >= $2 AND occurred_date < $3 AND statement_id IS NULL ORDER BY occurred_date, id`, r.OwnerID, start, end)
	if err != nil {
		return nil, err
	}
	names := map[string]string{"INBOUND_UNLOAD": "入库装卸", "OUTBOUND_LOAD": "出库装卸", "FILM_WRAP": "缠膜", "RELABEL": "贴标", "BLAST_FREEZE": "速冻"}
	for hrow.Next() {
		var id int64
		var typ, ref string
		var ton, unit, amt decimal.Decimal
		var dt time.Time
		if err := hrow.Scan(&id, &typ, &ref, &ton, &unit, &amt, &dt); err != nil {
			hrow.Close()
			return nil, err
		}
		st.chargeIDs = append(st.chargeIDs, id)
		st.HandlingFee = st.HandlingFee.Add(amt)
		st.Lines = append(st.Lines, StatementLine{Kind: "HANDLING", Ref: ref, Desc: names[typ] + " " + dt.Format("01-02"),
			Basis: ton.String() + " 吨 × " + unit.String() + " 元/吨", Amount: amt})
	}
	hrow.Close()
	st.Total = st.StorageFee.Add(st.MinTopUp).Add(st.OverflowFee).Add(st.HandlingFee).Round(2)
	if st.Lines == nil {
		st.Lines = []StatementLine{}
	}
	return st, nil
}

// Issue 确认出账：在事务内重算并固化明细快照，装卸费绑定到账单防止重复计费；同一货主同一账期只能出一次。
func (s *BillingService) Issue(ctx context.Context, actorID int64, r StatementReq) (*Statement, error) {
	var out *Statement
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		// 串行化同一货主出账
		if _, err := tx.Exec(ctx, `SELECT 1 FROM base_owner WHERE id=$1 FOR UPDATE`, r.OwnerID); err != nil {
			return err
		}
		st, err := s.build(ctx, tx, r)
		if err != nil {
			return err
		}
		if st.Issued != nil {
			return biz("该货主 %s 账期已出账（%s）", r.Period, st.Issued.StatementNo)
		}
		start, _ := time.Parse("2006-01", r.Period)
		if !start.AddDate(0, 1, 0).Before(time.Now().AddDate(0, 0, 1)) {
			return biz("账期尚未结束，不能出账（可先预览）")
		}
		detail, _ := json.Marshal(st)
		issuedAt := nowFrom(ctx)
		no := newNoAt("ST", issuedAt)
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO fin_statement (statement_no, owner_id, period, storage_fee, min_charge_topup, overflow_fee, handling_fee, total_amount, detail, issued_by, issued_at, due_date)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`, no, r.OwnerID, r.Period, st.StorageFee, st.MinTopUp, st.OverflowFee, st.HandlingFee, st.Total, detail, actorID,
			issuedAt, issuedAt.AddDate(0, 0, paymentTermDays)).Scan(&id); err != nil {
			return dbErr(err, "对账单")
		}
		if len(st.chargeIDs) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE fin_handling_charge SET statement_id=$1 WHERE id = ANY($2)`, id, st.chargeIDs); err != nil {
				return err
			}
		}
		st.Issued = &IssuedInfo{StatementNo: no, IssuedAt: issuedAt, Status: "ISSUED"}
		out = st
		return nil
	})
	return out, err
}

func n2s(n int) string { return decimal.NewFromInt(int64(n)).String() }

// paymentTermDays 账期：出账后 30 天到期
const paymentTermDays = 30

var validPayMethods = map[string]bool{"BANK": true, "WECHAT": true, "ALIPAY": true, "CASH": true, "OFFSET": true}

type ReceiptReq struct {
	StatementNo string          `json:"statement_no"`
	Amount      decimal.Decimal `json:"amount"`
	Method      string          `json:"method"`
	ReceivedOn  string          `json:"received_on"`
	Remark      string          `json:"remark"`
}

type ReceiptResp struct {
	StatementNo string          `json:"statement_no"`
	PaidAmount  decimal.Decimal `json:"paid_amount"`
	Outstanding decimal.Decimal `json:"outstanding"`
	Status      string          `json:"status"`
}

// Receive 登记收款：支持分次收款，不允许超收；全部收齐置 PAID。
func (s *BillingService) Receive(ctx context.Context, actorID int64, r ReceiptReq) (*ReceiptResp, error) {
	if !r.Amount.IsPositive() {
		return nil, biz("收款金额必须大于 0")
	}
	if !validPayMethods[r.Method] {
		return nil, biz("收款方式非法")
	}
	on, err := time.Parse("2006-01-02", r.ReceivedOn)
	if err != nil {
		return nil, biz("收款日期格式错误")
	}
	resp := &ReceiptResp{StatementNo: r.StatementNo}
	err = inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var id int64
		var total, paid decimal.Decimal
		var status string
		var issued time.Time
		if err := tx.QueryRow(ctx, `SELECT id, total_amount, paid_amount, status, issued_at::date FROM fin_statement WHERE statement_no=$1 FOR UPDATE`, r.StatementNo).
			Scan(&id, &total, &paid, &status, &issued); err != nil {
			return biz("对账单不存在")
		}
		if status == "VOID" || status == "PAID" {
			return biz("对账单状态为 %s，不能收款", status)
		}
		if on.Before(issued) { // issued 为园区时区下的出账日期
			return biz("收款日期不能早于出账日期")
		}
		amt := r.Amount.Round(2)
		if paid.Add(amt).GreaterThan(total) {
			return biz("超收：未收余额 %s 元，本次 %s 元", total.Sub(paid).StringFixed(2), amt.StringFixed(2))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO fin_receipt (receipt_no, statement_id, amount, method, received_on, remark, operator_id) VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7)`,
			newNoAt("RC", nowFrom(ctx)), id, amt, r.Method, on, r.Remark, actorID); err != nil {
			return err
		}
		paid = paid.Add(amt)
		status = "PARTIAL"
		if paid.Equal(total) {
			status = "PAID"
		}
		if _, err := tx.Exec(ctx, `UPDATE fin_statement SET paid_amount=$2, status=$3 WHERE id=$1`, id, paid, status); err != nil {
			return err
		}
		resp.PaidAmount, resp.Outstanding, resp.Status = paid, total.Sub(paid), status
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

type VoidReq struct {
	StatementNo string `json:"statement_no"`
	Reason      string `json:"reason"`
}

// Void 作废：仅未收款账单可作废；解绑装卸费，使该账期可重新出账。
func (s *BillingService) Void(ctx context.Context, r VoidReq) (map[string]any, error) {
	if r.Reason == "" {
		return nil, biz("作废必须填写原因")
	}
	var released int64
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var id int64
		var status string
		var paid decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT id, status, paid_amount FROM fin_statement WHERE statement_no=$1 FOR UPDATE`, r.StatementNo).Scan(&id, &status, &paid); err != nil {
			return biz("对账单不存在")
		}
		if status == "VOID" {
			return biz("对账单已作废")
		}
		if paid.IsPositive() {
			return biz("已收款 %s 元，不能作废（请先线下冲红）", paid.StringFixed(2))
		}
		tag, err := tx.Exec(ctx, `UPDATE fin_handling_charge SET statement_id=NULL WHERE statement_id=$1`, id)
		if err != nil {
			return err
		}
		released = tag.RowsAffected()
		_, err = tx.Exec(ctx, `UPDATE fin_statement SET status='VOID', detail = detail || jsonb_build_object('void_reason', $2::text) WHERE id=$1`, id, r.Reason)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"released_charges": released}, nil
}
