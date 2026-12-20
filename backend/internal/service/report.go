package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"
)

// 收发存汇总：全部取自 inv_ledger（只追加的库存流水），期初 + 收 − 发 ± 调整 = 期末，与库存台账同源。
// 成本按批次个别计价：重量 × 该批次采购单价（代管货物没有成本）。

type ReportService struct{ DB *pgxpool.Pool }

// 列分组：流水类型 → 报表栏目（顺序即展示顺序）。MOVE 一出一进净额为 0，QC_RELEASE 只改状态不改数量。
var MovementBuckets = []struct {
	Key   string
	Types []string
}{
	{"in_purchase", []string{"INBOUND", "INIT_INVENTORY"}},
	{"in_return", []string{"RETURN_IN"}},
	{"out_sales", []string{"OUTBOUND"}},
	{"out_supplier", []string{"RETURN_OUT"}},
	{"out_damage", []string{"DAMAGE"}},
	{"out_shrink", []string{"SHRINKAGE_AUTO"}},
	{"adjust", []string{"CYCLE_ADJUST"}},
}

type Qty struct {
	Qty    int64            `json:"qty"`
	Kg     decimal.Decimal  `json:"kg"`
	Cost   *decimal.Decimal `json:"cost,omitempty"` // 无成本查看权限或代管货物时不返回
	rawCst decimal.Decimal
}

type MovementRow struct {
	Key         string           `json:"key"`
	OwnerID     int64            `json:"owner_id"`
	OwnerName   string           `json:"owner_name"`
	SelfOp      bool             `json:"self_operated"`
	SkuID       int64            `json:"sku_id,omitempty"`
	SkuCode     string           `json:"sku_code,omitempty"`
	SkuName     string           `json:"sku_name,omitempty"`
	BatchID     int64            `json:"batch_id,omitempty"`
	BatchNo     string           `json:"batch_no,omitempty"`
	ExpDate     string           `json:"exp_date,omitempty"`
	Open        Qty              `json:"open"`
	Buckets     map[string]*Qty  `json:"buckets"`
	Other       Qty              `json:"other"` // 未归类的变动（正常为 0）
	Close       Qty              `json:"close"`
	SalesAmount *decimal.Decimal `json:"sales_amount,omitempty"` // 销售收入（扣客户退货），仅自营且有权限
	Reconciled  bool             `json:"reconciled"`             // 期末 + 期后变动 = 当前库存
}

type MovementReq struct {
	From, To time.Time // 含首尾两天（业务时区）
	GroupBy  string    // sku / batch / owner
	OwnerID  int64
	ShowCost bool
	OnlyMove bool // 只看本期有发生额的行
}

type MovementResp struct {
	From         string         `json:"from"`
	To           string         `json:"to"`
	GroupBy      string         `json:"group_by"`
	ShowCost     bool           `json:"show_cost"`
	Rows         []*MovementRow `json:"rows"`
	Total        *MovementRow   `json:"total"`
	Unreconciled int            `json:"unreconciled"`
	BucketKeys   []string       `json:"bucket_keys"`
}

func dayStart(t time.Time) time.Time {
	y, m, d := t.In(time.Local).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
}

func (s *ReportService) StockMovement(ctx context.Context, r MovementReq) (*MovementResp, error) {
	if r.To.Before(r.From) {
		return nil, biz("截止日期不能早于起始日期")
	}
	if r.To.Sub(r.From) > 400*24*time.Hour {
		return nil, biz("查询区间不能超过 400 天")
	}
	start, end := dayStart(r.From), dayStart(r.To).AddDate(0, 0, 1)
	dims := map[string][]string{
		"sku":   {"g.owner_id", "g.sku_id"},
		"batch": {"g.owner_id", "g.sku_id", "g.batch_id"},
		"owner": {"g.owner_id"},
	}[r.GroupBy]
	if dims == nil {
		r.GroupBy, dims = "sku", []string{"g.owner_id", "g.sku_id"}
	}
	var cols []string
	sum := func(name, cond string) {
		cols = append(cols,
			fmt.Sprintf("COALESCE(SUM(g.change_qty) FILTER (WHERE %s),0)::bigint AS %s_q", cond, name),
			fmt.Sprintf("COALESCE(SUM(g.change_weight_kg) FILTER (WHERE %s),0) AS %s_w", cond, name),
			fmt.Sprintf("COALESCE(SUM(g.change_weight_kg * ib.unit_purchase_cost) FILTER (WHERE %s),0) AS %s_c", cond, name))
	}
	sum("open", "g.operated_at < $1")
	known := []string{}
	for _, b := range MovementBuckets {
		in := "'" + strings.Join(b.Types, "','") + "'"
		known = append(known, in)
		sum(b.Key, "g.operated_at >= $1 AND g.operated_at < $2 AND g.tx_type IN ("+in+")")
	}
	sum("other", "g.operated_at >= $1 AND g.operated_at < $2 AND g.tx_type NOT IN ("+strings.Join(known, ",")+")")
	sum("after", "g.operated_at >= $2")
	cols = append(cols, "COALESCE(SUM(-g.change_weight_kg * g.unit_sale_price) FILTER (WHERE g.operated_at >= $1 AND g.operated_at < $2 AND g.tx_type IN ('OUTBOUND','RETURN_IN')),0) AS sales")

	sel := strings.Join(dims, ", ")
	q := `WITH m AS (SELECT ` + sel + `, ` + strings.Join(cols, ", ") + `
		FROM inv_ledger g JOIN inv_batch ib ON ib.id = g.batch_id
		WHERE ($3::bigint = 0 OR g.owner_id = $3) GROUP BY ` + sel + `),
	bal AS (SELECT ` + strings.ReplaceAll(sel, "g.", "b.") + `, SUM(b.qty)::bigint AS q, SUM(b.weight_kg) AS w FROM inv_balance b GROUP BY ` + strings.ReplaceAll(sel, "g.", "b.") + `)
	SELECT m.*, COALESCE(bal.q,0), COALESCE(bal.w,0), o.owner_name, o.is_self_operated`
	join := " LEFT JOIN bal ON bal.owner_id = m.owner_id"
	from := " FROM m JOIN base_owner o ON o.id = m.owner_id"
	order := " ORDER BY o.id"
	switch r.GroupBy {
	case "sku":
		q += ", s.sku_code, s.sku_name"
		join += " AND bal.sku_id = m.sku_id"
		from += " JOIN base_sku s ON s.id = m.sku_id"
		order += ", s.sku_code"
	case "batch":
		q += ", s.sku_code, s.sku_name, ib.batch_no, ib.exp_date::text"
		join += " AND bal.sku_id = m.sku_id AND bal.batch_id = m.batch_id"
		from += " JOIN base_sku s ON s.id = m.sku_id JOIN inv_batch ib ON ib.id = m.batch_id"
		order += ", s.sku_code, ib.exp_date, ib.batch_no"
	}
	rows, err := s.DB.Query(ctx, q+from+join+order, start, end, r.OwnerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	resp := &MovementResp{From: dayStart(r.From).Format("2006-01-02"), To: dayStart(r.To).Format("2006-01-02"), GroupBy: r.GroupBy, ShowCost: r.ShowCost}
	for _, b := range MovementBuckets {
		resp.BucketKeys = append(resp.BucketKeys, b.Key)
	}
	total := &MovementRow{Key: "total", Buckets: map[string]*Qty{}}
	for _, b := range MovementBuckets {
		total.Buckets[b.Key] = &Qty{}
	}
	var totalSales decimal.Decimal
	for rows.Next() {
		row := &MovementRow{Buckets: map[string]*Qty{}}
		var after Qty
		var sales, balW decimal.Decimal
		var balQ int64
		dest := []any{&row.OwnerID}
		if r.GroupBy != "owner" {
			dest = append(dest, &row.SkuID)
		}
		if r.GroupBy == "batch" {
			dest = append(dest, &row.BatchID)
		}
		scanQ := func(x *Qty) { dest = append(dest, &x.Qty, &x.Kg, &x.rawCst) }
		scanQ(&row.Open)
		for _, b := range MovementBuckets {
			row.Buckets[b.Key] = &Qty{}
			scanQ(row.Buckets[b.Key])
		}
		scanQ(&row.Other)
		scanQ(&after)
		dest = append(dest, &sales, &balQ, &balW, &row.OwnerName, &row.SelfOp)
		switch r.GroupBy {
		case "sku":
			dest = append(dest, &row.SkuCode, &row.SkuName)
		case "batch":
			dest = append(dest, &row.SkuCode, &row.SkuName, &row.BatchNo, &row.ExpDate)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row.Key = fmt.Sprintf("%d-%d-%d", row.OwnerID, row.SkuID, row.BatchID)
		// 期末 = 期初 + 本期全部变动
		row.Close = row.Open
		add := func(dst *Qty, x Qty) {
			dst.Qty += x.Qty
			dst.Kg = dst.Kg.Add(x.Kg)
			dst.rawCst = dst.rawCst.Add(x.rawCst)
		}
		for _, b := range MovementBuckets {
			add(&row.Close, *row.Buckets[b.Key])
		}
		add(&row.Close, row.Other)
		row.Reconciled = row.Close.Qty+after.Qty == balQ && row.Close.Kg.Add(after.Kg).Equal(balW)
		moved := row.Other.Qty != 0 || !row.Other.Kg.IsZero()
		for _, b := range MovementBuckets {
			if x := row.Buckets[b.Key]; x.Qty != 0 || !x.Kg.IsZero() {
				moved = true
			}
		}
		if !moved && (r.OnlyMove || (row.Open.Qty == 0 && row.Open.Kg.IsZero())) {
			continue
		}
		if !row.Reconciled {
			resp.Unreconciled++
		}
		// 汇总
		add(&total.Open, row.Open)
		for _, b := range MovementBuckets {
			add(total.Buckets[b.Key], *row.Buckets[b.Key])
		}
		add(&total.Other, row.Other)
		add(&total.Close, row.Close)
		if r.ShowCost && row.SelfOp {
			sv := sales.Round(2)
			row.SalesAmount = &sv
			totalSales = totalSales.Add(sv)
		}
		exposeCost(row, r.ShowCost && row.SelfOp)
		resp.Rows = append(resp.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	total.Reconciled = resp.Unreconciled == 0
	if r.ShowCost {
		total.SalesAmount = &totalSales
	}
	exposeCost(total, r.ShowCost)
	resp.Total = total
	if resp.Rows == nil {
		resp.Rows = []*MovementRow{}
	}
	return resp, nil
}

func exposeCost(r *MovementRow, show bool) {
	set := func(x *Qty) {
		if show {
			v := x.rawCst.Round(2)
			x.Cost = &v
		}
	}
	set(&r.Open)
	for _, b := range r.Buckets {
		set(b)
	}
	set(&r.Other)
	set(&r.Close)
}

// MovementDetail 某行在区间内的流水明细（钻取）。
func (s *ReportService) MovementDetail(ctx context.Context, from, to time.Time, ownerID, skuID, batchID int64, showCost bool) ([]map[string]any, error) {
	start, end := dayStart(from), dayStart(to).AddDate(0, 0, 1)
	rows, err := s.DB.Query(ctx, `SELECT g.operated_at, g.tx_type, g.ref_order_no, ib.batch_no, g.lpn_code, l.loc_code, g.change_qty, g.change_weight_kg::text,
		CASE WHEN $6 AND o.is_self_operated THEN ROUND(g.change_weight_kg * ib.unit_purchase_cost, 2)::text END AS cost,
		g.weight_source, u.display_name AS operator, g.remark
		FROM inv_ledger g JOIN inv_batch ib ON ib.id=g.batch_id JOIN base_owner o ON o.id=g.owner_id
		LEFT JOIN base_location l ON l.id=g.location_id LEFT JOIN sys_user u ON u.id=g.operator_id
		WHERE g.operated_at >= $1 AND g.operated_at < $2 AND g.owner_id=$3 AND ($4::bigint=0 OR g.sku_id=$4) AND ($5::bigint=0 OR g.batch_id=$5)
		AND NOT (g.tx_type='MOVE') ORDER BY g.operated_at, g.id LIMIT 2000`, start, end, ownerID, skuID, batchID, showCost)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		v, err := rows.Values()
		if err != nil {
			return nil, err
		}
		keys := []string{"operated_at", "tx_type", "ref_order_no", "batch_no", "lpn_code", "loc_code", "change_qty", "change_weight_kg", "cost", "weight_source", "operator", "remark"}
		m := map[string]any{}
		for i, k := range keys {
			m[k] = v[i]
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
