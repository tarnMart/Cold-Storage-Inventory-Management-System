package service

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/domain"
)

type SnapshotService struct{ DB *pgxpool.Pool }

type snapRow struct {
	ownerID, roomID, skuID, batchID int64
	age, toExp, qty                 int
	weight, pallets                 decimal.Decimal
	mode                            string
	rate                            decimal.Decimal
	selfOp                          bool
}

// RunDaily 固化 snapDate 日终结存：件重、托数、冷藏费计提、两级电费分摊。重跑幂等（先删后写）。
// 计费口径：DAILY_WEIGHT 按批次逐日计提；包仓模式在 BuildMonthlyStatement 时按合同出账，日快照只记 0。
func (s *SnapshotService) RunDaily(ctx context.Context, snapDate time.Time) (int, error) {
	n := 0
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM dw_daily_batch_snapshot WHERE snap_date=$1`, snapDate); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT b.owner_id, l.room_id, b.sku_id, b.batch_id,
			($1::date - ib.inbound_date), (ib.exp_date - $1::date),
			SUM(b.qty)::int, SUM(b.weight_kg), COUNT(DISTINCT NULLIF(b.lpn_code,''))::numeric,
			o.billing_mode, o.unit_storage_rate, o.is_self_operated
			FROM inv_balance b JOIN base_location l ON l.id=b.location_id JOIN inv_batch ib ON ib.id=b.batch_id
			JOIN base_owner o ON o.id=b.owner_id
			WHERE b.qty > 0
			GROUP BY b.owner_id, l.room_id, b.sku_id, b.batch_id, ib.inbound_date, ib.exp_date, o.billing_mode, o.unit_storage_rate, o.is_self_operated
			ORDER BY l.room_id, b.batch_id`, snapDate)
		if err != nil {
			return err
		}
		var list []snapRow
		for rows.Next() {
			var r snapRow
			if err := rows.Scan(&r.ownerID, &r.roomID, &r.skuID, &r.batchID, &r.age, &r.toExp, &r.qty, &r.weight, &r.pallets, &r.mode, &r.rate, &r.selfOp); err != nil {
				rows.Close()
				return err
			}
			list = append(list, r)
		}
		rows.Close()

		roomCost, err := s.roomElectricity(ctx, tx, snapDate)
		if err != nil {
			return err
		}
		byRoom := map[int64][]int64{}
		weights := map[int64]map[int64]decimal.Decimal{}
		for _, r := range list {
			if weights[r.roomID] == nil {
				weights[r.roomID] = map[int64]decimal.Decimal{}
			}
			byRoom[r.roomID] = append(byRoom[r.roomID], r.batchID)
			weights[r.roomID][r.batchID] = r.weight
		}
		elec := map[[2]int64]decimal.Decimal{}
		for room, ids := range byRoom {
			for b, v := range domain.AllocateByWeight(roomCost[room], weights[room], ids) {
				elec[[2]int64{room, b}] = v
			}
		}
		for _, r := range list {
			fee := decimal.Zero
			if r.mode == "DAILY_WEIGHT" {
				fee = domain.DailyStorageFeeByWeight(r.weight, r.rate)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO dw_daily_batch_snapshot (snap_date, owner_id, room_id, sku_id, batch_id, age_days, days_to_expire,
				eod_qty, eod_weight_kg, occupied_pallets, daily_storage_fee, daily_elec_cost_alloc)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
				snapDate, r.ownerID, r.roomID, r.skuID, r.batchID, r.age, r.toExp, r.qty, r.weight, r.pallets, fee, elec[[2]int64{r.roomID, r.batchID}]); err != nil {
				return err
			}
			n++
		}
		return nil
	})
	return n, err
}

// roomElectricity 一级分摊：独立电表冷间直接取值；共用总表(room_id=0)按 容积×权重 分到其余有货冷间。
func (s *SnapshotService) roomElectricity(ctx context.Context, tx pgx.Tx, day time.Time) (map[int64]decimal.Decimal, error) {
	out := map[int64]decimal.Decimal{}
	rows, err := tx.Query(ctx, `SELECT room_id, amount FROM fin_daily_electricity WHERE bill_date=$1`, day)
	if err != nil {
		return nil, err
	}
	total := decimal.Zero
	for rows.Next() {
		var id int64
		var amt decimal.Decimal
		if err := rows.Scan(&id, &amt); err != nil {
			rows.Close()
			return nil, err
		}
		if id == 0 {
			total = amt
		} else {
			out[id] = amt
		}
	}
	rows.Close()
	if total.IsZero() {
		return out, nil
	}
	rr, err := tx.Query(ctx, `SELECT c.id, c.volume_m3, c.cost_weight_factor FROM base_cold_room c
		WHERE c.status=1 AND c.temp_zone<>'STAGING' AND c.id <> ALL($1)
		AND EXISTS (SELECT 1 FROM inv_balance b JOIN base_location l ON l.id=b.location_id WHERE l.room_id=c.id AND b.qty>0)
		ORDER BY c.id`, keys(out))
	if err != nil {
		return nil, err
	}
	var rooms []domain.RoomEnergy
	for rr.Next() {
		var r domain.RoomEnergy
		if err := rr.Scan(&r.RoomID, &r.VolumeM3, &r.WeightFactor); err != nil {
			rr.Close()
			return nil, err
		}
		rooms = append(rooms, r)
	}
	rr.Close()
	for id, v := range domain.AllocateRoomElectricity(total, rooms) {
		out[id] = v
	}
	return out, nil
}

func keys(m map[int64]decimal.Decimal) []int64 {
	ks := []int64{}
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}
