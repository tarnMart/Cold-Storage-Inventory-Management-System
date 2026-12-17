package domain

import "github.com/shopspring/decimal"

var thousand = decimal.NewFromInt(1000)

// DailyStorageFeeByWeight 零租按日按吨：结存kg/1000 × 元/吨·天。
func DailyStorageFeeByWeight(eodWeightKg, ratePerTonDay decimal.Decimal) decimal.Decimal {
	return eodWeightKg.Div(thousand).Mul(ratePerTonDay).Round(4)
}

// FixedPalletDailyFee 包托：月租/当月天数为日基础租金；超出包仓上限的托数按零租托单价叠加。
func FixedPalletDailyFee(monthlyFee decimal.Decimal, daysInMonth, contractPallets int, actualPallets, overflowRatePerPalletDay decimal.Decimal) decimal.Decimal {
	base := monthlyFee.Div(decimal.NewFromInt(int64(daysInMonth)))
	over := actualPallets.Sub(decimal.NewFromInt(int64(contractPallets)))
	if over.IsPositive() {
		base = base.Add(over.Mul(overflowRatePerPalletDay))
	}
	return base.Round(4)
}

// MinChargeTopUp 最低起租天数补差：批次出清时实际计费天数不足 minDays，
// 按出清前最后计费基数补齐 (minDays - chargedDays) 天。
func MinChargeTopUp(chargedDays, minDays int, dailyFeeBasis decimal.Decimal) decimal.Decimal {
	if chargedDays >= minDays {
		return decimal.Zero
	}
	return dailyFeeBasis.Mul(decimal.NewFromInt(int64(minDays - chargedDays))).Round(4)
}

// HandlingFee 装卸费：吨数 × 元/吨，金额保留 2 位。
func HandlingFee(weightKg, ratePerTon decimal.Decimal) decimal.Decimal {
	return weightKg.Div(thousand).Mul(ratePerTon).Round(2)
}
