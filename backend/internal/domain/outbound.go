package domain

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// BalanceState 是一行 inv_balance 的件重状态。
type BalanceState struct {
	Qty          int
	LockedQty    int
	WeightKg     decimal.Decimal
	LockedWeight decimal.Decimal
}

// LedgerDelta 对应一笔 inv_ledger 流水的变动部分。
type LedgerDelta struct {
	TxType       string
	ChangeQty    int
	ChangeWeight decimal.Decimal
}

const (
	TxInbound       = "INBOUND"
	TxInitInventory = "INIT_INVENTORY"
	TxOutbound      = "OUTBOUND"
	TxShrinkageAuto = "SHRINKAGE_AUTO"
)

// ShipResult 出库硬扣结果：按顺序写入的流水 + 扣减后状态。
type ShipResult struct {
	Deltas []LedgerDelta
	After  BalanceState
}

// ApplyShipment 出库硬扣：释放预占并按过磅实重扣减。
//
// 尾箱规则：
//   - 扣后 qty=0 且账面有残余重量 → 追加 SHRINKAGE_AUTO 负流水清零（自然干耗）。
//   - 扣后 qty=0 但实重大于账面重量（挂冰/吸潮增重）→ 先追加 SHRINKAGE_AUTO 正流水补平，再出库。
//   - 扣后 qty>0 但实重已超过账面重量 → 拒绝，提示复磅（否则会出现"有件数无重量"）。
func ApplyShipment(s BalanceState, lockedQty int, lockedWeight decimal.Decimal, shipQty int, shipWeight decimal.Decimal) (ShipResult, error) {
	if shipQty <= 0 || !shipWeight.IsPositive() {
		return ShipResult{}, errors.New("出库件数与实重必须大于 0")
	}
	if shipQty > s.Qty {
		return ShipResult{}, fmt.Errorf("出库件数 %d 超过结存 %d", shipQty, s.Qty)
	}
	if lockedQty > s.LockedQty {
		return ShipResult{}, errors.New("预占件数与库存锁定不一致")
	}
	after := BalanceState{
		Qty:          s.Qty - shipQty,
		LockedQty:    s.LockedQty - lockedQty,
		LockedWeight: decimal.Max(decimal.Zero, s.LockedWeight.Sub(lockedWeight)),
	}
	var deltas []LedgerDelta
	remainW := s.WeightKg.Sub(shipWeight)

	if after.Qty == 0 {
		if remainW.IsNegative() {
			deltas = append(deltas, LedgerDelta{TxShrinkageAuto, 0, remainW.Neg()})
		}
		deltas = append(deltas, LedgerDelta{TxOutbound, -shipQty, shipWeight.Neg()})
		if remainW.IsPositive() {
			deltas = append(deltas, LedgerDelta{TxShrinkageAuto, 0, remainW.Neg()})
		}
		after.WeightKg = decimal.Zero
		after.LockedWeight = decimal.Zero
	} else {
		if !remainW.IsPositive() {
			return ShipResult{}, fmt.Errorf("实重 %s kg 超过账面结存 %s kg 且仍有 %d 件在库，请复磅", shipWeight, s.WeightKg, after.Qty)
		}
		deltas = append(deltas, LedgerDelta{TxOutbound, -shipQty, shipWeight.Neg()})
		after.WeightKg = remainW
		if after.LockedQty == 0 {
			after.LockedWeight = decimal.Zero
		}
		after.LockedWeight = decimal.Min(after.LockedWeight, after.WeightKg)
	}
	return ShipResult{Deltas: deltas, After: after}, nil
}

// WeightDeviationPct 实测均重相对标准件重偏差百分比。
func WeightDeviationPct(netWeight decimal.Decimal, qty int, stdUnitWeight decimal.Decimal) decimal.Decimal {
	if qty <= 0 || stdUnitWeight.IsZero() {
		return decimal.Zero
	}
	avg := netWeight.Div(decimal.NewFromInt(int64(qty)))
	return avg.Sub(stdUnitWeight).Div(stdUnitWeight).Mul(decimal.NewFromInt(100)).Round(2)
}

// ExceedsTolerance 偏差绝对值是否超过阈值（超过则前端标橙）。
func ExceedsTolerance(netWeight decimal.Decimal, qty int, stdUnitWeight, tolerancePct decimal.Decimal) bool {
	return WeightDeviationPct(netWeight, qty, stdUnitWeight).Abs().GreaterThan(tolerancePct)
}

// NetWeight 毛重 - 托盘皮重 - 件数×单件皮重。
func NetWeight(gross decimal.Decimal, qty int, unitTare, palletTare decimal.Decimal) decimal.Decimal {
	return gross.Sub(palletTare).Sub(unitTare.Mul(decimal.NewFromInt(int64(qty))))
}
