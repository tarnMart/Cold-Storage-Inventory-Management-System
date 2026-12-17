// Package domain 存放零 IO 的纯业务规则，service 层负责事务与持久化。
package domain

import (
	"errors"
	"sort"
	"time"

	"github.com/shopspring/decimal"
)

var ErrInsufficientStock = errors.New("可用库存不足")

// StockRow 是参与 FEFO 配货的一行可用库存 (inv_balance + inv_batch + base_location)。
type StockRow struct {
	BalanceID    int64
	BatchID      int64
	ExpDate      time.Time
	InboundDate  time.Time
	IsPickFace   bool
	PickPriority int
	Qty          int
	LockedQty    int
	WeightKg     decimal.Decimal
	LockedWeight decimal.Decimal
}

func (r StockRow) Available() int { return r.Qty - r.LockedQty }

// AvgUnitWeight 账面平均件重：(结存重-已锁重)/(结存件-已锁件)，用于折算预占重量。
func (r StockRow) AvgUnitWeight() decimal.Decimal {
	if r.Available() <= 0 {
		return decimal.Zero
	}
	return r.WeightKg.Sub(r.LockedWeight).Div(decimal.NewFromInt(int64(r.Available())))
}

type Allocation struct {
	BalanceID int64
	BatchID   int64
	Qty       int
	WeightKg  decimal.Decimal
}

// SortFEFO 到期日升序 → 入库日升序 → 拆零拣选位优先 → 离月台近优先。
func SortFEFO(rows []StockRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if !a.ExpDate.Equal(b.ExpDate) {
			return a.ExpDate.Before(b.ExpDate)
		}
		if !a.InboundDate.Equal(b.InboundDate) {
			return a.InboundDate.Before(b.InboundDate)
		}
		if a.IsPickFace != b.IsPickFace {
			return a.IsPickFace
		}
		return a.PickPriority < b.PickPriority
	})
}

// AllocateFEFO 按 FEFO 顺序预占 qty 件；不足时整体失败（不做部分配货）。
// 某行被取尽时预占重量取该行全部剩余可用重，避免均重四舍五入留下零头。
func AllocateFEFO(rows []StockRow, qty int) ([]Allocation, error) {
	if qty <= 0 {
		return nil, errors.New("出库件数必须大于 0")
	}
	SortFEFO(rows)
	var out []Allocation
	remain := qty
	for _, r := range rows {
		if remain == 0 {
			break
		}
		avail := r.Available()
		if avail <= 0 {
			continue
		}
		take := min(avail, remain)
		var w decimal.Decimal
		if take == avail {
			w = r.WeightKg.Sub(r.LockedWeight)
		} else {
			w = r.AvgUnitWeight().Mul(decimal.NewFromInt(int64(take))).Round(3)
		}
		out = append(out, Allocation{BalanceID: r.BalanceID, BatchID: r.BatchID, Qty: take, WeightKg: w})
		remain -= take
	}
	if remain > 0 {
		return nil, ErrInsufficientStock
	}
	return out, nil
}
