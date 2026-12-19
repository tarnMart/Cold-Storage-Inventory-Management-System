package service

import (
	"context"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

// PurchaseService 进销存 · 往来单位与采购订单。
type PurchaseService struct {
	DB   *pgxpool.Pool
	RBAC *rbac.Store
}

// ---------------- 往来单位 ----------------

type PartnerReq struct {
	ID           int64           `json:"id"`
	PartnerCode  string          `json:"partner_code"`
	PartnerName  string          `json:"partner_name"`
	PartnerType  string          `json:"partner_type"`
	ContactName  string          `json:"contact_name"`
	ContactPhone string          `json:"contact_phone"`
	Address      string          `json:"address"`
	TaxNo        string          `json:"tax_no"`
	PaymentDays  int             `json:"payment_days"`
	CreditLimit  decimal.Decimal `json:"credit_limit"` // 0 = 不控制
	Remark       string          `json:"remark"`
	Status       int             `json:"status"`
}

var partnerTypes = map[string]bool{"SUPPLIER": true, "CUSTOMER": true, "BOTH": true}

func (s *PurchaseService) SavePartner(ctx context.Context, r PartnerReq) (map[string]any, error) {
	r.PartnerCode, r.PartnerName = strings.TrimSpace(r.PartnerCode), strings.TrimSpace(r.PartnerName)
	if err := required(map[string]string{"单位编码": r.PartnerCode, "单位名称": r.PartnerName}); err != nil {
		return nil, err
	}
	if !partnerTypes[r.PartnerType] {
		return nil, biz("单位类型须为 供应商 / 客户 / 既是供应商又是客户")
	}
	if r.PaymentDays < 0 || r.PaymentDays > 365 {
		return nil, biz("账期须为 0~365 天")
	}
	if r.Status == 0 {
		r.Status = 1
	}
	if r.CreditLimit.IsNegative() {
		return nil, biz("信用额度不能为负数")
	}
	var err error
	if r.ID == 0 {
		err = s.DB.QueryRow(ctx, `INSERT INTO base_partner (partner_code, partner_name, partner_type, contact_name, contact_phone, address, tax_no, payment_days, remark, status, credit_limit)
			VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,''),NULLIF($7,''),$8,NULLIF($9,''),$10,$11) RETURNING id`,
			r.PartnerCode, r.PartnerName, r.PartnerType, r.ContactName, r.ContactPhone, r.Address, r.TaxNo, r.PaymentDays, r.Remark, r.Status, r.CreditLimit.Round(2)).Scan(&r.ID)
	} else {
		// 有未完结采购单的供应商不能改成纯客户或停用
		var open int
		if err := s.DB.QueryRow(ctx, `SELECT COUNT(*) FROM pur_order WHERE supplier_id=$1 AND status IN ('DRAFT','APPROVED','PARTIAL')`, r.ID).Scan(&open); err != nil {
			return nil, err
		}
		if open > 0 && (r.PartnerType == "CUSTOMER" || r.Status != 1) {
			return nil, biz("该供应商还有 %d 张未完结采购单，不能停用或改为纯客户", open)
		}
		// 有未结往来的一方不能被改掉（应收客户不能改纯供应商，应付供应商不能改纯客户）
		var openAR, openAP int
		if err := s.DB.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE direction='AR'), COUNT(*) FILTER (WHERE direction='AP')
			FROM fin_partner_bill WHERE partner_id=$1 AND status<>'PAID'`, r.ID).Scan(&openAR, &openAP); err != nil {
			return nil, err
		}
		if openAR > 0 && r.PartnerType == "SUPPLIER" {
			return nil, biz("该客户还有 %d 张未收应收单，不能改为纯供应商", openAR)
		}
		if openAP > 0 && r.PartnerType == "CUSTOMER" {
			return nil, biz("该供应商还有 %d 张未付应付单，不能改为纯客户", openAP)
		}
		var tag interface{ RowsAffected() int64 }
		tag, err = s.DB.Exec(ctx, `UPDATE base_partner SET partner_code=$2, partner_name=$3, partner_type=$4, contact_name=NULLIF($5,''), contact_phone=NULLIF($6,''),
			address=NULLIF($7,''), tax_no=NULLIF($8,''), payment_days=$9, remark=NULLIF($10,''), status=$11, credit_limit=$12 WHERE id=$1`,
			r.ID, r.PartnerCode, r.PartnerName, r.PartnerType, r.ContactName, r.ContactPhone, r.Address, r.TaxNo, r.PaymentDays, r.Remark, r.Status, r.CreditLimit.Round(2))
		if err == nil && tag.RowsAffected() == 0 {
			return nil, biz("往来单位不存在")
		}
	}
	if err != nil {
		return nil, dbErr(err, "单位编码或名称")
	}
	return map[string]any{"id": r.ID}, nil
}

// ---------------- 采购订单 ----------------

type POLineReq struct {
	SkuID     int64           `json:"sku_id"`
	OrderQty  int             `json:"order_qty"`
	UnitPrice decimal.Decimal `json:"unit_price"`
}

type POReq struct {
	PoNo         string      `json:"po_no"` // 空 = 新建
	OwnerID      int64       `json:"owner_id"`
	SupplierID   int64       `json:"supplier_id"`
	ExpectedDate string      `json:"expected_date"`
	Remark       string      `json:"remark"`
	Lines        []POLineReq `json:"lines"`
}

// SavePO 新建或修改草稿采购单（已审批的单不能改，需关闭后重下）。
func (s *PurchaseService) SavePO(ctx context.Context, actorID int64, r POReq) (map[string]any, error) {
	if len(r.Lines) == 0 || len(r.Lines) > 50 {
		return nil, biz("采购单须有 1~50 行商品")
	}
	var expected *time.Time
	if r.ExpectedDate != "" {
		t, err := time.Parse("2006-01-02", r.ExpectedDate)
		if err != nil {
			return nil, biz("预计到货日期格式错误")
		}
		expected = &t
	}
	poNo := r.PoNo
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var selfOp bool
		if err := tx.QueryRow(ctx, `SELECT is_self_operated FROM base_owner WHERE id=$1 AND status=1`, r.OwnerID).Scan(&selfOp); err != nil {
			return biz("货主不存在或已停用")
		}
		if !selfOp {
			return biz("采购订单只用于自营货主；代管货主的货物直接入库")
		}
		var ptype string
		if err := tx.QueryRow(ctx, `SELECT partner_type FROM base_partner WHERE id=$1 AND status=1`, r.SupplierID).Scan(&ptype); err != nil {
			return biz("供应商不存在或已停用")
		}
		if ptype == "CUSTOMER" {
			return biz("该往来单位是客户，不能作为供应商")
		}
		var poID int64
		today := nowFrom(ctx)
		if poNo == "" {
			poNo = newNoAt("PO", today)
			if err := tx.QueryRow(ctx, `INSERT INTO pur_order (po_no, owner_id, supplier_id, order_date, expected_date, remark, created_by)
				VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),$7) RETURNING id`, poNo, r.OwnerID, r.SupplierID, today, expected, r.Remark, actorID).Scan(&poID); err != nil {
				return err
			}
		} else {
			var status string
			if err := tx.QueryRow(ctx, `SELECT id, status FROM pur_order WHERE po_no=$1 FOR UPDATE`, poNo).Scan(&poID, &status); err != nil {
				return biz("采购单不存在")
			}
			if status != "DRAFT" {
				return biz("只有草稿可以修改（当前：%s）", poStatusLabel[status])
			}
			if _, err := tx.Exec(ctx, `UPDATE pur_order SET owner_id=$2, supplier_id=$3, expected_date=$4, remark=NULLIF($5,''), updated_at=NOW() WHERE id=$1`,
				poID, r.OwnerID, r.SupplierID, expected, r.Remark); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM pur_order_line WHERE po_id=$1`, poID); err != nil {
				return err
			}
		}
		for i, ln := range r.Lines {
			if ln.OrderQty <= 0 || !ln.UnitPrice.IsPositive() {
				return biz("第 %d 行：件数与单价必须大于 0", i+1)
			}
			var stdW decimal.Decimal
			if err := tx.QueryRow(ctx, `SELECT std_unit_weight_kg FROM base_sku WHERE id=$1 AND owner_id=$2 AND status=1`, ln.SkuID, r.OwnerID).Scan(&stdW); err != nil {
				return biz("第 %d 行：商品不属于该货主或已停用", i+1)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO pur_order_line (po_id, line_no, sku_id, order_qty, est_weight_kg, unit_price) VALUES ($1,$2,$3,$4,$5,$6)`,
				poID, i+1, ln.SkuID, ln.OrderQty, stdW.Mul(decimal.NewFromInt(int64(ln.OrderQty))), ln.UnitPrice.Round(4)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"po_no": poNo}, nil
}

var poStatusLabel = map[string]string{"DRAFT": "草稿", "APPROVED": "已审批", "PARTIAL": "部分到货", "RECEIVED": "已收齐", "CLOSED": "已关闭", "CANCELLED": "已作废"}

type POActionReq struct {
	PoNo   string `json:"po_no"`
	Action string `json:"action"` // approve / cancel / close
	Reason string `json:"reason"`
}

// Action 审批（草稿 → 已审批，不能审批自己下的单，超级管理员除外）、作废（无到货）、关闭（部分到货后不再等剩余，须填原因）。
func (s *PurchaseService) Action(ctx context.Context, actorID int64, actorRole string, r POActionReq) (map[string]any, error) {
	var status string
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var id, createdBy int64
		var received int
		if err := tx.QueryRow(ctx, `SELECT o.id, o.status, o.created_by, COALESCE((SELECT SUM(received_qty) FROM pur_order_line WHERE po_id=o.id),0)
			FROM pur_order o WHERE o.po_no=$1 FOR UPDATE`, r.PoNo).Scan(&id, &status, &createdBy, &received); err != nil {
			return biz("采购单不存在")
		}
		now := nowFrom(ctx)
		switch r.Action {
		case "approve":
			if status != "DRAFT" {
				return biz("只有草稿可以审批（当前：%s）", poStatusLabel[status])
			}
			if createdBy == actorID && (s.RBAC == nil || !s.RBAC.IsAdmin(actorRole)) {
				return biz("不能审批自己下的采购单，请由其他有审批权限的人审批")
			}
			status = "APPROVED"
			_, err := tx.Exec(ctx, `UPDATE pur_order SET status=$2, approved_by=$3, approved_at=$4, updated_at=NOW() WHERE id=$1`, id, status, actorID, now)
			return err
		case "cancel":
			if (status != "DRAFT" && status != "APPROVED") || received > 0 {
				return biz("已有到货或已完结的采购单不能作废，请改用关闭")
			}
			status = "CANCELLED"
		case "close":
			if status != "APPROVED" && status != "PARTIAL" {
				return biz("只有已审批或部分到货的采购单可以关闭（当前：%s）", poStatusLabel[status])
			}
			if strings.TrimSpace(r.Reason) == "" {
				return biz("关闭采购单须填写原因（如供应商缺货少送）")
			}
			status = "CLOSED"
		default:
			return biz("未知操作")
		}
		_, err := tx.Exec(ctx, `UPDATE pur_order SET status=$2, close_reason=NULLIF($3,''), closed_by=$4, closed_at=$5, updated_at=NOW() WHERE id=$1`, id, status, r.Reason, actorID, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"po_no": r.PoNo, "status": status}, nil
}

// poLineReceipt 入库关联采购单行时调用（在入库事务内）：校验并累加到货，返回以订单为准的单价与供应商。
func poLineReceipt(ctx context.Context, tx pgx.Tx, lineID, ownerID, skuID int64, qty int, weight decimal.Decimal) (price decimal.Decimal, supplierID int64, supplierName string, err error) {
	var poID, lOwner, lSku int64
	var status, poNo string
	var orderQty, recvQty int
	if err = tx.QueryRow(ctx, `SELECT l.po_id, o.po_no, o.owner_id, l.sku_id, o.status, l.order_qty, l.received_qty, l.unit_price, o.supplier_id, p.partner_name
		FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id JOIN base_partner p ON p.id=o.supplier_id WHERE l.id=$1 FOR UPDATE OF l, o`, lineID).
		Scan(&poID, &poNo, &lOwner, &lSku, &status, &orderQty, &recvQty, &price, &supplierID, &supplierName); err != nil {
		return price, 0, "", biz("采购单行不存在")
	}
	if status != "APPROVED" && status != "PARTIAL" {
		return price, 0, "", biz("采购单 %s 状态为「%s」，不能收货", poNo, poStatusLabel[status])
	}
	if lOwner != ownerID || lSku != skuID {
		return price, 0, "", biz("入库的货主或商品与采购单 %s 不一致", poNo)
	}
	if recvQty+qty > orderQty {
		return price, 0, "", biz("超出采购数量：采购单 %s 该行订 %d 件，已到 %d 件，本次 %d 件", poNo, orderQty, recvQty, qty)
	}
	if _, err = tx.Exec(ctx, `UPDATE pur_order_line SET received_qty=received_qty+$2, received_weight_kg=received_weight_kg+$3 WHERE id=$1`, lineID, qty, weight); err != nil {
		return
	}
	_, err = tx.Exec(ctx, `UPDATE pur_order SET updated_at=NOW(), status = CASE WHEN NOT EXISTS (SELECT 1 FROM pur_order_line WHERE po_id=$1 AND received_qty < order_qty)
		THEN 'RECEIVED' ELSE 'PARTIAL' END WHERE id=$1`, poID)
	return
}

// ---------------- 查询 ----------------

func (q *QueryService) Partners(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT p.id, p.partner_code, p.partner_name, p.partner_type, p.contact_name, p.contact_phone, p.address, p.tax_no, p.payment_days, p.credit_limit::text, p.remark, p.status,
		(SELECT COUNT(*) FROM pur_order o WHERE o.supplier_id=p.id AND o.status NOT IN ('CANCELLED')) AS po_count
		FROM base_partner p WHERE ($1 = '' OR p.partner_type=$1 OR p.partner_type='BOTH') ORDER BY p.status, p.partner_code`, c.Query("type"))
}

func (q *QueryService) PurchaseOrders(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT o.po_no, o.status, o.order_date::text, o.expected_date::text, o.remark, o.close_reason, o.owner_id, ow.owner_name, o.supplier_id, p.partner_name AS supplier_name,
		cu.display_name AS created_by, ap.display_name AS approved_by, o.approved_at, o.created_at,
		COUNT(l.id) AS line_count, COALESCE(SUM(l.order_qty),0) AS order_qty, COALESCE(SUM(l.received_qty),0) AS received_qty,
		ROUND(COALESCE(SUM(l.est_weight_kg * l.unit_price),0), 2)::text AS est_amount,
		ROUND(COALESCE(SUM(l.received_weight_kg * l.unit_price),0), 2)::text AS received_amount,
		(o.expected_date < CURRENT_DATE AND o.status IN ('APPROVED','PARTIAL')) AS overdue
		FROM pur_order o JOIN base_owner ow ON ow.id=o.owner_id JOIN base_partner p ON p.id=o.supplier_id
		LEFT JOIN sys_user cu ON cu.id=o.created_by LEFT JOIN sys_user ap ON ap.id=o.approved_by
		LEFT JOIN pur_order_line l ON l.po_id=o.id
		WHERE ($1 = '' OR o.status = ANY(string_to_array($1, ','))) AND ($2::bigint = 0 OR o.supplier_id=$2)
		GROUP BY o.id, ow.owner_name, p.partner_name, cu.display_name, ap.display_name
		ORDER BY o.created_at DESC LIMIT 500`, c.Query("status"), intParam(c, "supplier_id"))
}

func (q *QueryService) PurchaseOrderDetail(c *gin.Context) (any, error) {
	lines, err := q.rows(c, `SELECT l.id, l.line_no, l.sku_id, s.sku_code, s.sku_name, s.std_unit_weight_kg::text, l.order_qty, l.est_weight_kg::text, l.unit_price::text,
		l.received_qty, l.received_weight_kg::text, ROUND(l.est_weight_kg*l.unit_price, 2)::text AS est_amount, ROUND(l.received_weight_kg*l.unit_price, 2)::text AS received_amount
		FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id JOIN base_sku s ON s.id=l.sku_id WHERE o.po_no=$1 ORDER BY l.line_no`, c.Param("poNo"))
	if err != nil {
		return nil, err
	}
	receipts, err := q.rows(c, `SELECT b.batch_no, b.inbound_order_no, b.inbound_date::text, b.init_qty, b.init_weight_kg::text, s.sku_name, l.line_no,
		b.cargo_center_temp_c::text, u.display_name AS temp_override_by
		FROM inv_batch b JOIN pur_order_line l ON l.id=b.po_line_id JOIN pur_order o ON o.id=l.po_id JOIN base_sku s ON s.id=b.sku_id
		LEFT JOIN sys_user u ON u.id=b.temp_override_by WHERE o.po_no=$1 ORDER BY b.id`, c.Param("poNo"))
	return map[string]any{"lines": lines, "receipts": receipts}, err
}

// OpenPOLines 入库时可选的采购单行：该货主已审批 / 部分到货的采购单里还没收齐的行。
func (q *QueryService) OpenPOLines(c *gin.Context) (any, error) {
	return q.rows(c, `SELECT l.id, o.po_no, l.line_no, p.partner_name AS supplier_name, l.sku_id, s.sku_code, s.sku_name, l.order_qty, l.received_qty,
		(l.order_qty - l.received_qty) AS remaining_qty, l.unit_price::text, o.expected_date::text
		FROM pur_order_line l JOIN pur_order o ON o.id=l.po_id JOIN base_partner p ON p.id=o.supplier_id JOIN base_sku s ON s.id=l.sku_id
		WHERE o.owner_id=$1 AND o.status IN ('APPROVED','PARTIAL') AND l.received_qty < l.order_qty
		ORDER BY o.expected_date NULLS LAST, o.po_no, l.line_no`, intParam(c, "owner_id"))
}
