package domain

import (
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

func d(s string) decimal.Decimal { return decimal.RequireFromString(s) }
func day(s string) time.Time     { t, _ := time.Parse("2006-01-02", s); return t }

func TestAllocateFEFOOrderAndRemainder(t *testing.T) {
	rows := []StockRow{
		{BalanceID: 1, ExpDate: day("2027-06-01"), InboundDate: day("2026-06-01"), Qty: 80, WeightKg: d("2000")},
		{BalanceID: 2, ExpDate: day("2027-03-01"), InboundDate: day("2026-03-01"), Qty: 60, WeightKg: d("1500.30")},
		{BalanceID: 3, ExpDate: day("2027-03-01"), InboundDate: day("2026-03-01"), Qty: 10, WeightKg: d("250"), IsPickFace: true},
	}
	got, err := AllocateFEFO(rows, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].BalanceID != 3 || got[1].BalanceID != 2 || got[2].BalanceID != 1 {
		t.Fatalf("FEFO 顺序错误: %+v", got)
	}
	if !got[1].WeightKg.Equal(d("1500.30")) || got[2].Qty != 30 || !got[2].WeightKg.Equal(d("750")) {
		t.Fatalf("预占重量错误: %+v", got)
	}
	if _, err := AllocateFEFO(rows, 151); err != ErrInsufficientStock {
		t.Fatal("应库存不足")
	}
}

func TestApplyShipmentTailShrinkage(t *testing.T) {
	// 文档示例：整批 100 件售罄，实重 2486.50，账面残余 +4.20 kg → 自动干耗核销
	s := BalanceState{Qty: 100, LockedQty: 100, WeightKg: d("2490.70"), LockedWeight: d("2490.70")}
	r, err := ApplyShipment(s, 100, d("2490.70"), 100, d("2486.50"))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Deltas) != 2 || r.Deltas[1].TxType != TxShrinkageAuto || !r.Deltas[1].ChangeWeight.Equal(d("-4.20")) {
		t.Fatalf("尾箱干耗流水错误: %+v", r.Deltas)
	}
	if r.After.Qty != 0 || !r.After.WeightKg.IsZero() || r.After.LockedQty != 0 {
		t.Fatalf("应全部清零: %+v", r.After)
	}
}

func TestApplyShipmentWeightGainOnClear(t *testing.T) {
	s := BalanceState{Qty: 10, LockedQty: 10, WeightKg: d("250"), LockedWeight: d("250")}
	r, err := ApplyShipment(s, 10, d("250"), 10, d("251.5"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Deltas[0].TxType != TxShrinkageAuto || !r.Deltas[0].ChangeWeight.Equal(d("1.5")) {
		t.Fatalf("增重应先补平: %+v", r.Deltas)
	}
}

func TestApplyShipmentPartialOverweightRejected(t *testing.T) {
	s := BalanceState{Qty: 10, LockedQty: 5, WeightKg: d("250"), LockedWeight: d("125")}
	if _, err := ApplyShipment(s, 5, d("125"), 5, d("260")); err == nil {
		t.Fatal("部分出库实重超账面应拒绝")
	}
	r, err := ApplyShipment(s, 5, d("125"), 5, d("126"))
	if err != nil || r.After.Qty != 5 || !r.After.WeightKg.Equal(d("124")) || !r.After.LockedWeight.IsZero() {
		t.Fatalf("部分出库错误: %+v %v", r.After, err)
	}
}

func TestToleranceAndNetWeight(t *testing.T) {
	net := NetWeight(d("1300"), 50, d("0.5"), d("25"))
	if !net.Equal(d("1250")) {
		t.Fatal(net)
	}
	if ExceedsTolerance(d("1250"), 50, d("25"), d("5")) {
		t.Fatal("0% 偏差不应预警")
	}
	if !ExceedsTolerance(d("1320"), 50, d("25"), d("5")) {
		t.Fatal("5.6% 偏差应预警")
	}
}

func TestZone(t *testing.T) {
	if CheckZone(ZoneFrozen, ZoneChilled) == nil {
		t.Fatal("冻品进保鲜库应阻断")
	}
	if CheckZone(ZoneFrozen, ZoneDeepFreeze) != nil {
		t.Fatal("冻品进深冷可以")
	}
	if CheckZone(ZoneChilled, ZoneFrozen) == nil {
		t.Fatal("保鲜品进冷冻应阻断")
	}
	if !CenterTempAlarm(ZoneFrozen, -10) || CenterTempAlarm(ZoneFrozen, -15) {
		t.Fatal("中心温度质检错误")
	}
}

func TestBilling(t *testing.T) {
	if !DailyStorageFeeByWeight(d("12500"), d("3.5")).Equal(d("43.75")) {
		t.Fatal("零租计费错误")
	}
	if !MinChargeTopUp(6, 15, d("10")).Equal(d("90")) || !MinChargeTopUp(20, 15, d("10")).IsZero() {
		t.Fatal("最低起租补差错误")
	}
	fee := FixedPalletDailyFee(d("3000"), 30, 50, d("55"), d("4"))
	if !fee.Equal(d("120")) {
		t.Fatal("包仓超仓错误", fee)
	}
}

func TestElectricityAllocationSumsExactly(t *testing.T) {
	rooms := []RoomEnergy{{1, d("1000"), d("1.5")}, {2, d("800"), d("1.2")}, {3, d("600"), d("0.7")}}
	got := AllocateRoomElectricity(d("3333.33"), rooms)
	sum := got[1].Add(got[2]).Add(got[3])
	if !sum.Equal(d("3333.33")) {
		t.Fatal("一级分摊合计不等于总额", sum)
	}
	b := AllocateByWeight(got[1], map[int64]decimal.Decimal{10: d("3000"), 11: d("1000")}, []int64{10, 11})
	if !b[10].Add(b[11]).Equal(got[1]) {
		t.Fatal("二级分摊合计错误")
	}
}

func TestProfitAndBreakEven(t *testing.T) {
	p := CalcBatchProfit(BatchProfitInput{
		SalesRevenue: d("80000"), InitWeightKg: d("2500"), UnitCost: d("28"),
		HoldingCost: d("1200"), HandlingCost: d("150"), ShippedWeightKg: d("2486.5"),
	})
	if !p.NetProfit.Equal(d("8650")) || !p.ShrinkKg.Equal(d("13.5")) || !p.ShrinkLoss.Equal(d("378")) {
		t.Fatalf("%+v", p)
	}
	// 退给供应商 100kg 不计采购成本；报损 20kg 单列不算干耗：干耗 = 2500 − 100 − 2366.5 − 20 = 13.5
	p = CalcBatchProfit(BatchProfitInput{
		SalesRevenue: d("76000"), InitWeightKg: d("2500"), UnitCost: d("28"), HoldingCost: d("1200"), HandlingCost: d("150"),
		ShippedWeightKg: d("2366.5"), SupplierReturnKg: d("100"), DamageKg: d("20"),
	})
	if !p.NetProfit.Equal(d("7450")) || !p.ShrinkKg.Equal(d("13.5")) || !p.DamageLoss.Equal(d("560")) {
		t.Fatalf("退货与报损: %+v", p)
	}
	days, ok := BreakEvenDays(d("30"), d("28"), d("2500"), d("3000"), d("100"))
	if !ok || days != 20 {
		t.Fatal(days)
	}
	if days, _ := BreakEvenDays(d("27"), d("28"), d("2500"), d("0"), d("100")); days != 0 {
		t.Fatal("已亏损应返回 0")
	}
	if !ShrinkageAbnormal(d("0.5"), d("0.3"), 30) || ShrinkageAbnormal(d("0.5"), d("0.3"), 60) {
		t.Fatal("干耗异常判定错误")
	}
}

func TestStatementRules(t *testing.T) {
	// 10 天计提 40 元，最低 15 天 → 补 5 天 × 4 = 20
	if v := MinChargeTopUpFor(ClearedBatch{ChargedDays: 10, ChargedFee: d("40")}, 15, d("4")); !v.Equal(d("20")) {
		t.Fatal(v)
	}
	// 当天进当天出：2.5 吨 × 4 元 × 15 天 = 150
	if v := MinChargeTopUpFor(ClearedBatch{InitWeightKg: d("2500")}, 15, d("4")); !v.Equal(d("150")) {
		t.Fatal(v)
	}
	if v := MinChargeTopUpFor(ClearedBatch{ChargedDays: 20, ChargedFee: d("80")}, 15, d("4")); !v.IsZero() {
		t.Fatal(v)
	}
	// 包 50 托、月托价 30、30 天；两天分别 55、48 托 → 5 × 1 = 5
	if v := PalletOverflowFee([]decimal.Decimal{d("55"), d("48")}, 50, d("30"), 30); !v.Equal(d("5")) {
		t.Fatal(v)
	}
}
