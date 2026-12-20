// Package service 承载数据库事务：所有库存变动都在单事务内 行锁 → 规则校验 → 改余额 → 写流水。
package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

// BizError 是可直接返回给前端的业务错误 (HTTP 422)。
// BizError 是给用户看的业务错误（422）。Msg 为中文，接口层按请求语言翻译；Code 供前端按类型分支。
type BizError struct {
	Msg  string
	Code string
}

func (e *BizError) Error() string       { return e.Msg }
func biz(format string, a ...any) error { return &BizError{Msg: fmt.Sprintf(format, a...)} }

type InventoryService struct {
	DB   *pgxpool.Pool
	RBAC *rbac.Store // 超温收货授权校验
}

func newNo(prefix string) string { return newNoAt(prefix, time.Now()) }

// newNoAt 单据号带业务时间（批次号、出库单号随业务时钟，补录/仿真时与业务日期一致）
func newNoAt(prefix string, t time.Time) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return prefix + t.Format("20060102150405") + hex.EncodeToString(b)
}

func inTx(ctx context.Context, db *pgxpool.Pool, fn func(pgx.Tx) error) error {
	tx, err := db.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type ledgerRow struct {
	TxType, RefOrderNo, Lpn, WeightSource, Remark   string
	OwnerID, SkuID, BatchID, LocationID, OperatorID int64
	BeforeQty, ChangeQty                            int
	BeforeW, ChangeW                                decimal.Decimal
	RawScale, SalePrice                             *decimal.Decimal
}

func writeLedger(ctx context.Context, tx pgx.Tx, l ledgerRow) error {
	_, err := tx.Exec(ctx, `INSERT INTO inv_ledger (tx_no, tx_type, ref_order_no, owner_id, sku_id, batch_id, location_id, lpn_code,
		before_qty, change_qty, after_qty, before_weight_kg, change_weight_kg, after_weight_kg,
		weight_source, raw_scale_weight_kg, unit_sale_price, operator_id, remark, operated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,NULLIF($19,''),$20)`,
		newNo("TX"), l.TxType, l.RefOrderNo, l.OwnerID, l.SkuID, l.BatchID, l.LocationID, l.Lpn,
		l.BeforeQty, l.ChangeQty, l.BeforeQty+l.ChangeQty, l.BeforeW, l.ChangeW, l.BeforeW.Add(l.ChangeW),
		l.WeightSource, l.RawScale, l.SalePrice, l.OperatorID, l.Remark, nowFrom(ctx))
	return err
}

// ---------- 入库：测温验收 + 抄码组盘上架 ----------

type InboundLine struct {
	LocationID   int64            `json:"location_id"`
	LpnCode      string           `json:"lpn_code"`
	Qty          int              `json:"qty"`
	GrossKg      decimal.Decimal  `json:"gross_kg"`
	PalletTareKg decimal.Decimal  `json:"pallet_tare_kg"`
	WeightSource string           `json:"weight_source"` // SCALE_AUTO / MANUAL_INPUT
	RawScaleKg   *decimal.Decimal `json:"raw_scale_kg"`
	ManualReason string           `json:"manual_reason"`
}

type InboundReq struct {
	OwnerID            int64           `json:"owner_id"`
	SkuID              int64           `json:"sku_id"`
	OrderNo            string          `json:"order_no"`
	SupplierName       string          `json:"supplier_name"`
	ProdDate           string          `json:"prod_date"`
	CarriageTempC      float64         `json:"carriage_temp_c"`
	CargoCenterTempC   float64         `json:"cargo_center_temp_c"`
	QuarantineCertNo   string          `json:"quarantine_cert_no"`
	UnitPurchaseCost   decimal.Decimal `json:"unit_purchase_cost"`
	SupervisorApproved bool            `json:"supervisor_approved"`
	// 超温收货授权：操作人本人有 inbound.temp_override 权限即可；否则须现场由有权限的主管输入账号密码
	ApproverUsername string `json:"approver_username"`
	ApproverPassword string `json:"approver_password"`
	// 关联采购单行（自营）：单价、供应商以采购单为准，件数不得超出未到数量
	POLineID        int64         `json:"po_line_id"`
	IsInitInventory bool          `json:"is_init_inventory"` // 期初赋码通道
	InboundDate     string        `json:"inbound_date"`      // 期初可填预估入库日
	Lines           []InboundLine `json:"lines"`
}

type InboundLineResult struct {
	LpnCode       string          `json:"lpn_code"`
	NetKg         decimal.Decimal `json:"net_kg"`
	DeviationPct  decimal.Decimal `json:"deviation_pct"`
	OutOfTolerane bool            `json:"out_of_tolerance"`
}

type InboundResp struct {
	BatchNo string              `json:"batch_no"`
	ExpDate string              `json:"exp_date"`
	Lines   []InboundLineResult `json:"lines"`
}

func (s *InventoryService) approveTempOverride(ctx context.Context, tx pgx.Tx, operatorID int64, r InboundReq) (int64, error) {
	var role string
	if err := tx.QueryRow(ctx, `SELECT role FROM sys_user WHERE id=$1`, operatorID).Scan(&role); err != nil {
		return 0, err
	}
	if s.RBAC != nil && s.RBAC.Has(role, "inbound.temp_override") {
		return operatorID, nil
	}
	if r.ApproverUsername == "" {
		return 0, biz("你没有超温收货授权，请主管现场输入账号密码授权")
	}
	return verifyApprover(ctx, tx, s.RBAC, r.ApproverUsername, r.ApproverPassword, "inbound.temp_override")
}

func (s *InventoryService) ReceivePutaway(ctx context.Context, operatorID int64, r InboundReq) (*InboundResp, error) {
	if len(r.Lines) == 0 {
		return nil, biz("入库明细为空")
	}
	prod, err := time.Parse("2006-01-02", r.ProdDate)
	if err != nil {
		return nil, biz("生产日期格式错误")
	}
	inDate := nowFrom(ctx)
	if r.IsInitInventory && r.InboundDate != "" {
		if inDate, err = time.Parse("2006-01-02", r.InboundDate); err != nil {
			return nil, biz("入库日期格式错误")
		}
	}
	resp := &InboundResp{BatchNo: newNoAt("B", nowFrom(ctx))}
	err = inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var zone string
		var shelf int
		var stdW, unitTare, tol, inRate decimal.Decimal
		err := tx.QueryRow(ctx, `SELECT s.req_temp_zone, s.shelf_life_days, s.std_unit_weight_kg, s.tare_weight_kg,
			s.weight_tolerance_pct, o.inbound_handling_rate
			FROM base_sku s JOIN base_owner o ON o.id = s.owner_id WHERE s.id=$1 AND s.owner_id=$2`,
			r.SkuID, r.OwnerID).Scan(&zone, &shelf, &stdW, &unitTare, &tol, &inRate)
		if errors.Is(err, pgx.ErrNoRows) {
			return biz("商品不属于该货主")
		} else if err != nil {
			return err
		}
		var overrideBy *int64
		if !r.IsInitInventory && domain.CenterTempAlarm(zone, r.CargoCenterTempC) {
			if !r.SupervisorApproved {
				return biz("商品中心温度 %.1f℃ 超标，需主管授权后收货", r.CargoCenterTempC)
			}
			id, err := s.approveTempOverride(ctx, tx, operatorID, r)
			if err != nil {
				return err
			}
			overrideBy = &id
		}
		exp := prod.AddDate(0, 0, shelf)
		resp.ExpDate = exp.Format("2006-01-02")

		totalQty, totalNet := 0, decimal.Zero
		for _, ln := range r.Lines {
			if ln.Qty <= 0 {
				return biz("件数必须大于 0")
			}
			if ln.WeightSource == "MANUAL_INPUT" && ln.ManualReason == "" {
				return biz("托盘 %s 人工改重必须填写原因", ln.LpnCode)
			}
			totalQty += ln.Qty
			totalNet = totalNet.Add(domain.NetWeight(ln.GrossKg, ln.Qty, unitTare, ln.PalletTareKg))
		}
		var supplierID, poLine *int64
		if r.POLineID != 0 {
			if r.IsInitInventory {
				return biz("期初赋码不能关联采购单")
			}
			price, sid, sname, err := poLineReceipt(ctx, tx, r.POLineID, r.OwnerID, r.SkuID, totalQty, totalNet)
			if err != nil {
				return err
			}
			r.UnitPurchaseCost, r.SupplierName, supplierID, poLine = price, sname, &sid, &r.POLineID
			// 按采购单收货生成供应商应付：本车实重 × 采购单价
			var poNo string
			if err := tx.QueryRow(ctx, `SELECT o.po_no FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id WHERE l.id=$1`, r.POLineID).Scan(&poNo); err != nil {
				return err
			}
			if err := createPartnerBill(ctx, tx, "AP", sid, r.OwnerID, "INBOUND", resp.BatchNo, poNo, inDate, totalNet.Mul(price)); err != nil {
				return err
			}
		}
		var batchID int64
		if err := tx.QueryRow(ctx, `INSERT INTO inv_batch (batch_no, owner_id, sku_id, supplier_name, inbound_order_no,
			prod_date, exp_date, inbound_date, carriage_temp_c, cargo_center_temp_c, quarantine_cert_no,
			unit_purchase_cost, init_qty, init_weight_kg, temp_override_by, po_line_id, supplier_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) RETURNING id`,
			resp.BatchNo, r.OwnerID, r.SkuID, r.SupplierName, r.OrderNo, prod, exp, inDate,
			r.CarriageTempC, r.CargoCenterTempC, r.QuarantineCertNo, r.UnitPurchaseCost, totalQty, totalNet, overrideBy, poLine, supplierID).Scan(&batchID); err != nil {
			return err
		}

		txType := domain.TxInbound
		if r.IsInitInventory {
			txType = domain.TxInitInventory
		}
		for i, ln := range r.Lines {
			var roomZone string
			var locked bool
			if err := tx.QueryRow(ctx, `SELECT c.temp_zone, l.is_locked FROM base_location l
				JOIN base_cold_room c ON c.id = l.room_id WHERE l.id=$1`, ln.LocationID).Scan(&roomZone, &locked); err != nil {
				return biz("库位 %d 不存在", ln.LocationID)
			}
			if locked {
				return biz("库位 %d 已锁定（盘点/维修）", ln.LocationID)
			}
			if err := domain.CheckZone(zone, roomZone); err != nil {
				return biz("第 %d 行: %s", i+1, err)
			}
			net := domain.NetWeight(ln.GrossKg, ln.Qty, unitTare, ln.PalletTareKg)
			if !net.IsPositive() {
				return biz("第 %d 行净重不大于 0", i+1)
			}
			lpn := ln.LpnCode
			if lpn == "" {
				lpn = fmt.Sprintf("%s-%02d", resp.BatchNo, i+1)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO inv_balance (owner_id, sku_id, batch_id, location_id, lpn_code, qty, weight_kg)
				VALUES ($1,$2,$3,$4,$5,$6,$7)`, r.OwnerID, r.SkuID, batchID, ln.LocationID, lpn, ln.Qty, net); err != nil {
				return err
			}
			src := ln.WeightSource
			if src == "" {
				src = "SCALE_AUTO"
			}
			if err := writeLedger(ctx, tx, ledgerRow{TxType: txType, RefOrderNo: r.OrderNo, OwnerID: r.OwnerID, SkuID: r.SkuID,
				BatchID: batchID, LocationID: ln.LocationID, Lpn: lpn, ChangeQty: ln.Qty, BeforeW: decimal.Zero, ChangeW: net,
				WeightSource: src, RawScale: ln.RawScaleKg, OperatorID: operatorID, Remark: ln.ManualReason}); err != nil {
				return err
			}
			dev := domain.WeightDeviationPct(net, ln.Qty, stdW)
			resp.Lines = append(resp.Lines, InboundLineResult{LpnCode: lpn, NetKg: net, DeviationPct: dev, OutOfTolerane: dev.Abs().GreaterThan(tol)})
		}
		if !r.IsInitInventory && inRate.IsPositive() {
			_, err = tx.Exec(ctx, `INSERT INTO fin_handling_charge (charge_no, owner_id, batch_id, ref_order_no, charge_type, calc_basis_ton, unit_rate, amount, occurred_date)
				VALUES ($1,$2,$3,$4,'INBOUND_UNLOAD',$5,$6,$7,$8)`, newNo("CH"), r.OwnerID, batchID, r.OrderNo,
				totalNet.Div(decimal.NewFromInt(1000)).Round(3), inRate, domain.HandlingFee(totalNet, inRate), nowFrom(ctx))
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// ---------- 出库①：FEFO 软锁预占 ----------

type AllocateReq struct {
	OwnerID      int64  `json:"owner_id"`
	CustomerName string `json:"customer_name"`
	// 关联销售单（自营）：货主、客户、售价以订单为准，件数不超过未发数量
	SONo         string         `json:"so_no"`
	VehiclePlate string         `json:"vehicle_plate"`
	Items        []AllocateItem `json:"items"`
}
type AllocateItem struct {
	SkuID         int64            `json:"sku_id"`
	Qty           int              `json:"qty"`
	UnitSalePrice *decimal.Decimal `json:"unit_sale_price"`
}
type PickLine struct {
	AllocationID int64           `json:"allocation_id"`
	SkuID        int64           `json:"sku_id"`
	BatchNo      string          `json:"batch_no"`
	LocCode      string          `json:"loc_code"`
	LpnCode      string          `json:"lpn_code"`
	ExpDate      string          `json:"exp_date"`
	Qty          int             `json:"qty"`
	EstWeightKg  decimal.Decimal `json:"est_weight_kg"`
}
type AllocateResp struct {
	OrderNo string     `json:"order_no"`
	Picks   []PickLine `json:"picks"`
}

func (s *InventoryService) AllocateFEFO(ctx context.Context, r AllocateReq) (*AllocateResp, error) {
	resp := &AllocateResp{OrderNo: newNoAt("OB", nowFrom(ctx))}
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var soID, customerID *int64
		if r.SONo != "" {
			sid, oid, cid, cname, err := soHeader(ctx, tx, r.SONo)
			if err != nil {
				return err
			}
			soID, customerID, r.OwnerID, r.CustomerName = &sid, &cid, oid, cname
		}
		var orderID int64
		if err := tx.QueryRow(ctx, `INSERT INTO ob_order (order_no, owner_id, customer_name, vehicle_plate, created_at, so_id, customer_id) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`,
			resp.OrderNo, r.OwnerID, r.CustomerName, r.VehiclePlate, nowFrom(ctx), soID, customerID).Scan(&orderID); err != nil {
			return err
		}
		seenSku := map[int64]bool{}
		for _, it := range r.Items {
			var soLine *int64
			if soID != nil {
				if seenSku[it.SkuID] {
					return biz("同一商品请合并为一行")
				}
				seenSku[it.SkuID] = true
				lid, price, err := soLineAllocate(ctx, tx, *soID, it.SkuID, it.Qty)
				if err != nil {
					return err
				}
				soLine, it.UnitSalePrice = &lid, &price
			}
			// 行锁锁住候选库存，防止并发一货两卖；ORDER BY id 保证加锁顺序一致避免死锁
			rows, err := tx.Query(ctx, `SELECT b.id, b.batch_id, ib.exp_date, ib.inbound_date, l.loc_type='PICK_FACE', l.pick_priority,
				b.qty, b.locked_qty, b.weight_kg, b.locked_weight_kg, ib.batch_no, l.loc_code, b.lpn_code
				FROM inv_balance b JOIN inv_batch ib ON ib.id=b.batch_id JOIN base_location l ON l.id=b.location_id
				WHERE b.owner_id=$1 AND b.sku_id=$2 AND b.inv_status='AVAILABLE' AND b.qty > b.locked_qty AND NOT l.is_locked
				ORDER BY b.id FOR UPDATE OF b`, r.OwnerID, it.SkuID)
			if err != nil {
				return err
			}
			var cands []domain.StockRow
			meta := map[int64][3]string{}
			for rows.Next() {
				var sr domain.StockRow
				var bn, lc, lpn string
				if err := rows.Scan(&sr.BalanceID, &sr.BatchID, &sr.ExpDate, &sr.InboundDate, &sr.IsPickFace, &sr.PickPriority,
					&sr.Qty, &sr.LockedQty, &sr.WeightKg, &sr.LockedWeight, &bn, &lc, &lpn); err != nil {
					rows.Close()
					return err
				}
				cands = append(cands, sr)
				meta[sr.BalanceID] = [3]string{bn, lc, lpn}
			}
			rows.Close()
			exp := map[int64]time.Time{}
			for _, c := range cands {
				exp[c.BalanceID] = c.ExpDate
			}
			allocs, err := domain.AllocateFEFO(cands, it.Qty)
			if err != nil {
				return biz("商品 %d: %s", it.SkuID, err)
			}
			for _, a := range allocs {
				if _, err := tx.Exec(ctx, `UPDATE inv_balance SET locked_qty=locked_qty+$2, locked_weight_kg=locked_weight_kg+$3,
					version=version+1, updated_at=NOW() WHERE id=$1`, a.BalanceID, a.Qty, a.WeightKg); err != nil {
					return err
				}
				var aid int64
				if err := tx.QueryRow(ctx, `INSERT INTO ob_allocation (order_id, balance_id, sku_id, batch_id, locked_qty, locked_weight_kg, unit_sale_price, so_line_id)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`, orderID, a.BalanceID, it.SkuID, a.BatchID, a.Qty, a.WeightKg, it.UnitSalePrice, soLine).Scan(&aid); err != nil {
					return err
				}
				m := meta[a.BalanceID]
				resp.Picks = append(resp.Picks, PickLine{AllocationID: aid, SkuID: it.SkuID, BatchNo: m[0], LocCode: m[1], LpnCode: m[2],
					ExpDate: exp[a.BalanceID].Format("2006-01-02"), Qty: a.Qty, EstWeightKg: a.WeightKg})
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// ---------- 出库②：月台扫码过磅复核 + 硬扣 + 尾箱干耗平账 ----------

type WeighShipLine struct {
	AllocationID int64            `json:"allocation_id"`
	ScannedLpn   string           `json:"scanned_lpn"`
	Qty          int              `json:"qty"`
	NetKg        decimal.Decimal  `json:"net_kg"`
	WeightSource string           `json:"weight_source"`
	RawScaleKg   *decimal.Decimal `json:"raw_scale_kg"`
	ManualReason string           `json:"manual_reason"`
}
type WeighShipReq struct {
	OrderNo string          `json:"order_no"`
	Lines   []WeighShipLine `json:"lines"`
}
type WeighShipResp struct {
	OrderNo         string          `json:"order_no"`
	TotalQty        int             `json:"total_qty"`
	TotalNetKg      decimal.Decimal `json:"total_net_kg"`
	ReceivableAmt   decimal.Decimal `json:"receivable_amount"`
	AutoShrinkageKg decimal.Decimal `json:"auto_shrinkage_kg"`
}

func (s *InventoryService) WeighShip(ctx context.Context, operatorID int64, r WeighShipReq) (*WeighShipResp, error) {
	resp := &WeighShipResp{OrderNo: r.OrderNo}
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var orderID, ownerID int64
		var soID *int64
		var status string
		if err := tx.QueryRow(ctx, `SELECT id, owner_id, status, so_id FROM ob_order WHERE order_no=$1 FOR UPDATE`, r.OrderNo).
			Scan(&orderID, &ownerID, &status, &soID); err != nil {
			return biz("出库单不存在")
		}
		if status != "ALLOCATED" {
			return biz("出库单状态为 %s，不能重复过磅出库", status)
		}
		var outRate decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT outbound_handling_rate FROM base_owner WHERE id=$1`, ownerID).Scan(&outRate); err != nil {
			return err
		}
		for _, ln := range r.Lines {
			if ln.WeightSource == "MANUAL_INPUT" && ln.ManualReason == "" {
				return biz("托盘 %s 人工改重必须填写原因", ln.ScannedLpn)
			}
			var balID, skuID, batchID, locID int64
			var lockQty int
			var lockW decimal.Decimal
			var price *decimal.Decimal
			var shipped bool
			var soLine *int64
			if err := tx.QueryRow(ctx, `SELECT balance_id, sku_id, batch_id, locked_qty, locked_weight_kg, unit_sale_price, shipped, so_line_id
				FROM ob_allocation WHERE id=$1 AND order_id=$2`, ln.AllocationID, orderID).
				Scan(&balID, &skuID, &batchID, &lockQty, &lockW, &price, &shipped, &soLine); err != nil {
				return biz("预占明细 %d 不属于该单", ln.AllocationID)
			}
			if shipped {
				return biz("预占明细 %d 已出库", ln.AllocationID)
			}
			var st domain.BalanceState
			var lpn string
			if err := tx.QueryRow(ctx, `SELECT qty, locked_qty, weight_kg, locked_weight_kg, lpn_code, location_id FROM inv_balance WHERE id=$1 FOR UPDATE`, balID).
				Scan(&st.Qty, &st.LockedQty, &st.WeightKg, &st.LockedWeight, &lpn, &locID); err != nil {
				return err
			}
			if ln.ScannedLpn != lpn {
				return biz("扫码托盘 %s 与拣货指令 %s 不符", ln.ScannedLpn, lpn)
			}
			// 实发件数可少于预占（缺件），差额随释放锁回到可用
			if ln.Qty > lockQty {
				return biz("托盘 %s 实发 %d 件超过预占 %d 件", lpn, ln.Qty, lockQty)
			}
			res, err := domain.ApplyShipment(st, lockQty, lockW, ln.Qty, ln.NetKg)
			if err != nil {
				return biz("托盘 %s: %s", lpn, err)
			}
			curQ, curW := st.Qty, st.WeightKg
			for _, dl := range res.Deltas {
				src, raw, reason, p := "SYSTEM_CALC", (*decimal.Decimal)(nil), "尾箱自然干耗自动核销", (*decimal.Decimal)(nil)
				if dl.TxType == domain.TxOutbound {
					src, raw, reason, p = ln.WeightSource, ln.RawScaleKg, ln.ManualReason, price
					if src == "" {
						src = "SCALE_AUTO"
					}
				} else {
					resp.AutoShrinkageKg = resp.AutoShrinkageKg.Add(dl.ChangeWeight.Neg())
				}
				if err := writeLedger(ctx, tx, ledgerRow{TxType: dl.TxType, RefOrderNo: r.OrderNo, OwnerID: ownerID, SkuID: skuID, BatchID: batchID,
					LocationID: locID, Lpn: lpn, BeforeQty: curQ, ChangeQty: dl.ChangeQty, BeforeW: curW, ChangeW: dl.ChangeWeight,
					WeightSource: src, RawScale: raw, SalePrice: p, OperatorID: operatorID, Remark: reason}); err != nil {
					return err
				}
				curQ += dl.ChangeQty
				curW = curW.Add(dl.ChangeWeight)
			}
			a := res.After
			if _, err := tx.Exec(ctx, `UPDATE inv_balance SET qty=$2, locked_qty=$3, weight_kg=$4, locked_weight_kg=$5, version=version+1, updated_at=NOW() WHERE id=$1`,
				balID, a.Qty, a.LockedQty, a.WeightKg, a.LockedWeight); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE ob_allocation SET shipped=TRUE WHERE id=$1`, ln.AllocationID); err != nil {
				return err
			}
			if soLine != nil {
				// 预占全部从"已配货"转出：实发计入已发，缺件差额回到"待发"可再次配货
				amt := decimal.Zero
				if price != nil {
					amt = ln.NetKg.Mul(*price).Round(2)
				}
				if _, err := tx.Exec(ctx, `UPDATE so_order_line SET allocated_qty=allocated_qty-$2, shipped_qty=shipped_qty+$3,
					shipped_weight_kg=shipped_weight_kg+$4, shipped_amount=shipped_amount+$5 WHERE id=$1`, *soLine, lockQty, ln.Qty, ln.NetKg, amt); err != nil {
					return err
				}
			}
			resp.TotalQty += ln.Qty
			resp.TotalNetKg = resp.TotalNetKg.Add(ln.NetKg)
			if price != nil {
				resp.ReceivableAmt = resp.ReceivableAmt.Add(ln.NetKg.Mul(*price)).Round(2)
			}
		}
		var pending int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM ob_allocation WHERE order_id=$1 AND NOT shipped`, orderID).Scan(&pending); err != nil {
			return err
		}
		if pending > 0 {
			return biz("还有 %d 个托盘未过磅复核，请整单一次提交", pending)
		}
		if _, err := tx.Exec(ctx, `UPDATE ob_order SET status='SHIPPED' WHERE id=$1`, orderID); err != nil {
			return err
		}
		if soID != nil {
			if err := soRefreshStatus(ctx, tx, *soID); err != nil {
				return err
			}
		}
		// 自营销售出库生成客户应收（现场零售未建档客户不挂账）
		var customerID *int64
		var soNo *string
		if err := tx.QueryRow(ctx, `SELECT o.customer_id, s.so_no FROM ob_order o LEFT JOIN so_order s ON s.id=o.so_id WHERE o.id=$1`, orderID).Scan(&customerID, &soNo); err != nil {
			return err
		}
		if customerID != nil {
			ref := ""
			if soNo != nil {
				ref = *soNo
			}
			if err := createPartnerBill(ctx, tx, "AR", *customerID, ownerID, "OUTBOUND", r.OrderNo, ref, nowFrom(ctx), resp.ReceivableAmt); err != nil {
				return err
			}
		}
		if outRate.IsPositive() {
			_, err := tx.Exec(ctx, `INSERT INTO fin_handling_charge (charge_no, owner_id, ref_order_no, charge_type, calc_basis_ton, unit_rate, amount, occurred_date)
				VALUES ($1,$2,$3,'OUTBOUND_LOAD',$4,$5,$6,$7)`, newNo("CH"), ownerID, r.OrderNo,
				resp.TotalNetKg.Div(decimal.NewFromInt(1000)).Round(3), outRate, domain.HandlingFee(resp.TotalNetKg, outRate), nowFrom(ctx))
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// ---------- 出库③：取消未出库单据，释放 FEFO 软锁 ----------

type CancelReq struct {
	OrderNo string `json:"order_no"`
}

type CancelResp struct {
	OrderNo     string `json:"order_no"`
	ReleasedQty int    `json:"released_qty"`
}

func (s *InventoryService) CancelOrder(ctx context.Context, r CancelReq) (*CancelResp, error) {
	resp := &CancelResp{OrderNo: r.OrderNo}
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var orderID int64
		var soID *int64
		var status string
		if err := tx.QueryRow(ctx, `SELECT id, status, so_id FROM ob_order WHERE order_no=$1 FOR UPDATE`, r.OrderNo).Scan(&orderID, &status, &soID); err != nil {
			return biz("出库单不存在")
		}
		if status != "ALLOCATED" {
			return biz("出库单状态为 %s，不能取消", status)
		}
		// 按 balance_id 顺序加锁，与配货路径一致，避免死锁
		rows, err := tx.Query(ctx, `SELECT balance_id, SUM(locked_qty)::int, SUM(locked_weight_kg) FROM ob_allocation
			WHERE order_id=$1 AND NOT shipped GROUP BY balance_id ORDER BY balance_id`, orderID)
		if err != nil {
			return err
		}
		type rel struct {
			id  int64
			qty int
			w   decimal.Decimal
		}
		var rels []rel
		for rows.Next() {
			var x rel
			if err := rows.Scan(&x.id, &x.qty, &x.w); err != nil {
				rows.Close()
				return err
			}
			rels = append(rels, x)
		}
		rows.Close()
		for _, x := range rels {
			if _, err := tx.Exec(ctx, `UPDATE inv_balance SET locked_qty=GREATEST(locked_qty-$2,0),
				locked_weight_kg=GREATEST(locked_weight_kg-$3,0), version=version+1, updated_at=NOW() WHERE id=$1`, x.id, x.qty, x.w); err != nil {
				return err
			}
			resp.ReleasedQty += x.qty
		}
		if soID != nil {
			// 配货量退回销售单
			if _, err := tx.Exec(ctx, `UPDATE so_order_line l SET allocated_qty = l.allocated_qty - x.q FROM (
				SELECT so_line_id, SUM(locked_qty)::int q FROM ob_allocation WHERE order_id=$1 AND NOT shipped AND so_line_id IS NOT NULL GROUP BY so_line_id) x
				WHERE l.id=x.so_line_id`, orderID); err != nil {
				return err
			}
			if err := soRefreshStatus(ctx, tx, *soID); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE ob_order SET status='CANCELLED' WHERE id=$1`, orderID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// ---------- 库内作业：整托移库 ----------

type MoveReq struct {
	BalanceID    int64  `json:"balance_id"`
	ToLocationID int64  `json:"to_location_id"`
	Remark       string `json:"remark"`
}

func (s *InventoryService) Move(ctx context.Context, operatorID int64, r MoveReq) (map[string]any, error) {
	var toCode string
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var b struct {
			owner, sku, batch, loc int64
			lpn, zone              string
			qty, locked            int
			w                      decimal.Decimal
		}
		if err := tx.QueryRow(ctx, `SELECT b.owner_id, b.sku_id, b.batch_id, b.location_id, b.lpn_code, s.req_temp_zone, b.qty, b.locked_qty, b.weight_kg
			FROM inv_balance b JOIN base_sku s ON s.id=b.sku_id WHERE b.id=$1 FOR UPDATE OF b`, r.BalanceID).
			Scan(&b.owner, &b.sku, &b.batch, &b.loc, &b.lpn, &b.zone, &b.qty, &b.locked, &b.w); err != nil {
			return biz("库存行不存在")
		}
		if b.qty == 0 {
			return biz("该托已无库存")
		}
		if b.locked > 0 {
			return biz("该托有 %d 件已被出库单锁定，不能移库", b.locked)
		}
		if b.loc == r.ToLocationID {
			return biz("目标库位与当前库位相同")
		}
		var roomZone string
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT l.loc_code, c.temp_zone, l.is_locked FROM base_location l JOIN base_cold_room c ON c.id=l.room_id WHERE l.id=$1`, r.ToLocationID).
			Scan(&toCode, &roomZone, &locked); err != nil {
			return biz("目标库位不存在")
		}
		if locked {
			return biz("目标库位已锁定")
		}
		if err := domain.CheckZone(b.zone, roomZone); err != nil {
			return biz("%s", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE inv_balance SET location_id=$2, version=version+1, updated_at=NOW() WHERE id=$1`, r.BalanceID, r.ToLocationID); err != nil {
			return dbErr(err, "库存行")
		}
		ref := newNo("MV")
		base := ledgerRow{TxType: "MOVE", RefOrderNo: ref, OwnerID: b.owner, SkuID: b.sku, BatchID: b.batch, Lpn: b.lpn,
			WeightSource: "SYSTEM_CALC", OperatorID: operatorID, Remark: r.Remark}
		out := base
		out.LocationID, out.BeforeQty, out.ChangeQty, out.BeforeW, out.ChangeW = b.loc, b.qty, -b.qty, b.w, b.w.Neg()
		in := base
		in.LocationID, in.BeforeQty, in.ChangeQty, in.BeforeW, in.ChangeW = r.ToLocationID, 0, b.qty, decimal.Zero, b.w
		if err := writeLedger(ctx, tx, out); err != nil {
			return err
		}
		return writeLedger(ctx, tx, in)
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"to_loc_code": toCode}, nil
}

// ---------- 库内作业：盘点差异调整 ----------

type AdjustReq struct {
	BalanceID     int64           `json:"balance_id"`
	CountedQty    int             `json:"counted_qty"`
	CountedWeight decimal.Decimal `json:"counted_weight_kg"`
	Reason        string          `json:"reason"`
}

func (s *InventoryService) CycleAdjust(ctx context.Context, operatorID int64, r AdjustReq) (map[string]any, error) {
	if r.Reason == "" {
		return nil, biz("盘点调整必须填写原因")
	}
	if r.CountedQty < 0 || r.CountedWeight.IsNegative() {
		return nil, biz("实盘件数与重量不能为负")
	}
	if r.CountedQty == 0 {
		r.CountedWeight = decimal.Zero // 0 件即 0 重，杜绝"0 件有重量"
	} else if !r.CountedWeight.IsPositive() {
		return nil, biz("有件数时实盘重量必须大于 0")
	}
	var dq int
	var dw decimal.Decimal
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var owner, sku, batch, loc int64
		var lpn string
		var qty, locked int
		var w decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT owner_id, sku_id, batch_id, location_id, lpn_code, qty, locked_qty, weight_kg FROM inv_balance WHERE id=$1 FOR UPDATE`, r.BalanceID).
			Scan(&owner, &sku, &batch, &loc, &lpn, &qty, &locked, &w); err != nil {
			return biz("库存行不存在")
		}
		if locked > 0 {
			return biz("该托有锁定件数，请先完成或取消相关出库单再盘点")
		}
		dq, dw = r.CountedQty-qty, r.CountedWeight.Sub(w)
		if dq == 0 && dw.IsZero() {
			return biz("实盘与账面一致，无需调整")
		}
		if _, err := tx.Exec(ctx, `UPDATE inv_balance SET qty=$2, weight_kg=$3, version=version+1, updated_at=NOW() WHERE id=$1`, r.BalanceID, r.CountedQty, r.CountedWeight); err != nil {
			return err
		}
		return writeLedger(ctx, tx, ledgerRow{TxType: "CYCLE_ADJUST", RefOrderNo: newNo("CC"), OwnerID: owner, SkuID: sku, BatchID: batch, LocationID: loc, Lpn: lpn,
			BeforeQty: qty, ChangeQty: dq, BeforeW: w, ChangeW: dw, WeightSource: "MANUAL_INPUT", OperatorID: operatorID, Remark: r.Reason})
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"delta_qty": dq, "delta_weight_kg": dw}, nil
}
