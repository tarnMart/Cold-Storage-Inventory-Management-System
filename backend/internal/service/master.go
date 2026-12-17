package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/shopspring/decimal"
	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"golang.org/x/crypto/bcrypt"
)

// MasterService 基础资料维护。所有写操作做业务校验并把唯一键冲突翻译成可读错误。
type MasterService struct {
	DB   *pgxpool.Pool
	RBAC *rbac.Store // 用户角色校验与缓存失效；为空时只校验角色存在
}

var validZones = map[string]bool{"DEEP_FREEZE": true, "FROZEN": true, "CHILLED": true, "STAGING": true}
var validBilling = map[string]bool{"DAILY_WEIGHT": true, "FIXED_PALLET": true, "FIXED_AREA": true}

func dbErr(err error, what string) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) {
		switch pe.Code {
		case "23505":
			return biz("%s编码已存在", what)
		case "23503":
			return biz("%s被引用或引用的对象不存在", what)
		case "23514":
			return biz("%s数据不合法", what)
		}
	}
	return err
}

func required(fields map[string]string) error {
	for k, v := range fields {
		if strings.TrimSpace(v) == "" {
			return biz("%s不能为空", k)
		}
	}
	return nil
}

// ---------- 冷间 ----------

type RoomReq struct {
	ID               int64           `json:"id"`
	RoomCode         string          `json:"room_code"`
	RoomName         string          `json:"room_name"`
	TempZone         string          `json:"temp_zone"`
	MinTempC         decimal.Decimal `json:"min_temp_c"`
	MaxTempC         decimal.Decimal `json:"max_temp_c"`
	VolumeM3         decimal.Decimal `json:"volume_m3"`
	MaxPallets       int             `json:"max_pallets"`
	CostWeightFactor decimal.Decimal `json:"cost_weight_factor"`
	Status           int             `json:"status"`
	// 温控告警参数：为空/0 取默认（容差 1℃、持续 15 分钟、开门 10 分钟）
	AlarmToleranceC *decimal.Decimal `json:"alarm_tolerance_c"`
	AlarmSustainMin int              `json:"alarm_sustain_min"`
	DoorAlarmMin    int              `json:"door_alarm_min"`
}

func (s *MasterService) SaveRoom(ctx context.Context, r RoomReq) (map[string]any, error) {
	if err := required(map[string]string{"冷间编码": r.RoomCode, "冷间名称": r.RoomName}); err != nil {
		return nil, err
	}
	if !validZones[r.TempZone] {
		return nil, biz("温区非法")
	}
	if r.MinTempC.GreaterThan(r.MaxTempC) {
		return nil, biz("最低温度不能高于最高温度")
	}
	if !r.VolumeM3.IsPositive() || !r.CostWeightFactor.IsPositive() || r.MaxPallets < 0 {
		return nil, biz("容积与能耗权重须大于 0，托位数不能为负")
	}
	if r.Status == 0 {
		r.Status = 1
	}
	if r.AlarmToleranceC == nil {
		one := decimal.NewFromInt(1)
		r.AlarmToleranceC = &one
	}
	if r.AlarmSustainMin == 0 {
		r.AlarmSustainMin = 15
	}
	if r.DoorAlarmMin == 0 {
		r.DoorAlarmMin = 10
	}
	if r.AlarmToleranceC.IsNegative() || r.AlarmToleranceC.GreaterThan(decimal.NewFromInt(10)) || r.AlarmSustainMin < 1 || r.AlarmSustainMin > 240 || r.DoorAlarmMin < 1 || r.DoorAlarmMin > 240 {
		return nil, biz("告警容差须为 0~10℃，持续时长与开门时长须为 1~240 分钟")
	}
	var err error
	if r.ID == 0 {
		err = s.DB.QueryRow(ctx, `INSERT INTO base_cold_room (room_code, room_name, temp_zone, min_temp_c, max_temp_c, volume_m3, max_pallets, cost_weight_factor, status,
			alarm_tolerance_c, alarm_sustain_min, door_alarm_min)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING id`, r.RoomCode, r.RoomName, r.TempZone, r.MinTempC, r.MaxTempC, r.VolumeM3, r.MaxPallets, r.CostWeightFactor, r.Status,
			r.AlarmToleranceC, r.AlarmSustainMin, r.DoorAlarmMin).Scan(&r.ID)
	} else {
		// 有在库货时禁止改温区，避免已上架货物温区失配
		var stocked bool
		if err = s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inv_balance b JOIN base_location l ON l.id=b.location_id
			WHERE l.room_id=$1 AND b.qty>0) AND (SELECT temp_zone FROM base_cold_room WHERE id=$1) <> $2`, r.ID, r.TempZone).Scan(&stocked); err != nil {
			return nil, err
		}
		if stocked {
			return nil, biz("冷间内有在库货物，不能修改温区")
		}
		_, err = s.DB.Exec(ctx, `UPDATE base_cold_room SET room_code=$2, room_name=$3, temp_zone=$4, min_temp_c=$5, max_temp_c=$6, volume_m3=$7,
			max_pallets=$8, cost_weight_factor=$9, status=$10, alarm_tolerance_c=$11, alarm_sustain_min=$12, door_alarm_min=$13 WHERE id=$1`,
			r.ID, r.RoomCode, r.RoomName, r.TempZone, r.MinTempC, r.MaxTempC, r.VolumeM3, r.MaxPallets, r.CostWeightFactor, r.Status, r.AlarmToleranceC, r.AlarmSustainMin, r.DoorAlarmMin)
	}
	if err != nil {
		return nil, dbErr(err, "冷间")
	}
	return map[string]any{"id": r.ID}, nil
}

// ---------- 库位 ----------

type LocationReq struct {
	ID           int64           `json:"id"`
	RoomID       int64           `json:"room_id"`
	LocCode      string          `json:"loc_code"`
	LocType      string          `json:"loc_type"`
	AisleNo      string          `json:"aisle_no"`
	RackNo       string          `json:"rack_no"`
	LevelNo      int             `json:"level_no"`
	PickPriority int             `json:"pick_priority"`
	MaxWeightKg  decimal.Decimal `json:"max_weight_kg"`
	IsLocked     bool            `json:"is_locked"`
}

func (s *MasterService) SaveLocation(ctx context.Context, r LocationReq) (map[string]any, error) {
	if err := required(map[string]string{"库位码": r.LocCode}); err != nil {
		return nil, err
	}
	if r.LocType == "" {
		r.LocType = "STORAGE"
	}
	if r.LevelNo <= 0 {
		r.LevelNo = 1
	}
	if r.MaxWeightKg.IsZero() {
		r.MaxWeightKg = decimal.NewFromInt(1500)
	}
	var err error
	if r.ID == 0 {
		err = s.DB.QueryRow(ctx, `INSERT INTO base_location (room_id, loc_code, loc_type, aisle_no, rack_no, level_no, pick_priority, max_weight_kg, is_locked)
			VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9) RETURNING id`, r.RoomID, r.LocCode, r.LocType, r.AisleNo, r.RackNo, r.LevelNo, r.PickPriority, r.MaxWeightKg, r.IsLocked).Scan(&r.ID)
	} else {
		_, err = s.DB.Exec(ctx, `UPDATE base_location SET loc_code=$2, loc_type=$3, aisle_no=NULLIF($4,''), rack_no=NULLIF($5,''), level_no=$6,
			pick_priority=$7, max_weight_kg=$8, is_locked=$9 WHERE id=$1`, r.ID, r.LocCode, r.LocType, r.AisleNo, r.RackNo, r.LevelNo, r.PickPriority, r.MaxWeightKg, r.IsLocked)
	}
	if err != nil {
		return nil, dbErr(err, "库位")
	}
	return map[string]any{"id": r.ID}, nil
}

// GenerateLocsReq 库位批量生成：{前缀}-A{巷道}-R{排}-L{层}，拣货优先级按巷道→排递增（越靠前越近月台），首层可设为拆零位。
type GenerateLocsReq struct {
	RoomID         int64  `json:"room_id"`
	Prefix         string `json:"prefix"`
	Aisles         int    `json:"aisles"`
	Racks          int    `json:"racks"`
	Levels         int    `json:"levels"`
	PickFaceLevel1 bool   `json:"pick_face_level1"`
	DryRun         bool   `json:"dry_run"`
}

const maxGenerate = 5000

func (s *MasterService) GenerateLocations(ctx context.Context, r GenerateLocsReq) (map[string]any, error) {
	if r.Aisles <= 0 || r.Racks <= 0 || r.Levels <= 0 {
		return nil, biz("巷道/排/层数必须大于 0")
	}
	n := r.Aisles * r.Racks * r.Levels
	if n > maxGenerate {
		return nil, biz("一次最多生成 %d 个库位（当前 %d）", maxGenerate, n)
	}
	prefix := strings.TrimSpace(r.Prefix)
	if prefix == "" {
		if err := s.DB.QueryRow(ctx, `SELECT room_code FROM base_cold_room WHERE id=$1`, r.RoomID).Scan(&prefix); err != nil {
			return nil, biz("冷间不存在")
		}
	}
	type loc struct {
		code, typ, aisle, rack string
		level, prio, x, y      int
	}
	locs := make([]loc, 0, n)
	for a := 1; a <= r.Aisles; a++ {
		for k := 1; k <= r.Racks; k++ {
			for l := 1; l <= r.Levels; l++ {
				typ := "STORAGE"
				if r.PickFaceLevel1 && l == 1 {
					typ = "PICK_FACE"
				}
				locs = append(locs, loc{
					code: fmt.Sprintf("%s-A%02d-R%02d-L%02d", prefix, a, k, l), typ: typ,
					aisle: fmt.Sprintf("A%02d", a), rack: fmt.Sprintf("R%02d", k), level: l,
					prio: a*100 + k*10 + l, x: k - 1, y: a - 1,
				})
			}
		}
	}
	sample := []string{}
	for i, l := range locs {
		if i < 3 || i == len(locs)-1 {
			sample = append(sample, l.code)
		}
	}
	if r.DryRun {
		return map[string]any{"count": n, "sample": sample}, nil
	}
	created := 0
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM base_cold_room WHERE id=$1)`, r.RoomID).Scan(&exists); err != nil || !exists {
			return biz("冷间不存在")
		}
		for _, l := range locs {
			tag, err := tx.Exec(ctx, `INSERT INTO base_location (room_id, loc_code, loc_type, aisle_no, rack_no, level_no, pick_priority, svg_grid_x, svg_grid_y)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (loc_code) DO NOTHING`, r.RoomID, l.code, l.typ, l.aisle, l.rack, l.level, l.prio, l.x, l.y)
			if err != nil {
				return err
			}
			created += int(tag.RowsAffected())
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"count": n, "created": created, "skipped": n - created, "sample": sample}, nil
}

// ---------- 商品 ----------

type SkuReq struct {
	ID                  int64           `json:"id"`
	OwnerID             int64           `json:"owner_id"`
	SkuCode             string          `json:"sku_code"`
	SkuName             string          `json:"sku_name"`
	CategoryCode        string          `json:"category_code"`
	ReqTempZone         string          `json:"req_temp_zone"`
	UomQty              string          `json:"uom_qty"`
	IsCatchWeight       bool            `json:"is_catch_weight"`
	StdUnitWeightKg     decimal.Decimal `json:"std_unit_weight_kg"`
	TareWeightKg        decimal.Decimal `json:"tare_weight_kg"`
	WeightTolerancePct  decimal.Decimal `json:"weight_tolerance_pct"`
	StdMonthlyShrinkPct decimal.Decimal `json:"std_monthly_shrink_pct"`
	ShelfLifeDays       int             `json:"shelf_life_days"`
	WarnDaysBeforeExp   int             `json:"warn_days_before_exp"`
	Status              int             `json:"status"`
}

func (s *MasterService) SaveSku(ctx context.Context, r SkuReq) (map[string]any, error) {
	if err := required(map[string]string{"商品编码": r.SkuCode, "商品名称": r.SkuName, "品类": r.CategoryCode}); err != nil {
		return nil, err
	}
	if !validZones[r.ReqTempZone] || r.ReqTempZone == "STAGING" {
		return nil, biz("存储温区非法")
	}
	if !r.StdUnitWeightKg.IsPositive() || r.TareWeightKg.IsNegative() || r.ShelfLifeDays <= 0 || !r.WeightTolerancePct.IsPositive() {
		return nil, biz("标准件重、保质期、浮动阈值须大于 0，皮重不能为负")
	}
	if r.UomQty == "" {
		r.UomQty = "件"
	}
	if r.WarnDaysBeforeExp <= 0 {
		r.WarnDaysBeforeExp = 30
	}
	if r.StdMonthlyShrinkPct.IsZero() {
		r.StdMonthlyShrinkPct = decimal.RequireFromString("0.3")
	}
	if r.Status == 0 {
		r.Status = 1
	}
	var err error
	if r.ID == 0 {
		err = s.DB.QueryRow(ctx, `INSERT INTO base_sku (owner_id, sku_code, sku_name, category_code, req_temp_zone, uom_qty, is_catch_weight,
			std_unit_weight_kg, tare_weight_kg, weight_tolerance_pct, std_monthly_shrink_pct, shelf_life_days, warn_days_before_exp, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14) RETURNING id`,
			r.OwnerID, r.SkuCode, r.SkuName, r.CategoryCode, r.ReqTempZone, r.UomQty, r.IsCatchWeight, r.StdUnitWeightKg, r.TareWeightKg,
			r.WeightTolerancePct, r.StdMonthlyShrinkPct, r.ShelfLifeDays, r.WarnDaysBeforeExp, r.Status).Scan(&r.ID)
	} else {
		var stocked bool
		if err = s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inv_balance WHERE sku_id=$1 AND qty>0)
			AND ((SELECT req_temp_zone FROM base_sku WHERE id=$1) <> $2 OR (SELECT owner_id FROM base_sku WHERE id=$1) <> $3)`, r.ID, r.ReqTempZone, r.OwnerID).Scan(&stocked); err != nil {
			return nil, err
		}
		if stocked {
			return nil, biz("商品有在库库存，不能修改货主或温区")
		}
		_, err = s.DB.Exec(ctx, `UPDATE base_sku SET owner_id=$2, sku_code=$3, sku_name=$4, category_code=$5, req_temp_zone=$6, uom_qty=$7, is_catch_weight=$8,
			std_unit_weight_kg=$9, tare_weight_kg=$10, weight_tolerance_pct=$11, std_monthly_shrink_pct=$12, shelf_life_days=$13, warn_days_before_exp=$14, status=$15 WHERE id=$1`,
			r.ID, r.OwnerID, r.SkuCode, r.SkuName, r.CategoryCode, r.ReqTempZone, r.UomQty, r.IsCatchWeight, r.StdUnitWeightKg, r.TareWeightKg,
			r.WeightTolerancePct, r.StdMonthlyShrinkPct, r.ShelfLifeDays, r.WarnDaysBeforeExp, r.Status)
	}
	if err != nil {
		return nil, dbErr(err, "商品")
	}
	return map[string]any{"id": r.ID}, nil
}

// ---------- 货主与计费合同 ----------

type OwnerReq struct {
	ID                   int64           `json:"id"`
	OwnerCode            string          `json:"owner_code"`
	OwnerName            string          `json:"owner_name"`
	IsSelfOperated       bool            `json:"is_self_operated"`
	BillingMode          string          `json:"billing_mode"`
	UnitStorageRate      decimal.Decimal `json:"unit_storage_rate"`
	ContractPallets      int             `json:"contract_pallets"`
	MinChargeDays        int             `json:"min_charge_days"`
	InboundHandlingRate  decimal.Decimal `json:"inbound_handling_rate"`
	OutboundHandlingRate decimal.Decimal `json:"outbound_handling_rate"`
	ContactPhone         string          `json:"contact_phone"`
	Status               int             `json:"status"`
}

func (s *MasterService) SaveOwner(ctx context.Context, r OwnerReq) (map[string]any, error) {
	if err := required(map[string]string{"货主编码": r.OwnerCode, "货主名称": r.OwnerName}); err != nil {
		return nil, err
	}
	if !validBilling[r.BillingMode] {
		return nil, biz("计费方式非法")
	}
	if r.UnitStorageRate.IsNegative() || r.InboundHandlingRate.IsNegative() || r.OutboundHandlingRate.IsNegative() || r.ContractPallets < 0 {
		return nil, biz("费率与包仓托数不能为负")
	}
	if r.BillingMode == "FIXED_PALLET" && r.ContractPallets <= 0 {
		return nil, biz("包托计费必须填写包仓托数")
	}
	if r.MinChargeDays <= 0 {
		r.MinChargeDays = 1
	}
	if r.Status == 0 {
		r.Status = 1
	}
	if r.ID == 1 && !r.IsSelfOperated {
		return nil, biz("内置自营货主不能改为代管")
	}
	var err error
	if r.ID == 0 {
		err = s.DB.QueryRow(ctx, `INSERT INTO base_owner (owner_code, owner_name, is_self_operated, billing_mode, unit_storage_rate, contract_pallets,
			min_charge_days, inbound_handling_rate, outbound_handling_rate, contact_phone, status)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULLIF($10,''),$11) RETURNING id`, r.OwnerCode, r.OwnerName, r.IsSelfOperated, r.BillingMode, r.UnitStorageRate,
			r.ContractPallets, r.MinChargeDays, r.InboundHandlingRate, r.OutboundHandlingRate, r.ContactPhone, r.Status).Scan(&r.ID)
	} else {
		_, err = s.DB.Exec(ctx, `UPDATE base_owner SET owner_code=$2, owner_name=$3, is_self_operated=$4, billing_mode=$5, unit_storage_rate=$6, contract_pallets=$7,
			min_charge_days=$8, inbound_handling_rate=$9, outbound_handling_rate=$10, contact_phone=NULLIF($11,''), status=$12 WHERE id=$1`,
			r.ID, r.OwnerCode, r.OwnerName, r.IsSelfOperated, r.BillingMode, r.UnitStorageRate, r.ContractPallets, r.MinChargeDays,
			r.InboundHandlingRate, r.OutboundHandlingRate, r.ContactPhone, r.Status)
	}
	if err != nil {
		return nil, dbErr(err, "货主")
	}
	return map[string]any{"id": r.ID}, nil
}

// ---------- 用户 ----------

type UserReq struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
	Role        string `json:"role"`
	Password    string `json:"password"` // 新建必填；编辑时非空则重置
	Status      int    `json:"status"`
}

func (s *MasterService) SaveUser(ctx context.Context, actorID int64, r UserReq) (map[string]any, error) {
	if err := required(map[string]string{"账号": r.Username, "姓名": r.DisplayName}); err != nil {
		return nil, err
	}
	if r.Status == 0 {
		r.Status = 1
	}
	var roleAdmin bool
	if err := s.DB.QueryRow(ctx, `SELECT is_admin FROM sys_role WHERE code=$1`, r.Role).Scan(&roleAdmin); err != nil {
		return nil, biz("角色不存在")
	}
	var actorRole, curRole string
	_ = s.DB.QueryRow(ctx, `SELECT role FROM sys_user WHERE id=$1`, actorID).Scan(&actorRole)
	if r.ID != 0 {
		_ = s.DB.QueryRow(ctx, `SELECT role FROM sys_user WHERE id=$1`, r.ID).Scan(&curRole)
	}
	if r.ID == actorID && (r.Status != 1 || r.Role != curRole) {
		return nil, biz("不能停用自己或修改自己的角色")
	}
	if s.RBAC != nil && !s.RBAC.IsAdmin(actorRole) {
		// 防越权：非管理员不能把人设为（或改动）权限超过自己的角色
		for _, role := range []string{r.Role, curRole} {
			if role == "" {
				continue
			}
			if s.RBAC.IsAdmin(role) {
				return nil, biz("只有超级管理员可以分配或调整超级管理员账号")
			}
			for _, p := range s.RBAC.Perms(role) {
				if !s.RBAC.Has(actorRole, p) {
					return nil, biz("角色「%s」含有你没有的权限（%s），不能分配", s.RBAC.RoleName(role), permLabel(p))
				}
			}
		}
	}
	if r.ID != 0 && (r.Status != 1 || !roleAdmin) {
		// 至少保留一个启用的超级管理员
		var others int
		if err := s.DB.QueryRow(ctx, `SELECT COUNT(*) FROM sys_user u JOIN sys_role ro ON ro.code=u.role WHERE ro.is_admin AND u.status=1 AND u.id<>$1`, r.ID).Scan(&others); err != nil {
			return nil, err
		}
		var wasAdmin bool
		_ = s.DB.QueryRow(ctx, `SELECT ro.is_admin FROM sys_user u JOIN sys_role ro ON ro.code=u.role WHERE u.id=$1 AND u.status=1`, r.ID).Scan(&wasAdmin)
		if wasAdmin && others == 0 {
			return nil, biz("这是最后一个启用的超级管理员，不能停用或降级")
		}
	}
	if r.Password != "" && len(r.Password) < 8 {
		return nil, biz("密码至少 8 位")
	}
	var hash []byte
	if r.Password != "" {
		var err error
		if hash, err = bcrypt.GenerateFromPassword([]byte(r.Password), bcrypt.DefaultCost); err != nil {
			return nil, err
		}
	}
	var err error
	if r.ID == 0 {
		if hash == nil {
			return nil, biz("新建用户必须设置密码")
		}
		err = s.DB.QueryRow(ctx, `INSERT INTO sys_user (username, display_name, password_hash, role, status) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
			r.Username, r.DisplayName, string(hash), r.Role, r.Status).Scan(&r.ID)
	} else {
		var tag pgconn.CommandTag
		tag, err = s.DB.Exec(ctx, `UPDATE sys_user SET username=$2, display_name=$3, role=$4, status=$5,
			password_hash=COALESCE(NULLIF($6,''), password_hash) WHERE id=$1`, r.ID, r.Username, r.DisplayName, r.Role, r.Status, string(hash))
		if err == nil && tag.RowsAffected() == 0 {
			return nil, biz("用户不存在")
		}
	}
	if err != nil {
		return nil, dbErr(err, "账号")
	}
	if s.RBAC != nil {
		s.RBAC.InvalidateUser(r.ID)
	}
	return map[string]any{"id": r.ID}, nil
}
