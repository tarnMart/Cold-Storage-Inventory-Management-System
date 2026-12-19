package service

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

// ProfitService 自营批次真实净利穿透（文档 5.2）。
type ProfitService struct{ DB *pgxpool.Pool }

type BatchProfitRow struct {
	BatchNo        string          `json:"batch_no"`
	SkuName        string          `json:"sku_name"`
	InboundDate    string          `json:"inbound_date"`
	ExpDate        string          `json:"exp_date"`
	AgeDays        int             `json:"age_days"`
	Cleared        bool            `json:"cleared"`
	InitWeightKg   decimal.Decimal `json:"init_weight_kg"`
	ShippedKg      decimal.Decimal `json:"shipped_kg"`
	EodWeightKg    decimal.Decimal `json:"eod_weight_kg"`
	UnitCost       decimal.Decimal `json:"unit_cost"`
	RefPrice       decimal.Decimal `json:"ref_price"` // 估值单价：近 30 日同商品成交均价，无成交取批次参考价
	Revenue        decimal.Decimal `json:"revenue"`
	PurchaseCost   decimal.Decimal `json:"purchase_cost"`
	HoldingCost    decimal.Decimal `json:"holding_cost"` // 日库租 + 电费分摊
	HandlingCost   decimal.Decimal `json:"handling_cost"`
	NetProfit      decimal.Decimal `json:"net_profit"` // 已清：实现净利；在库：按估值单价盯市的浮动净利
	MarginPct      decimal.Decimal `json:"margin_pct"`
	ShrinkKg       decimal.Decimal `json:"shrink_kg"`
	ShrinkRatePct  decimal.Decimal `json:"shrink_rate_pct"`
	ShrinkLoss     decimal.Decimal `json:"shrink_loss"`
	ShrinkAbnormal bool            `json:"shrink_abnormal"`
	CustReturnKg   decimal.Decimal `json:"cust_return_kg"`     // 客户退回（已从净发货重中扣除）
	SupReturnKg    decimal.Decimal `json:"supplier_return_kg"` // 退给供应商（不计采购成本）
	DamageKg       decimal.Decimal `json:"damage_kg"`
	DamageLoss     decimal.Decimal `json:"damage_loss"`
	BreakEvenDays  *int64          `json:"break_even_days"` // 仅在库；nil = 无持有成本无法估算
	BreakEvenAlert bool            `json:"break_even_alert"`
}

const breakEvenAlertDays = 15

func (s *ProfitService) Batches(ctx context.Context) ([]BatchProfitRow, error) {
	today := nowFrom(ctx)
	// 出库装卸费按单内各批次出库实重比例分摊到批次；入库装卸费直接挂批次
	rows, err := s.DB.Query(ctx, `
		WITH ob AS (
			SELECT ref_order_no, batch_id, -SUM(change_weight_kg) AS kg, SUM(-change_weight_kg * COALESCE(unit_sale_price,0)) AS rev
			FROM inv_ledger WHERE tx_type IN ('OUTBOUND','RETURN_IN') AND owner_id=1 GROUP BY ref_order_no, batch_id),
		rt AS (SELECT batch_id, COALESCE(SUM(change_weight_kg) FILTER (WHERE tx_type='RETURN_IN'),0) AS cust,
			COALESCE(-SUM(change_weight_kg) FILTER (WHERE tx_type='RETURN_OUT'),0) AS sup, COALESCE(-SUM(change_weight_kg) FILTER (WHERE tx_type='DAMAGE'),0) AS dmg
			FROM inv_ledger WHERE tx_type IN ('RETURN_IN','RETURN_OUT','DAMAGE') AND owner_id=1 GROUP BY batch_id),
		ob_tot AS (SELECT ref_order_no, SUM(kg) AS kg FROM ob GROUP BY ref_order_no),
		h_out AS (SELECT ob.batch_id, SUM(h.amount * ob.kg / NULLIF(t.kg,0)) AS amt
			FROM fin_handling_charge h JOIN ob ON ob.ref_order_no=h.ref_order_no JOIN ob_tot t ON t.ref_order_no=h.ref_order_no
			WHERE h.charge_type='OUTBOUND_LOAD' GROUP BY ob.batch_id),
		h_in AS (SELECT batch_id, SUM(amount) AS amt FROM fin_handling_charge WHERE batch_id IS NOT NULL GROUP BY batch_id),
		hold AS (SELECT batch_id, SUM(daily_storage_fee + daily_elec_cost_alloc) AS amt FROM dw_daily_batch_snapshot GROUP BY batch_id),
		hold7 AS (SELECT batch_id, AVG(daily_storage_fee + daily_elec_cost_alloc) AS amt FROM dw_daily_batch_snapshot
			WHERE snap_date > $1::date - 7 GROUP BY batch_id),
		px AS (SELECT sku_id, SUM(-change_weight_kg*unit_sale_price) / NULLIF(SUM(-change_weight_kg),0) AS price FROM inv_ledger
			WHERE tx_type='OUTBOUND' AND owner_id=1 AND unit_sale_price IS NOT NULL AND operated_at > $1::date - 30 GROUP BY sku_id),
		px7 AS (SELECT sku_id, SUM(-change_weight_kg*unit_sale_price) / NULLIF(SUM(-change_weight_kg),0) AS price FROM inv_ledger
			WHERE tx_type='OUTBOUND' AND owner_id=1 AND unit_sale_price IS NOT NULL AND operated_at > $1::date - 7 GROUP BY sku_id)
		SELECT ib.id, ib.batch_no, s.sku_name, ib.inbound_date, ib.exp_date, s.std_monthly_shrink_pct, ib.init_weight_kg, ib.unit_purchase_cost,
			COALESCE(px7.price, px.price, NULLIF(ib.ref_market_price,0), ib.unit_purchase_cost),
			COALESCE((SELECT SUM(kg) FROM ob WHERE ob.batch_id=ib.id),0), COALESCE((SELECT SUM(rev) FROM ob WHERE ob.batch_id=ib.id),0),
			COALESCE((SELECT SUM(weight_kg) FROM inv_balance WHERE batch_id=ib.id),0),
			NOT EXISTS (SELECT 1 FROM inv_balance WHERE batch_id=ib.id AND qty>0),
			COALESCE(hold.amt,0), COALESCE(hold7.amt,0), COALESCE(h_in.amt,0) + COALESCE(h_out.amt,0),
			COALESCE(rt.cust,0), COALESCE(rt.sup,0), COALESCE(rt.dmg,0)
		FROM inv_batch ib JOIN base_sku s ON s.id=ib.sku_id LEFT JOIN rt ON rt.batch_id=ib.id
		LEFT JOIN px ON px.sku_id=ib.sku_id LEFT JOIN px7 ON px7.sku_id=ib.sku_id LEFT JOIN hold ON hold.batch_id=ib.id LEFT JOIN hold7 ON hold7.batch_id=ib.id
		LEFT JOIN h_in ON h_in.batch_id=ib.id LEFT JOIN h_out ON h_out.batch_id=ib.id
		WHERE ib.owner_id=1 AND ib.unit_purchase_cost > 0
		ORDER BY ib.inbound_date DESC, ib.id DESC`, today)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BatchProfitRow{}
	for rows.Next() {
		var r BatchProfitRow
		var id int64
		var inD, expD time.Time
		var stdShrink, hold7 decimal.Decimal
		if err := rows.Scan(&id, &r.BatchNo, &r.SkuName, &inD, &expD, &stdShrink, &r.InitWeightKg, &r.UnitCost, &r.RefPrice,
			&r.ShippedKg, &r.Revenue, &r.EodWeightKg, &r.Cleared, &r.HoldingCost, &hold7, &r.HandlingCost, &r.CustReturnKg, &r.SupReturnKg, &r.DamageKg); err != nil {
			return nil, err
		}
		r.InboundDate, r.ExpDate = inD.Format("2006-01-02"), expD.Format("2006-01-02")
		r.AgeDays = int(today.Sub(inD).Hours() / 24)
		r.RefPrice = r.RefPrice.Round(2)
		p := domain.CalcBatchProfit(domain.BatchProfitInput{SalesRevenue: r.Revenue, InitWeightKg: r.InitWeightKg, UnitCost: r.UnitCost,
			HoldingCost: r.HoldingCost, HandlingCost: r.HandlingCost, ShippedWeightKg: r.ShippedKg, EodWeightKg: r.EodWeightKg,
			SupplierReturnKg: r.SupReturnKg, DamageKg: r.DamageKg})
		r.PurchaseCost = r.InitWeightKg.Sub(r.SupReturnKg).Mul(r.UnitCost).Round(2)
		r.DamageLoss = p.DamageLoss
		r.NetProfit = p.NetProfit
		if !r.Cleared { // 在库部分按估值单价盯市
			r.NetProfit = p.NetProfit.Add(r.EodWeightKg.Mul(r.RefPrice)).Round(2)
		}
		if r.PurchaseCost.IsPositive() {
			r.MarginPct = r.NetProfit.Div(r.PurchaseCost).Mul(decimal.NewFromInt(100)).Round(2)
		}
		r.ShrinkKg, r.ShrinkRatePct, r.ShrinkLoss = p.ShrinkKg, p.ShrinkRatePct, p.ShrinkLoss
		r.ShrinkAbnormal = r.AgeDays > 0 && domain.ShrinkageAbnormal(r.ShrinkRatePct, stdShrink.Mul(decimal.RequireFromString("1.5")), r.AgeDays)
		r.Revenue, r.HoldingCost, r.HandlingCost = r.Revenue.Round(2), r.HoldingCost.Round(2), r.HandlingCost.Round(2)
		if !r.Cleared {
			// 已持有成本按"在库部分"折算：累计持有成本 × 在库重 / 初始重
			accHolding := decimal.Zero
			if r.InitWeightKg.IsPositive() {
				accHolding = r.HoldingCost.Mul(r.EodWeightKg).Div(r.InitWeightKg)
			}
			if d, ok := domain.BreakEvenDays(r.RefPrice, r.UnitCost, r.EodWeightKg, accHolding, hold7); ok {
				r.BreakEvenDays = &d
				r.BreakEvenAlert = d <= breakEvenAlertDays
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
