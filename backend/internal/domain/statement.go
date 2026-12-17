package domain

import "github.com/shopspring/decimal"

// ClearedBatch 本期出清批次：用于最低起租天数补差。
type ClearedBatch struct {
	BatchID      int64
	ChargedDays  int             // 历史累计计费天数（日终快照天数）
	ChargedFee   decimal.Decimal // 历史累计已计提冷藏费
	InitWeightKg decimal.Decimal
}

// MinChargeTopUpFor 出清批次补差：基数优先取历史日均已计提费；当天进当天出(0 天)按 初始吨位×单价。
// 口径：补差只在批次出清当月的对账单上收取一次。
func MinChargeTopUpFor(b ClearedBatch, minDays int, ratePerTonDay decimal.Decimal) decimal.Decimal {
	if b.ChargedDays >= minDays {
		return decimal.Zero
	}
	basis := b.InitWeightKg.Div(thousand).Mul(ratePerTonDay)
	if b.ChargedDays > 0 {
		basis = b.ChargedFee.Div(decimal.NewFromInt(int64(b.ChargedDays)))
	}
	return MinChargeTopUp(b.ChargedDays, minDays, basis).Round(2)
}

// PalletOverflowFee 包托超仓：每日超出包仓托数的部分 × (月托单价/当月天数)。
func PalletOverflowFee(dailyPallets []decimal.Decimal, contractPallets int, ratePerPalletMonth decimal.Decimal, daysInMonth int) decimal.Decimal {
	daily := ratePerPalletMonth.Div(decimal.NewFromInt(int64(daysInMonth)))
	total := decimal.Zero
	limit := decimal.NewFromInt(int64(contractPallets))
	for _, p := range dailyPallets {
		if p.GreaterThan(limit) {
			total = total.Add(p.Sub(limit).Mul(daily))
		}
	}
	return total.Round(2)
}
