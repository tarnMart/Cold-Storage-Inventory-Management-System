package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// 销售订单（自营）：订单 → 分批转出库单（FEFO 配货，件数不超过未发数量）→ 过磅出库回写已发件重与金额。

type SOLineReq struct {
	SkuID     int64           `json:"sku_id"`
	OrderQty  int             `json:"order_qty"`
	UnitPrice decimal.Decimal `json:"unit_price"`
}

type SOReq struct {
	SoNo            string      `json:"so_no"` // 空 = 新建
	OwnerID         int64       `json:"owner_id"`
	CustomerID      int64       `json:"customer_id"`
	DeliveryDate    string      `json:"delivery_date"`
	DeliveryAddress string      `json:"delivery_address"`
	Remark          string      `json:"remark"`
	Lines           []SOLineReq `json:"lines"`
}

var soStatusLabel = map[string]string{"DRAFT": "草稿", "APPROVED": "已审批", "PARTIAL": "部分发货", "SHIPPED": "已发齐", "CLOSED": "已关闭", "CANCELLED": "已作废"}

// SaveSO 新建或修改草稿销售单。同一商品只能一行（转出库时按商品对行）。
func (s *PurchaseService) SaveSO(ctx context.Context, actorID int64, r SOReq) (map[string]any, error) {
	if len(r.Lines) == 0 || len(r.Lines) > 50 {
		return nil, biz("销售单须有 1~50 行商品")
	}
	seen := map[int64]bool{}
	for i, ln := range r.Lines {
		if ln.OrderQty <= 0 || !ln.UnitPrice.IsPositive() {
			return nil, biz("第 %d 行：件数与单价必须大于 0", i+1)
		}
		if seen[ln.SkuID] {
			return nil, biz("第 %d 行：同一商品请合并为一行", i+1)
		}
		seen[ln.SkuID] = true
	}
	var delivery *time.Time
	if r.DeliveryDate != "" {
		t, err := time.Parse("2006-01-02", r.DeliveryDate)
		if err != nil {
			return nil, biz("交货日期格式错误")
		}
		delivery = &t
	}
	soNo := r.SoNo
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var selfOp bool
		if err := tx.QueryRow(ctx, `SELECT is_self_operated FROM base_owner WHERE id=$1 AND status=1`, r.OwnerID).Scan(&selfOp); err != nil {
			return biz("货主不存在或已停用")
		}
		if !selfOp {
			return biz("销售订单只用于自营货主；代管货主按货主指令直接出库")
		}
		var ptype string
		if err := tx.QueryRow(ctx, `SELECT partner_type FROM base_partner WHERE id=$1 AND status=1`, r.CustomerID).Scan(&ptype); err != nil {
			return biz("客户不存在或已停用")
		}
		if ptype == "SUPPLIER" {
			return biz("该往来单位是供应商，不能作为客户")
		}
		var soID int64
		today := nowFrom(ctx)
		if soNo == "" {
			soNo = newNoAt("SO", today)
			if err := tx.QueryRow(ctx, `INSERT INTO so_order (so_no, owner_id, customer_id, order_date, delivery_date, delivery_address, remark, created_by)
				VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''),$8) RETURNING id`, soNo, r.OwnerID, r.CustomerID, today, delivery, r.DeliveryAddress, r.Remark, actorID).Scan(&soID); err != nil {
				return err
			}
		} else {
			var status string
			if err := tx.QueryRow(ctx, `SELECT id, status FROM so_order WHERE so_no=$1 FOR UPDATE`, soNo).Scan(&soID, &status); err != nil {
				return biz("销售单不存在")
			}
			if status != "DRAFT" {
				return biz("只有草稿可以修改（当前：%s）", soStatusLabel[status])
			}
			if _, err := tx.Exec(ctx, `UPDATE so_order SET owner_id=$2, customer_id=$3, delivery_date=$4, delivery_address=NULLIF($5,''), remark=NULLIF($6,''), updated_at=NOW() WHERE id=$1`,
				soID, r.OwnerID, r.CustomerID, delivery, r.DeliveryAddress, r.Remark); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM so_order_line WHERE so_id=$1`, soID); err != nil {
				return err
			}
		}
		for i, ln := range r.Lines {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM base_sku WHERE id=$1 AND owner_id=$2 AND status=1)`, ln.SkuID, r.OwnerID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return biz("第 %d 行：商品不属于该货主或已停用", i+1)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO so_order_line (so_id, line_no, sku_id, order_qty, unit_price) VALUES ($1,$2,$3,$4,$5)`,
				soID, i+1, ln.SkuID, ln.OrderQty, ln.UnitPrice.Round(4)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"so_no": soNo}, nil
}

type SOActionReq struct {
	SoNo   string `json:"so_no"`
	Action string `json:"action"` // approve / cancel / close
	Reason string `json:"reason"`
	// 超出客户信用额度时由超级管理员强制放行（记录放行人）
	OverrideCredit bool `json:"override_credit"`
}

func (s *PurchaseService) SOAction(ctx context.Context, actorID int64, actorRole string, r SOActionReq) (map[string]any, error) {
	var status string
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var id, createdBy int64
		var allocated, shipped int
		// 先锁订单头，再统计行（与配货路径同顺序：订单头 → 订单行）
		if err := tx.QueryRow(ctx, `SELECT id, status, created_by FROM so_order WHERE so_no=$1 FOR UPDATE`, r.SoNo).Scan(&id, &status, &createdBy); err != nil {
			return biz("销售单不存在")
		}
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(allocated_qty),0), COALESCE(SUM(shipped_qty),0) FROM so_order_line WHERE so_id=$1`, id).Scan(&allocated, &shipped); err != nil {
			return err
		}
		now := nowFrom(ctx)
		switch r.Action {
		case "approve":
			if status != "DRAFT" {
				return biz("只有草稿可以审批（当前：%s）", soStatusLabel[status])
			}
			isAdmin := s.RBAC != nil && s.RBAC.IsAdmin(actorRole)
			if createdBy == actorID && !isAdmin {
				return biz("不能审批自己下的销售单，请由其他有审批权限的人审批")
			}
			var customerID int64
			var est decimal.Decimal
			if err := tx.QueryRow(ctx, `SELECT o.customer_id, COALESCE(ROUND(SUM(l.order_qty * k.std_unit_weight_kg * l.unit_price),2),0) FROM so_order o
				JOIN so_order_line l ON l.so_id=o.id JOIN base_sku k ON k.id=l.sku_id WHERE o.id=$1 GROUP BY o.customer_id`, id).Scan(&customerID, &est); err != nil {
				return err
			}
			// 同一客户的审批串行，避免两张单同时审批都挤进额度
			if _, err := tx.Exec(ctx, `SELECT 1 FROM base_partner WHERE id=$1 FOR UPDATE`, customerID); err != nil {
				return err
			}
			cr, err := customerCredit(ctx, tx, customerID, now)
			if err != nil {
				return err
			}
			var override *int64
			if cr.CreditLimit.IsPositive() && cr.Used.Add(est).GreaterThan(cr.CreditLimit) {
				if !r.OverrideCredit {
					return &BizError{Code: "CREDIT_LIMIT", Msg: fmt.Sprintf("超出信用额度：额度 %s，已占用 %s（未收 %s − 预收 %s + 在途订单 %s），本单预估 %s",
						cr.CreditLimit.StringFixed(2), cr.Used.StringFixed(2), cr.AROpen.StringFixed(2), cr.Prepaid.StringFixed(2), cr.OpenOrders.StringFixed(2), est.StringFixed(2))}
				}
				if !isAdmin {
					return biz("超出信用额度只能由超级管理员强制放行")
				}
				override = &actorID
			}
			status = "APPROVED"
			_, err = tx.Exec(ctx, `UPDATE so_order SET status=$2, approved_by=$3, approved_at=$4, credit_override_by=$5, updated_at=NOW() WHERE id=$1`, id, status, actorID, now, override)
			return err
		case "cancel":
			if (status != "DRAFT" && status != "APPROVED") || allocated > 0 || shipped > 0 {
				return biz("已配货或已发货的销售单不能作废，请先取消出库单或改用关闭")
			}
			status = "CANCELLED"
		case "close":
			if status != "APPROVED" && status != "PARTIAL" {
				return biz("只有已审批或部分发货的销售单可以关闭（当前：%s）", soStatusLabel[status])
			}
			if allocated > 0 {
				return biz("还有 %d 件已配货未发出，请先在出库过磅页取消对应出库单", allocated)
			}
			if strings.TrimSpace(r.Reason) == "" {
				return biz("关闭销售单须填写原因（如客户不再要剩余货物）")
			}
			status = "CLOSED"
		default:
			return biz("未知操作")
		}
		_, err := tx.Exec(ctx, `UPDATE so_order SET status=$2, close_reason=NULLIF($3,''), closed_by=$4, closed_at=$5, updated_at=NOW() WHERE id=$1`, id, status, r.Reason, actorID, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"so_no": r.SoNo, "status": status}, nil
}

// soHeader 转出库时锁定销售单并返回货主、客户；只有已审批 / 部分发货可配货。
func soHeader(ctx context.Context, tx pgx.Tx, soNo string) (soID, ownerID, customerID int64, customerName string, err error) {
	var status string
	if err = tx.QueryRow(ctx, `SELECT o.id, o.owner_id, o.customer_id, p.partner_name, o.status FROM so_order o JOIN base_partner p ON p.id=o.customer_id
		WHERE o.so_no=$1 FOR UPDATE OF o`, soNo).Scan(&soID, &ownerID, &customerID, &customerName, &status); err != nil {
		return 0, 0, 0, "", biz("销售单 %s 不存在", soNo)
	}
	if status != "APPROVED" && status != "PARTIAL" {
		return 0, 0, 0, "", biz("销售单 %s 状态为「%s」，不能配货出库", soNo, soStatusLabel[status])
	}
	return
}

// soLineAllocate 配货：校验未发数量并累加已配货；返回订单单价。
func soLineAllocate(ctx context.Context, tx pgx.Tx, soID, skuID int64, qty int) (lineID int64, price decimal.Decimal, err error) {
	var order, alloc, shipped int
	if err = tx.QueryRow(ctx, `SELECT id, order_qty, allocated_qty, shipped_qty, unit_price FROM so_order_line WHERE so_id=$1 AND sku_id=$2 FOR UPDATE`, soID, skuID).
		Scan(&lineID, &order, &alloc, &shipped, &price); err != nil {
		return 0, price, biz("商品 %d 不在该销售单上", skuID)
	}
	if rem := order - alloc - shipped; qty > rem {
		return 0, price, biz("超出销售数量：该行订 %d 件，已发 %d、已配货 %d，最多还能配 %d 件", order, shipped, alloc, rem)
	}
	_, err = tx.Exec(ctx, `UPDATE so_order_line SET allocated_qty=allocated_qty+$2 WHERE id=$1`, lineID, qty)
	return
}

// soRefreshStatus 发货 / 取消后按进度推进状态：全部发齐 → SHIPPED；有已发 → PARTIAL；否则 APPROVED。
func soRefreshStatus(ctx context.Context, tx pgx.Tx, soID int64) error {
	_, err := tx.Exec(ctx, `UPDATE so_order o SET updated_at=NOW(), status = CASE
		WHEN NOT EXISTS (SELECT 1 FROM so_order_line WHERE so_id=o.id AND shipped_qty < order_qty) THEN 'SHIPPED'
		WHEN EXISTS (SELECT 1 FROM so_order_line WHERE so_id=o.id AND shipped_qty > 0) THEN 'PARTIAL' ELSE 'APPROVED' END
		WHERE o.id=$1 AND o.status IN ('APPROVED','PARTIAL')`, soID)
	return err
}

// ---------------- 查询 ----------------

func (q *QueryService) SalesOrders(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT o.so_no, o.status, o.order_date::text, o.delivery_date::text, o.delivery_address, o.remark, o.close_reason, o.owner_id, ow.owner_name,
		o.customer_id, p.partner_name AS customer_name, cu.display_name AS created_by, ap.display_name AS approved_by, o.approved_at, o.created_at, o.credit_override_by IS NOT NULL AS credit_overridden,
		COUNT(l.id) AS line_count, COALESCE(SUM(l.order_qty),0) AS order_qty, COALESCE(SUM(l.allocated_qty),0) AS allocated_qty, COALESCE(SUM(l.shipped_qty),0) AS shipped_qty,
		ROUND(COALESCE(SUM(l.order_qty * s.std_unit_weight_kg * l.unit_price),0), 2)::text AS est_amount,
		COALESCE(SUM(l.shipped_amount),0)::text AS shipped_amount,
		(o.delivery_date < CURRENT_DATE AND o.status IN ('APPROVED','PARTIAL')) AS overdue
		FROM so_order o JOIN base_owner ow ON ow.id=o.owner_id JOIN base_partner p ON p.id=o.customer_id
		LEFT JOIN sys_user cu ON cu.id=o.created_by LEFT JOIN sys_user ap ON ap.id=o.approved_by
		LEFT JOIN so_order_line l ON l.so_id=o.id LEFT JOIN base_sku s ON s.id=l.sku_id
		WHERE ($1 = '' OR o.status = ANY(string_to_array($1, ','))) AND ($2::bigint = 0 OR o.customer_id=$2)
		GROUP BY o.id, ow.owner_name, p.partner_name, cu.display_name, ap.display_name
		ORDER BY o.created_at DESC LIMIT 500`, c.Query("status"), intParam(c, "customer_id"))
}

func (q *QueryService) SalesOrderDetail(c *gin.Context) (any, error) {
	no := c.Param("soNo")
	lines, err := q.rows(c, `SELECT l.id, l.line_no, l.sku_id, s.sku_code, s.sku_name, s.std_unit_weight_kg::text, l.order_qty, l.unit_price::text,
		l.allocated_qty, l.shipped_qty, l.shipped_weight_kg::text, l.shipped_amount::text, (l.order_qty - l.allocated_qty - l.shipped_qty) AS open_qty,
		COALESCE((SELECT SUM(b.qty - b.locked_qty) FROM inv_balance b WHERE b.sku_id=l.sku_id AND b.owner_id=o.owner_id AND b.inv_status='AVAILABLE'),0) AS available_qty
		FROM so_order_line l JOIN so_order o ON o.id=l.so_id JOIN base_sku s ON s.id=l.sku_id WHERE o.so_no=$1 ORDER BY l.line_no`, no)
	if err != nil {
		return nil, err
	}
	shipments, err := q.rows(c, `SELECT ob.order_no, ob.status, ob.vehicle_plate, ob.created_at,
		COALESCE(SUM(a.locked_qty),0) AS planned_qty,
		COALESCE((SELECT -SUM(change_qty) FROM inv_ledger WHERE ref_order_no=ob.order_no AND tx_type='OUTBOUND'),0) AS shipped_qty,
		COALESCE((SELECT -SUM(change_weight_kg) FROM inv_ledger WHERE ref_order_no=ob.order_no AND tx_type='OUTBOUND'),0)::text AS shipped_kg,
		COALESCE((SELECT ROUND(SUM(-change_weight_kg*unit_sale_price),2) FROM inv_ledger WHERE ref_order_no=ob.order_no AND tx_type='OUTBOUND'),0)::text AS amount
		FROM ob_order ob JOIN so_order o ON o.id=ob.so_id LEFT JOIN ob_allocation a ON a.order_id=ob.id
		WHERE o.so_no=$1 GROUP BY ob.id ORDER BY ob.id`, no)
	return map[string]any{"lines": lines, "shipments": shipments}, err
}

// OpenSOLines 出库下单可选：已审批 / 部分发货销售单里还有未发未配数量的行，附可用库存。
func (q *QueryService) OpenSOLines(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT l.id, o.so_no, l.line_no, o.customer_id, p.partner_name AS customer_name, o.delivery_date::text, o.delivery_address,
		l.sku_id, s.sku_code, s.sku_name, l.order_qty, l.allocated_qty, l.shipped_qty, (l.order_qty - l.allocated_qty - l.shipped_qty) AS open_qty, l.unit_price::text,
		COALESCE((SELECT SUM(b.qty - b.locked_qty) FROM inv_balance b WHERE b.sku_id=l.sku_id AND b.owner_id=o.owner_id AND b.inv_status='AVAILABLE'),0) AS available_qty
		FROM so_order_line l JOIN so_order o ON o.id=l.so_id JOIN base_partner p ON p.id=o.customer_id JOIN base_sku s ON s.id=l.sku_id
		WHERE o.owner_id=$1 AND o.status IN ('APPROVED','PARTIAL') AND l.order_qty - l.allocated_qty - l.shipped_qty > 0
		ORDER BY o.delivery_date NULLS LAST, o.so_no, l.line_no`, intParam(c, "owner_id"))
}
