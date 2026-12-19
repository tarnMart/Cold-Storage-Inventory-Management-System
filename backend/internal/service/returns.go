package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

// 退货（仅自营）：
//   销售退货 SALES：业务按原出库单建单 → 审批 → 磅房过磅收货入待检（HOLD，新托盘号，原批次）→ 库管质检放行 / 报损；
//     收货时按 实重 × 原售价 生成退货冲抵（AR，method=RETURN），按到期日先后冲减客户应收，冲不完记客户余额。
//   采购退货 PURCHASE：采购选可用托盘建单 → 审批时锁定库存 → 磅房过磅出库（RETURN_OUT）；
//     出库时按 实重 × 采购单价 生成退货冲抵（AP），冲减供应商应付。

const (
	TxReturnIn  = "RETURN_IN"
	TxReturnOut = "RETURN_OUT"
	TxQCRelease = "QC_RELEASE"
	TxDamage    = "DAMAGE"
)

// 销售退货收货重量不得超过原出库均重 × 件数 × (1+2%)，防止多冲应收
var returnWeightTolerance = decimal.RequireFromString("1.02")

var retStatusLabel = map[string]string{"DRAFT": "草稿", "APPROVED": "已审批", "RECEIVED": "已收货待检", "COMPLETED": "已完成", "CANCELLED": "已作废"}
var retDirLabel = map[string]string{"SALES": "销售退货", "PURCHASE": "采购退货"}

// 各方向各动作所需权限（任一即可）
var returnPerms = map[string]map[string][]string{
	"SALES":    {"view": {"sales.view", "inbound.receive", "return.qc"}, "edit": {"sales.edit"}, "approve": {"sales.approve"}, "cancel": {"sales.edit", "sales.approve"}, "receive": {"inbound.receive"}, "qc": {"return.qc"}},
	"PURCHASE": {"view": {"purchase.view", "outbound.ship"}, "edit": {"purchase.edit"}, "approve": {"purchase.approve"}, "cancel": {"purchase.edit", "purchase.approve"}, "ship": {"outbound.ship"}},
}

func (s *PurchaseService) requireReturnPerm(role, dir, action string) error {
	perms := returnPerms[dir][action]
	if len(perms) == 0 {
		return biz("不支持的操作")
	}
	if s.RBAC == nil {
		return nil
	}
	for _, p := range perms {
		if s.RBAC.Has(role, p) {
			return nil
		}
	}
	return biz("无权限：%s需要「%s」权限", retDirLabel[dir], strings.Join(perms, " / "))
}

// CanViewReturn 供查询接口按方向判权。
func (s *PurchaseService) CanViewReturn(role, dir string) bool {
	return s.requireReturnPerm(role, dir, "view") == nil
}

type ReturnLineReq struct {
	BatchID   int64 `json:"batch_id"`   // 销售退货：原出库批次
	BalanceID int64 `json:"balance_id"` // 采购退货：出库托盘
	Qty       int   `json:"qty"`
}

type ReturnReq struct {
	ReturnNo   string          `json:"return_no"` // 空 = 新建
	Direction  string          `json:"direction"`
	RefOrderNo string          `json:"ref_order_no"` // 销售退货：原出库单号
	Reason     string          `json:"reason"`
	Remark     string          `json:"remark"`
	Lines      []ReturnLineReq `json:"lines"`
}

var returnReasons = map[string]bool{"质量问题": true, "包装破损": true, "温度异常": true, "错发多发": true, "临期 / 过期": true, "客户原因": true, "其他": true}

func (s *PurchaseService) SaveReturn(ctx context.Context, actorID int64, actorRole string, r ReturnReq) (map[string]any, error) {
	if err := s.requireReturnPerm(actorRole, r.Direction, "edit"); err != nil {
		return nil, err
	}
	if !returnReasons[r.Reason] {
		return nil, biz("请选择退货原因")
	}
	if len(r.Lines) == 0 || len(r.Lines) > 50 {
		return nil, biz("退货单须有 1~50 行")
	}
	no := r.ReturnNo
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var retID int64
		if no != "" {
			var status, dir string
			if err := tx.QueryRow(ctx, `SELECT id, status, direction FROM ret_order WHERE return_no=$1 FOR UPDATE`, no).Scan(&retID, &status, &dir); err != nil {
				return biz("退货单不存在")
			}
			if status != "DRAFT" || dir != r.Direction {
				return biz("只有草稿可以修改（当前：%s）", retStatusLabel[status])
			}
			if _, err := tx.Exec(ctx, `DELETE FROM ret_order_line WHERE return_id=$1`, retID); err != nil {
				return err
			}
		}
		type line struct {
			sku, batch int64
			balance    *int64
			qty        int
			price      decimal.Decimal
		}
		var lines []line
		var ownerID, partnerID int64
		ref := r.RefOrderNo
		switch r.Direction {
		case "SALES":
			var status string
			var cust *int64
			var selfOp bool
			if err := tx.QueryRow(ctx, `SELECT o.status, o.customer_id, o.owner_id, w.is_self_operated FROM ob_order o JOIN base_owner w ON w.id=o.owner_id WHERE o.order_no=$1`, ref).
				Scan(&status, &cust, &ownerID, &selfOp); err != nil {
				return biz("原出库单 %s 不存在", ref)
			}
			if status != "SHIPPED" || cust == nil || !selfOp {
				return biz("只能对已出库、有建档客户的自营出库单退货")
			}
			partnerID = *cust
			seen := map[int64]bool{}
			for i, ln := range r.Lines {
				if ln.Qty <= 0 || seen[ln.BatchID] {
					return biz("第 %d 行：件数须大于 0，且同一批次合并为一行", i+1)
				}
				seen[ln.BatchID] = true
				var shippedQty int
				var price *decimal.Decimal
				var sku int64
				if err := tx.QueryRow(ctx, `SELECT COALESCE(-SUM(change_qty),0)::int, MAX(unit_sale_price), MAX(sku_id) FROM inv_ledger
					WHERE ref_order_no=$1 AND batch_id=$2 AND tx_type='OUTBOUND'`, ref, ln.BatchID).Scan(&shippedQty, &price, &sku); err != nil {
					return err
				}
				if shippedQty == 0 || price == nil {
					return biz("第 %d 行：该批次不在出库单 %s 上或没有售价", i+1, ref)
				}
				var returned int
				if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(l.qty),0)::int FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id
					WHERE o.direction='SALES' AND o.ref_order_no=$1 AND l.batch_id=$2 AND o.status<>'CANCELLED' AND o.id<>$3`, ref, ln.BatchID, retID).Scan(&returned); err != nil {
					return err
				}
				if ln.Qty > shippedQty-returned {
					return biz("第 %d 行：原出库 %d 件，已退 %d 件，最多还能退 %d 件", i+1, shippedQty, returned, shippedQty-returned)
				}
				lines = append(lines, line{sku: sku, batch: ln.BatchID, qty: ln.Qty, price: *price})
			}
		case "PURCHASE":
			seen := map[int64]bool{}
			for i, ln := range r.Lines {
				if ln.Qty <= 0 || seen[ln.BalanceID] {
					return biz("第 %d 行：件数须大于 0，且同一托盘合并为一行", i+1)
				}
				seen[ln.BalanceID] = true
				var sku, batch, owner int64
				var sup *int64
				var avail int
				var st, poNo string
				var cost decimal.Decimal
				if err := tx.QueryRow(ctx, `SELECT b.sku_id, b.batch_id, b.owner_id, ib.supplier_id, b.qty-b.locked_qty, b.inv_status, ib.unit_purchase_cost, COALESCE(po.po_no,'')
					FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id LEFT JOIN pur_order_line pl ON pl.id=ib.po_line_id LEFT JOIN pur_order po ON po.id=pl.po_id
					WHERE b.id=$1`, ln.BalanceID).Scan(&sku, &batch, &owner, &sup, &avail, &st, &cost, &poNo); err != nil {
					return biz("第 %d 行：托盘不存在", i+1)
				}
				if sup == nil || poNo == "" {
					return biz("第 %d 行：只能退按采购单收货的批次", i+1)
				}
				if partnerID == 0 {
					partnerID, ownerID = *sup, owner
					if ref == "" {
						ref = poNo
					}
				} else if partnerID != *sup || ownerID != owner {
					return biz("第 %d 行：一张退货单只能退同一供应商的货", i+1)
				}
				if st != "AVAILABLE" {
					return biz("第 %d 行：托盘状态为待检 / 冻结，不能退货", i+1)
				}
				if ln.Qty > avail {
					return biz("第 %d 行：托盘可用 %d 件，退 %d 件超出", i+1, avail, ln.Qty)
				}
				bid := ln.BalanceID
				lines = append(lines, line{sku: sku, batch: batch, balance: &bid, qty: ln.Qty, price: cost})
			}
		default:
			return biz("退货方向须为 SALES 或 PURCHASE")
		}
		if no == "" {
			no = newNoAt(map[string]string{"SALES": "XT", "PURCHASE": "CT"}[r.Direction], nowFrom(ctx))
			if err := tx.QueryRow(ctx, `INSERT INTO ret_order (return_no, direction, owner_id, partner_id, ref_order_no, reason, remark, created_by, created_at)
				VALUES ($1,$2,$3,$4,NULLIF($5,''),$6,NULLIF($7,''),$8,$9) RETURNING id`, no, r.Direction, ownerID, partnerID, ref, r.Reason, r.Remark, actorID, nowFrom(ctx)).Scan(&retID); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE ret_order SET owner_id=$2, partner_id=$3, ref_order_no=NULLIF($4,''), reason=$5, remark=NULLIF($6,''), updated_at=NOW() WHERE id=$1`,
			retID, ownerID, partnerID, ref, r.Reason, r.Remark); err != nil {
			return err
		}
		for i, ln := range lines {
			if _, err := tx.Exec(ctx, `INSERT INTO ret_order_line (return_id, line_no, sku_id, batch_id, balance_id, qty, unit_price) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
				retID, i+1, ln.sku, ln.batch, ln.balance, ln.qty, ln.price); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"return_no": no}, nil
}

type retHeader struct {
	id, ownerID, partnerID, createdBy int64
	dir, status, reason               string
}

func lockReturn(ctx context.Context, tx pgx.Tx, no string) (retHeader, error) {
	var h retHeader
	err := tx.QueryRow(ctx, `SELECT id, owner_id, partner_id, created_by, direction, status, reason FROM ret_order WHERE return_no=$1 FOR UPDATE`, no).
		Scan(&h.id, &h.ownerID, &h.partnerID, &h.createdBy, &h.dir, &h.status, &h.reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, biz("退货单不存在")
	}
	return h, err
}

type ReturnActionReq struct {
	ReturnNo string `json:"return_no"`
	Action   string `json:"action"` // approve / cancel
}

func (s *PurchaseService) ReturnAction(ctx context.Context, actorID int64, actorRole string, r ReturnActionReq) (map[string]any, error) {
	var status string
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		h, err := lockReturn(ctx, tx, r.ReturnNo)
		if err != nil {
			return err
		}
		if err := s.requireReturnPerm(actorRole, h.dir, r.Action); err != nil {
			return err
		}
		switch r.Action {
		case "approve":
			if h.status != "DRAFT" {
				return biz("只有草稿可以审批（当前：%s）", retStatusLabel[h.status])
			}
			if h.createdBy == actorID && (s.RBAC == nil || !s.RBAC.IsAdmin(actorRole)) {
				return biz("不能审批自己建的退货单，请由其他有审批权限的人审批")
			}
			if h.dir == "PURCHASE" {
				if err := lockPurchaseReturnStock(ctx, tx, h.id); err != nil {
					return err
				}
			}
			status = "APPROVED"
			_, err := tx.Exec(ctx, `UPDATE ret_order SET status=$2, approved_by=$3, approved_at=$4, updated_at=NOW() WHERE id=$1`, h.id, status, actorID, nowFrom(ctx))
			return err
		case "cancel":
			if h.status != "DRAFT" && h.status != "APPROVED" {
				return biz("已收货 / 已出库的退货单不能作废")
			}
			if h.dir == "PURCHASE" && h.status == "APPROVED" {
				if _, err := tx.Exec(ctx, `UPDATE inv_balance b SET locked_qty=GREATEST(b.locked_qty-l.qty,0), locked_weight_kg=GREATEST(b.locked_weight_kg-l.locked_weight_kg,0),
					version=version+1, updated_at=NOW() FROM ret_order_line l WHERE l.return_id=$1 AND b.id=l.balance_id`, h.id); err != nil {
					return err
				}
			}
			status = "CANCELLED"
			_, err := tx.Exec(ctx, `UPDATE ret_order SET status=$2, updated_at=NOW() WHERE id=$1`, h.id, status)
			return err
		}
		return biz("未知操作")
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"return_no": r.ReturnNo, "status": status}, nil
}

// lockPurchaseReturnStock 审批采购退货时按托盘锁定库存（按 balance_id 顺序加锁，与配货路径一致）。
func lockPurchaseReturnStock(ctx context.Context, tx pgx.Tx, retID int64) error {
	rows, err := tx.Query(ctx, `SELECT id, balance_id, qty FROM ret_order_line WHERE return_id=$1 ORDER BY balance_id`, retID)
	if err != nil {
		return err
	}
	type ln struct {
		id, bal int64
		qty     int
	}
	var lines []ln
	for rows.Next() {
		var x ln
		if err := rows.Scan(&x.id, &x.bal, &x.qty); err != nil {
			rows.Close()
			return err
		}
		lines = append(lines, x)
	}
	rows.Close()
	for _, x := range lines {
		var sr domain.StockRow
		var st, lpn string
		if err := tx.QueryRow(ctx, `SELECT id, batch_id, qty, locked_qty, weight_kg, locked_weight_kg, inv_status, lpn_code FROM inv_balance WHERE id=$1 FOR UPDATE`, x.bal).
			Scan(&sr.BalanceID, &sr.BatchID, &sr.Qty, &sr.LockedQty, &sr.WeightKg, &sr.LockedWeight, &st, &lpn); err != nil {
			return err
		}
		if st != "AVAILABLE" {
			return biz("托盘 %s 已不是可用状态，不能退货", lpn)
		}
		allocs, err := domain.AllocateFEFO([]domain.StockRow{sr}, x.qty)
		if err != nil {
			return biz("托盘 %s 可用 %d 件，退 %d 件超出（可能已被配货）", lpn, sr.Available(), x.qty)
		}
		w := allocs[0].WeightKg
		if _, err := tx.Exec(ctx, `UPDATE inv_balance SET locked_qty=locked_qty+$2, locked_weight_kg=locked_weight_kg+$3, version=version+1, updated_at=NOW() WHERE id=$1`, x.bal, x.qty, w); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ret_order_line SET locked_weight_kg=$2, lpn_code=$3 WHERE id=$1`, x.id, w, lpn); err != nil {
			return err
		}
	}
	return nil
}

// createReturnCredit 退货冲抵：记一笔 method=RETURN 的收付款，按到期日先后冲减往来单据，冲不完记余额。
func createReturnCredit(ctx context.Context, tx pgx.Tx, dir string, partnerID, ownerID int64, amount decimal.Decimal, returnNo string, actorID int64) error {
	if !amount.IsPositive() {
		return nil
	}
	if err := lockPartnerLedger(ctx, tx, dir, partnerID, ownerID); err != nil {
		return err
	}
	now := nowFrom(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO fin_partner_payment (payment_no, direction, partner_id, owner_id, amount, unapplied, method, paid_on, remark, operator_id, source_no)
		VALUES ($1,$2,$3,$4,$5,$5,'RETURN',$6::date,$7,$8,$9)`, newNoAt(map[string]string{"AR": "SKT", "AP": "FKT"}[dir], now), dir, partnerID, ownerID, amount, now,
		"退货冲减 "+returnNo, actorID, returnNo); err != nil {
		return err
	}
	return applyUnapplied(ctx, tx, dir, partnerID, ownerID)
}

type ReturnWeighLine struct {
	LineID       int64            `json:"line_id"`
	NetKg        decimal.Decimal  `json:"net_kg"`
	LocationID   int64            `json:"location_id"` // 销售退货：待检库位
	WeightSource string           `json:"weight_source"`
	RawScaleKg   *decimal.Decimal `json:"raw_scale_kg"`
	ManualReason string           `json:"manual_reason"`
}

type ReturnWeighReq struct {
	ReturnNo string            `json:"return_no"`
	Lines    []ReturnWeighLine `json:"lines"`
}

func weighSource(l ReturnWeighLine) (string, error) {
	if l.WeightSource == "MANUAL_INPUT" && strings.TrimSpace(l.ManualReason) == "" {
		return "", biz("人工改重必须填写原因")
	}
	if l.WeightSource == "" {
		return "SCALE_AUTO", nil
	}
	return l.WeightSource, nil
}

// ReceiveSalesReturn 磅房收客户退货：整单一次过磅，每行建一个待检托盘（原批次、新托盘号），按实重 × 原售价冲减应收。
func (s *PurchaseService) ReceiveSalesReturn(ctx context.Context, actorID int64, actorRole string, r ReturnWeighReq) (map[string]any, error) {
	var total decimal.Decimal
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		h, err := lockReturn(ctx, tx, r.ReturnNo)
		if err != nil {
			return err
		}
		if h.dir != "SALES" {
			return biz("这是采购退货单，请在出库侧过磅")
		}
		if err := s.requireReturnPerm(actorRole, h.dir, "receive"); err != nil {
			return err
		}
		if h.status != "APPROVED" {
			return biz("退货单状态为「%s」，审批后才能收货", retStatusLabel[h.status])
		}
		var ref string
		if err := tx.QueryRow(ctx, `SELECT ref_order_no FROM ret_order WHERE id=$1`, h.id).Scan(&ref); err != nil {
			return err
		}
		byID := map[int64]ReturnWeighLine{}
		for _, l := range r.Lines {
			byID[l.LineID] = l
		}
		rows, err := tx.Query(ctx, `SELECT l.id, l.line_no, l.sku_id, l.batch_id, l.qty, l.unit_price, s.req_temp_zone, ib.batch_no FROM ret_order_line l
			JOIN base_sku s ON s.id=l.sku_id JOIN inv_batch ib ON ib.id=l.batch_id WHERE l.return_id=$1 ORDER BY l.line_no`, h.id)
		if err != nil {
			return err
		}
		type ln struct {
			id, sku, batch int64
			no, qty        int
			price          decimal.Decimal
			zone, batchNo  string
		}
		var lines []ln
		for rows.Next() {
			var x ln
			if err := rows.Scan(&x.id, &x.no, &x.sku, &x.batch, &x.qty, &x.price, &x.zone, &x.batchNo); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, x)
		}
		rows.Close()
		if len(r.Lines) != len(lines) {
			return biz("请整单一次过磅：共 %d 行，提交了 %d 行", len(lines), len(r.Lines))
		}
		for _, x := range lines {
			w, ok := byID[x.id]
			if !ok {
				return biz("第 %d 行未过磅", x.no)
			}
			if !w.NetKg.IsPositive() {
				return biz("第 %d 行净重必须大于 0", x.no)
			}
			src, err := weighSource(w)
			if err != nil {
				return biz("第 %d 行：%s", x.no, err)
			}
			var shippedQty int
			var shippedKg decimal.Decimal
			if err := tx.QueryRow(ctx, `SELECT COALESCE(-SUM(change_qty),0)::int, COALESCE(-SUM(change_weight_kg),0) FROM inv_ledger
				WHERE ref_order_no=$1 AND batch_id=$2 AND tx_type='OUTBOUND'`, ref, x.batch).Scan(&shippedQty, &shippedKg); err != nil {
				return err
			}
			maxKg := shippedKg.Div(decimal.NewFromInt(int64(shippedQty))).Mul(decimal.NewFromInt(int64(x.qty))).Mul(returnWeightTolerance).Round(3)
			if w.NetKg.GreaterThan(maxKg) {
				return biz("第 %d 行：退回 %s kg 超过原出库均重折算上限 %s kg，请复磅", x.no, w.NetKg.StringFixed(3), maxKg.StringFixed(3))
			}
			var roomZone string
			var locked bool
			if err := tx.QueryRow(ctx, `SELECT c.temp_zone, l.is_locked FROM base_location l JOIN base_cold_room c ON c.id=l.room_id WHERE l.id=$1`, w.LocationID).Scan(&roomZone, &locked); err != nil {
				return biz("第 %d 行：库位不存在", x.no)
			}
			if locked {
				return biz("第 %d 行：库位已锁定", x.no)
			}
			if err := domain.CheckZone(x.zone, roomZone); err != nil {
				return biz("第 %d 行：%s", x.no, err)
			}
			lpn := fmt.Sprintf("%s-%02d", r.ReturnNo, x.no)
			var balID int64
			if err := tx.QueryRow(ctx, `INSERT INTO inv_balance (owner_id, sku_id, batch_id, location_id, lpn_code, qty, weight_kg, inv_status)
				VALUES ($1,$2,$3,$4,$5,$6,$7,'HOLD') RETURNING id`, h.ownerID, x.sku, x.batch, w.LocationID, lpn, x.qty, w.NetKg).Scan(&balID); err != nil {
				return err
			}
			price := x.price
			if err := writeLedger(ctx, tx, ledgerRow{TxType: TxReturnIn, RefOrderNo: r.ReturnNo, OwnerID: h.ownerID, SkuID: x.sku, BatchID: x.batch,
				LocationID: w.LocationID, Lpn: lpn, ChangeQty: x.qty, BeforeW: decimal.Zero, ChangeW: w.NetKg, WeightSource: src, RawScale: w.RawScaleKg,
				SalePrice: &price, OperatorID: actorID, Remark: "客户退货待检：" + h.reason + manualSuffix(w.ManualReason)}); err != nil {
				return err
			}
			amt := w.NetKg.Mul(x.price).Round(2)
			total = total.Add(amt)
			if _, err := tx.Exec(ctx, `UPDATE ret_order_line SET balance_id=$2, weight_kg=$3, amount=$4, lpn_code=$5, location_id=$6 WHERE id=$1`,
				x.id, balID, w.NetKg, amt, lpn, w.LocationID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE ret_order SET status='RECEIVED', amount=$2, done_by=$3, done_at=$4, updated_at=NOW() WHERE id=$1`, h.id, total, actorID, nowFrom(ctx)); err != nil {
			return err
		}
		return createReturnCredit(ctx, tx, "AR", h.partnerID, h.ownerID, total, r.ReturnNo, actorID)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"return_no": r.ReturnNo, "amount": total.StringFixed(2)}, nil
}

func manualSuffix(reason string) string {
	if reason == "" {
		return ""
	}
	return "；改重：" + reason
}

type ReturnQCReq struct {
	ReturnNo string `json:"return_no"`
	LineID   int64  `json:"line_id"`
	Result   string `json:"result"` // PASS 放行入可售 / FAIL 报损
	Remark   string `json:"remark"`
}

// QCSalesReturn 库管质检：放行 → 托盘转可售；报损 → 按托盘当前件重全部核销（DAMAGE）。全部行质检完即完成。
func (s *PurchaseService) QCSalesReturn(ctx context.Context, actorID int64, actorRole string, r ReturnQCReq) (map[string]any, error) {
	var done bool
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		h, err := lockReturn(ctx, tx, r.ReturnNo)
		if err != nil {
			return err
		}
		if err := s.requireReturnPerm(actorRole, h.dir, "qc"); err != nil {
			return err
		}
		if h.dir != "SALES" || h.status != "RECEIVED" {
			return biz("只有已收货待检的销售退货可以质检")
		}
		if r.Result != "PASS" && r.Result != "FAIL" {
			return biz("质检结果须为放行或报损")
		}
		if r.Result == "FAIL" && strings.TrimSpace(r.Remark) == "" {
			return biz("报损须填写原因")
		}
		var balID int64
		var qc *string
		if err := tx.QueryRow(ctx, `SELECT balance_id, qc_result FROM ret_order_line WHERE id=$1 AND return_id=$2 FOR UPDATE`, r.LineID, h.id).Scan(&balID, &qc); err != nil {
			return biz("退货行不存在")
		}
		if qc != nil {
			return biz("该行已质检")
		}
		var st domain.BalanceState
		var sku, batch, loc int64
		var lpn, status string
		if err := tx.QueryRow(ctx, `SELECT qty, locked_qty, weight_kg, locked_weight_kg, sku_id, batch_id, location_id, lpn_code, inv_status FROM inv_balance WHERE id=$1 FOR UPDATE`, balID).
			Scan(&st.Qty, &st.LockedQty, &st.WeightKg, &st.LockedWeight, &sku, &batch, &loc, &lpn, &status); err != nil {
			return err
		}
		if status != "HOLD" || st.LockedQty > 0 {
			return biz("托盘 %s 状态异常（%s），请先核对", lpn, status)
		}
		row := ledgerRow{RefOrderNo: r.ReturnNo, OwnerID: h.ownerID, SkuID: sku, BatchID: batch, LocationID: loc, Lpn: lpn, BeforeQty: st.Qty, BeforeW: st.WeightKg,
			WeightSource: "SYSTEM_CALC", OperatorID: actorID}
		if r.Result == "PASS" {
			row.TxType, row.Remark = TxQCRelease, "退货质检放行入可售"+remarkSuffix(r.Remark)
			if _, err := tx.Exec(ctx, `UPDATE inv_balance SET inv_status='AVAILABLE', version=version+1, updated_at=NOW() WHERE id=$1`, balID); err != nil {
				return err
			}
		} else {
			row.TxType, row.ChangeQty, row.ChangeW, row.Remark = TxDamage, -st.Qty, st.WeightKg.Neg(), "退货质检报损："+r.Remark
			if _, err := tx.Exec(ctx, `UPDATE inv_balance SET qty=0, weight_kg=0, inv_status='DAMAGED', version=version+1, updated_at=NOW() WHERE id=$1`, balID); err != nil {
				return err
			}
		}
		if err := writeLedger(ctx, tx, row); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE ret_order_line SET qc_result=$2, qc_remark=NULLIF($3,''), qc_by=$4, qc_at=$5 WHERE id=$1`, r.LineID, r.Result, r.Remark, actorID, nowFrom(ctx)); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM ret_order_line WHERE return_id=$1 AND qc_result IS NULL)`, h.id).Scan(&done); err != nil {
			return err
		}
		if done {
			_, err = tx.Exec(ctx, `UPDATE ret_order SET status='COMPLETED', updated_at=NOW() WHERE id=$1`, h.id)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"return_no": r.ReturnNo, "completed": done}, nil
}

func remarkSuffix(s string) string {
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return "：" + s
}

// ShipPurchaseReturn 磅房退货给供应商：整单一次过磅硬扣（尾箱干耗同出库规则），按实重 × 采购单价冲减应付。
func (s *PurchaseService) ShipPurchaseReturn(ctx context.Context, actorID int64, actorRole string, r ReturnWeighReq) (map[string]any, error) {
	var total decimal.Decimal
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		h, err := lockReturn(ctx, tx, r.ReturnNo)
		if err != nil {
			return err
		}
		if h.dir != "PURCHASE" {
			return biz("这是销售退货单，请在收货侧过磅")
		}
		if err := s.requireReturnPerm(actorRole, h.dir, "ship"); err != nil {
			return err
		}
		if h.status != "APPROVED" {
			return biz("退货单状态为「%s」，审批后才能出库", retStatusLabel[h.status])
		}
		byID := map[int64]ReturnWeighLine{}
		for _, l := range r.Lines {
			byID[l.LineID] = l
		}
		rows, err := tx.Query(ctx, `SELECT id, line_no, balance_id, qty, locked_weight_kg, unit_price FROM ret_order_line WHERE return_id=$1 ORDER BY balance_id`, h.id)
		if err != nil {
			return err
		}
		type ln struct {
			id, bal int64
			no, qty int
			lockW   decimal.Decimal
			price   decimal.Decimal
		}
		var lines []ln
		for rows.Next() {
			var x ln
			if err := rows.Scan(&x.id, &x.no, &x.bal, &x.qty, &x.lockW, &x.price); err != nil {
				rows.Close()
				return err
			}
			lines = append(lines, x)
		}
		rows.Close()
		if len(r.Lines) != len(lines) {
			return biz("请整单一次过磅：共 %d 行，提交了 %d 行", len(lines), len(r.Lines))
		}
		for _, x := range lines {
			w, ok := byID[x.id]
			if !ok {
				return biz("第 %d 行未过磅", x.no)
			}
			src, err := weighSource(w)
			if err != nil {
				return biz("第 %d 行：%s", x.no, err)
			}
			var st domain.BalanceState
			var sku, batch, loc int64
			var lpn string
			if err := tx.QueryRow(ctx, `SELECT qty, locked_qty, weight_kg, locked_weight_kg, sku_id, batch_id, location_id, lpn_code FROM inv_balance WHERE id=$1 FOR UPDATE`, x.bal).
				Scan(&st.Qty, &st.LockedQty, &st.WeightKg, &st.LockedWeight, &sku, &batch, &loc, &lpn); err != nil {
				return err
			}
			res, err := domain.ApplyShipment(st, x.qty, x.lockW, x.qty, w.NetKg)
			if err != nil {
				return biz("托盘 %s: %s", lpn, err)
			}
			curQ, curW := st.Qty, st.WeightKg
			for _, dl := range res.Deltas {
				row := ledgerRow{TxType: dl.TxType, RefOrderNo: r.ReturnNo, OwnerID: h.ownerID, SkuID: sku, BatchID: batch, LocationID: loc, Lpn: lpn,
					BeforeQty: curQ, ChangeQty: dl.ChangeQty, BeforeW: curW, ChangeW: dl.ChangeWeight, WeightSource: "SYSTEM_CALC", OperatorID: actorID, Remark: "尾箱自然干耗自动核销"}
				if dl.TxType == domain.TxOutbound {
					row.TxType, row.WeightSource, row.RawScale, row.Remark = TxReturnOut, src, w.RawScaleKg, "退供应商："+h.reason+manualSuffix(w.ManualReason)
				}
				if err := writeLedger(ctx, tx, row); err != nil {
					return err
				}
				curQ += dl.ChangeQty
				curW = curW.Add(dl.ChangeWeight)
			}
			a := res.After
			if _, err := tx.Exec(ctx, `UPDATE inv_balance SET qty=$2, locked_qty=$3, weight_kg=$4, locked_weight_kg=$5, version=version+1, updated_at=NOW() WHERE id=$1`,
				x.bal, a.Qty, a.LockedQty, a.WeightKg, a.LockedWeight); err != nil {
				return err
			}
			amt := w.NetKg.Mul(x.price).Round(2)
			total = total.Add(amt)
			if _, err := tx.Exec(ctx, `UPDATE ret_order_line SET weight_kg=$2, amount=$3, location_id=$4 WHERE id=$1`, x.id, w.NetKg, amt, loc); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE ret_order SET status='COMPLETED', amount=$2, done_by=$3, done_at=$4, updated_at=NOW() WHERE id=$1`, h.id, total, actorID, nowFrom(ctx)); err != nil {
			return err
		}
		return createReturnCredit(ctx, tx, "AP", h.partnerID, h.ownerID, total, r.ReturnNo, actorID)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"return_no": r.ReturnNo, "amount": total.StringFixed(2)}, nil
}

// ---------------- 查询 ----------------

func (q *QueryService) Returns(c *gin.Context) (any, error) {
	dir := "SALES"
	if c.Query("direction") == "PURCHASE" {
		dir = "PURCHASE"
	}
	return q.rows(c, `SELECT o.return_no, o.direction, o.status, o.ref_order_no, o.reason, o.remark, o.amount::text, o.partner_id, p.partner_name,
		cu.display_name AS created_by, ap.display_name AS approved_by, dn.display_name AS done_by, o.created_at, o.done_at,
		COUNT(l.id) AS line_count, COALESCE(SUM(l.qty),0) AS qty, COALESCE(SUM(l.weight_kg),0)::text AS weight_kg,
		COUNT(l.id) FILTER (WHERE o.status='RECEIVED' AND l.qc_result IS NULL) AS qc_pending,
		COUNT(l.id) FILTER (WHERE l.qc_result='FAIL') AS qc_fail,
		COALESCE((SELECT string_agg(DISTINCT s.sku_name, '、') FROM ret_order_line x JOIN base_sku s ON s.id=x.sku_id WHERE x.return_id=o.id),'') AS sku_names
		FROM ret_order o JOIN base_partner p ON p.id=o.partner_id LEFT JOIN ret_order_line l ON l.return_id=o.id
		LEFT JOIN sys_user cu ON cu.id=o.created_by LEFT JOIN sys_user ap ON ap.id=o.approved_by LEFT JOIN sys_user dn ON dn.id=o.done_by
		WHERE o.direction=$1 AND ($2 = '' OR o.status = ANY(string_to_array($2, ',')))
		GROUP BY o.id, p.partner_name, cu.display_name, ap.display_name, dn.display_name ORDER BY o.created_at DESC LIMIT 500`, dir, c.Query("status"))
}

func (q *QueryService) ReturnDirection(ctx context.Context, no string) (string, error) {
	var dir string
	err := q.DB.QueryRow(ctx, `SELECT direction FROM ret_order WHERE return_no=$1`, no).Scan(&dir)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", biz("退货单不存在")
	}
	return dir, err
}

func (q *QueryService) ReturnLines(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT l.id, l.line_no, l.sku_id, s.sku_code, s.sku_name, s.req_temp_zone, ib.batch_no, ib.exp_date::text, l.qty, l.unit_price::text,
		l.locked_weight_kg::text, l.weight_kg::text, l.amount::text, l.lpn_code, loc.loc_code, l.qc_result, l.qc_remark, qu.display_name AS qc_by, l.qc_at,
		CASE WHEN o.direction='SALES' THEN (SELECT ROUND(-SUM(change_weight_kg) / NULLIF(-SUM(change_qty),0) * l.qty, 3)::text FROM inv_ledger
			WHERE ref_order_no=o.ref_order_no AND batch_id=l.batch_id AND tx_type='OUTBOUND') END AS est_kg
		FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id JOIN base_sku s ON s.id=l.sku_id JOIN inv_batch ib ON ib.id=l.batch_id
		LEFT JOIN base_location loc ON loc.id=l.location_id LEFT JOIN sys_user qu ON qu.id=l.qc_by
		WHERE o.return_no=$1 ORDER BY l.line_no`, c.Param("returnNo"))
}

// SalesReturnCandidates 可退货的出库单（近 90 天已出库、有建档客户的自营单）。
func (q *QueryService) SalesReturnCandidates(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT ob.order_no, p.partner_name AS customer_name, so.so_no, ob.created_at,
		(SELECT -SUM(change_qty) FROM inv_ledger WHERE ref_order_no=ob.order_no AND tx_type='OUTBOUND') AS shipped_qty,
		(SELECT string_agg(DISTINCT s.sku_name, '、') FROM ob_allocation a JOIN base_sku s ON s.id=a.sku_id WHERE a.order_id=ob.id) AS sku_names
		FROM ob_order ob JOIN base_partner p ON p.id=ob.customer_id LEFT JOIN so_order so ON so.id=ob.so_id
		WHERE ob.status='SHIPPED' AND ob.created_at > NOW() - INTERVAL '90 days' ORDER BY ob.id DESC LIMIT 300`)
}

// SalesReturnable 某出库单按批次的已发 / 已退 / 可退件数与原售价。
func (q *QueryService) SalesReturnable(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT g.batch_id, ib.batch_no, ib.exp_date::text, s.sku_code, s.sku_name, -SUM(g.change_qty) AS shipped_qty, (-SUM(g.change_weight_kg))::text AS shipped_kg,
		MAX(g.unit_sale_price)::text AS unit_price,
		COALESCE((SELECT SUM(l.qty) FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.direction='SALES' AND o.ref_order_no=$1 AND l.batch_id=g.batch_id AND o.status<>'CANCELLED'),0) AS returned_qty
		FROM inv_ledger g JOIN inv_batch ib ON ib.id=g.batch_id JOIN base_sku s ON s.id=g.sku_id
		WHERE g.ref_order_no=$1 AND g.tx_type='OUTBOUND' GROUP BY g.batch_id, ib.batch_no, ib.exp_date, s.sku_code, s.sku_name ORDER BY ib.exp_date`, c.Query("order_no"))
}

// PurchaseReturnable 某供应商按采购单收货、当前可用的托盘。
func (q *QueryService) PurchaseReturnable(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT b.id AS balance_id, b.lpn_code, loc.loc_code, ib.batch_no, ib.inbound_date::text, ib.exp_date::text, s.sku_code, s.sku_name,
		b.qty - b.locked_qty AS available_qty, (b.weight_kg - b.locked_weight_kg)::text AS available_kg, ib.unit_purchase_cost::text, po.po_no
		FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id JOIN base_sku s ON s.id=b.sku_id JOIN base_location loc ON loc.id=b.location_id
		JOIN pur_order_line pl ON pl.id=ib.po_line_id JOIN pur_order po ON po.id=pl.po_id
		WHERE ib.supplier_id=$1 AND b.inv_status='AVAILABLE' AND b.qty > b.locked_qty ORDER BY ib.inbound_date DESC, b.id LIMIT 500`, intParam(c, "supplier_id"))
}
