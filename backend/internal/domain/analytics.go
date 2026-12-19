package domain

import "github.com/shopspring/decimal"

type RoomEnergy struct {
	RoomID       int64
	VolumeM3     decimal.Decimal
	WeightFactor decimal.Decimal
}

// AllocateRoomElectricity 一级分摊：总表电费按 容积×温区权重 分到各运行冷间。
// 最后一个冷间取差额，保证分摊合计与总额一分不差。
func AllocateRoomElectricity(total decimal.Decimal, rooms []RoomEnergy) map[int64]decimal.Decimal {
	out := map[int64]decimal.Decimal{}
	sum := decimal.Zero
	for _, r := range rooms {
		sum = sum.Add(r.VolumeM3.Mul(r.WeightFactor))
	}
	if sum.IsZero() {
		return out
	}
	allocated := decimal.Zero
	for i, r := range rooms {
		var v decimal.Decimal
		if i == len(rooms)-1 {
			v = total.Sub(allocated)
		} else {
			v = total.Mul(r.VolumeM3.Mul(r.WeightFactor)).Div(sum).Round(4)
		}
		out[r.RoomID] = v
		allocated = allocated.Add(v)
	}
	return out
}

// AllocateByWeight 二级分摊：冷间电费按批次日终实重占比分到批次 (key=batchID)。
func AllocateByWeight(roomCost decimal.Decimal, weights map[int64]decimal.Decimal, order []int64) map[int64]decimal.Decimal {
	out := map[int64]decimal.Decimal{}
	sum := decimal.Zero
	for _, id := range order {
		sum = sum.Add(weights[id])
	}
	if sum.IsZero() {
		return out
	}
	allocated := decimal.Zero
	for i, id := range order {
		var v decimal.Decimal
		if i == len(order)-1 {
			v = roomCost.Sub(allocated)
		} else {
			v = roomCost.Mul(weights[id]).Div(sum).Round(4)
		}
		out[id] = v
		allocated = allocated.Add(v)
	}
	return out
}

type BatchProfitInput struct {
	SalesRevenue     decimal.Decimal // Σ 出库实重×销售单价
	InitWeightKg     decimal.Decimal
	UnitCost         decimal.Decimal // 元/kg
	HoldingCost      decimal.Decimal // Σ 日库租 + 电费分摊
	HandlingCost     decimal.Decimal
	ShippedWeightKg  decimal.Decimal // 净发货重 = 出库 − 客户退回
	EodWeightKg      decimal.Decimal
	SupplierReturnKg decimal.Decimal // 退给供应商（不计采购成本）
	DamageKg         decimal.Decimal // 报损（单列，不计入干耗）
}

type BatchProfit struct {
	NetProfit     decimal.Decimal
	ShrinkKg      decimal.Decimal
	ShrinkLoss    decimal.Decimal // 干耗隐性折损金额（仅展示，不重复扣）
	ShrinkRatePct decimal.Decimal
	DamageLoss    decimal.Decimal // 报损金额（仅展示，已含在净利里）
}

func CalcBatchProfit(in BatchProfitInput) BatchProfit {
	bought := in.InitWeightKg.Sub(in.SupplierReturnKg)
	net := in.SalesRevenue.Sub(bought.Mul(in.UnitCost)).Sub(in.HoldingCost).Sub(in.HandlingCost)
	shrink := bought.Sub(in.ShippedWeightKg).Sub(in.EodWeightKg).Sub(in.DamageKg)
	rate := decimal.Zero
	if in.InitWeightKg.IsPositive() {
		rate = shrink.Div(in.InitWeightKg).Mul(decimal.NewFromInt(100)).Round(3)
	}
	return BatchProfit{NetProfit: net.Round(2), ShrinkKg: shrink, ShrinkLoss: shrink.Mul(in.UnitCost).Round(2), ShrinkRatePct: rate,
		DamageLoss: in.DamageKg.Mul(in.UnitCost).Round(2)}
}

// BreakEvenDays 压货跌破保本线剩余天数。
// ok=false 表示日均持有成本为 0，无法估算；已亏损时返回 0（立即预警），不返回负数。
func BreakEvenDays(marketPrice, unitCost, eodWeightKg, accumulatedHolding, avgDailyHolding7d decimal.Decimal) (days int64, ok bool) {
	if !avgDailyHolding7d.IsPositive() {
		return 0, false
	}
	margin := marketPrice.Sub(unitCost).Mul(eodWeightKg).Sub(accumulatedHolding)
	if !margin.IsPositive() {
		return 0, true
	}
	return margin.Div(avgDailyHolding7d).Floor().IntPart(), true
}

// ShrinkageAbnormal 实际干耗率 > 月标准干耗率 × 库龄/30 即异常。
func ShrinkageAbnormal(actualPct, stdMonthlyPct decimal.Decimal, ageDays int) bool {
	limit := stdMonthlyPct.Mul(decimal.NewFromInt(int64(ageDays))).Div(decimal.NewFromInt(30))
	return actualPct.GreaterThan(limit)
}
