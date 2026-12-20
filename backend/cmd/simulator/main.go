// simulator 全链路仿真：在一个独立数据库里构建中型冷库，按"业务时钟"逐日跑入库、FEFO 出库过磅、取消、移库、盘点、
// 电费与日终快照、月结出账，最后做对账校验（流水 ⇄ 余额、锁定 ⇄ 未完成出库单、账单合计 ⇄ 明细、电费分摊 ⇄ 账单）。
//
//	go run ./cmd/simulator -db postgres://.../wms_sim -reset -days 75
//
// -reset 会 DROP SCHEMA public 重建，只能指向专用仿真库。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/shopspring/decimal"

	"github.com/tarnMart/cold-chain-wms/backend/internal/config"
	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

var (
	dbURL   = flag.String("db", "", "仿真数据库连接串（必填）")
	reset   = flag.Bool("reset", false, "清空并重建仿真库（必须显式指定）")
	days    = flag.Int("days", 75, "仿真天数")
	endStr  = flag.String("end", "", "最后一个仿真日 YYYY-MM-DD，默认今天")
	seed    = flag.Uint64("seed", 42, "随机种子（同种子结果可复现）")
	migDir  = flag.String("migrations", "migrations", "迁移脚本目录")
	tzName  = flag.String("tz", "Asia/Shanghai", "园区时区")
	verbose = flag.Bool("v", false, "打印每日明细")
	collCfg = flag.String("collector-config", "", "输出 iot-collector -simulate 用的设备配置（含令牌）")
)

type skuInfo struct {
	id               int64
	code, name, zone string
	owner            int64
	std, tare        float64
	shrinkMonthPct   float64
	shelf            int
	cost, price      float64 // 自营：元/kg
}

type sim struct {
	ctx      context.Context
	db       *pgxpool.Pool
	rnd      *rand.Rand
	at       time.Time // 业务时钟
	inv      *service.InventoryService
	ms       *service.MasterService
	snap     *service.SnapshotService
	bill     *service.BillingService
	skus     []skuInfo
	ops      struct{ careful, careless int64 }
	stats    map[string]float64
	endDay   time.Time
	startDay time.Time
	iot      *iotRig
	pur      *purRig
	warns    []string
}

func main() {
	flag.Parse()
	if *dbURL == "" || !*reset {
		log.Fatal("必须指定 -db 和 -reset（会清空该库，切勿指向生产库）")
	}
	loc, err := time.LoadLocation(*tzName)
	if err != nil {
		log.Fatal(err)
	}
	end := time.Now().In(loc)
	if *endStr != "" {
		if end, err = time.ParseInLocation("2006-01-02", *endStr, loc); err != nil {
			log.Fatal(err)
		}
	}
	end = time.Date(end.Year(), end.Month(), end.Day(), 0, 0, 0, 0, loc)
	start := end.AddDate(0, 0, -(*days - 1))

	bg := context.Background()
	db, err := config.NewPool(bg, *dbURL, *tzName)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	store := rbac.NewStore(db)
	s := &sim{db: db, rnd: rand.New(rand.NewPCG(*seed, *seed^0x9e3779b97f4a7c15)), stats: map[string]float64{},
		inv: &service.InventoryService{DB: db, RBAC: store}, ms: &service.MasterService{DB: db, RBAC: store},
		snap: &service.SnapshotService{DB: db}, bill: &service.BillingService{DB: db}}
	s.endDay = end
	s.startDay = start
	s.at = start.Add(5 * time.Hour)
	s.ctx = service.WithClock(bg, func() time.Time { return s.at })

	must(s.resetDB(bg))
	must(store.Reload(bg))
	must(s.buildMaster())
	s.setupPurchase(store)
	s.setupSales(store)
	s.setupIoT(start)
	log.Printf("仿真 %s → %s（%d 天），种子 %d", start.Format("2006-01-02"), end.Format("2006-01-02"), *days, *seed)

	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		s.runDay(d, d.Sub(start).Hours()/24)
	}
	s.issueStatements(start, end)
	s.iotAcks()
	if *collCfg != "" {
		defer s.writeCollectorConfig(*collCfg)
	}
	ok := s.reconcile(start, end)
	s.report(start, end)
	if !ok {
		os.Exit(1)
	}
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// ---------------- 建库 ----------------

func (s *sim) resetDB(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(*migDir, "*.up.sql"))
	sort.Strings(files)
	files = append(files, filepath.Join(*migDir, "seed", "demo_seed.sql"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(ctx, string(b)); err != nil {
			return fmt.Errorf("%s: %w", f, err)
		}
	}
	return nil
}

func d(v float64) decimal.Decimal { return decimal.NewFromFloat(v) }
func ds(v string) decimal.Decimal { return decimal.RequireFromString(v) }

func (s *sim) buildMaster() error {
	ctx := s.ctx
	// 冷间：种子里已有 CR-F01(冷冻)、CR-C01(保鲜)；再加深冷与第二冷冻间
	if _, err := s.ms.SaveRoom(ctx, service.RoomReq{ID: 1, RoomCode: "CR-F01", RoomName: "1号冷冻间", TempZone: "FROZEN", MinTempC: d(-20), MaxTempC: d(-16), VolumeM3: d(1200), MaxPallets: 160, CostWeightFactor: d(1.2)}); err != nil {
		return err
	}
	if _, err := s.ms.SaveRoom(ctx, service.RoomReq{ID: 2, RoomCode: "CR-C01", RoomName: "1号保鲜间", TempZone: "CHILLED", MinTempC: d(0), MaxTempC: d(4), VolumeM3: d(600), MaxPallets: 48, CostWeightFactor: d(0.7)}); err != nil {
		return err
	}
	rd, err := s.ms.SaveRoom(ctx, service.RoomReq{RoomCode: "CR-D01", RoomName: "1号深冷间", TempZone: "DEEP_FREEZE", MinTempC: d(-28), MaxTempC: d(-22), VolumeM3: d(800), MaxPallets: 96, CostWeightFactor: d(1.5)})
	if err != nil {
		return err
	}
	rf2, err := s.ms.SaveRoom(ctx, service.RoomReq{RoomCode: "CR-F02", RoomName: "2号冷冻间", TempZone: "FROZEN", MinTempC: d(-20), MaxTempC: d(-16), VolumeM3: d(1500), MaxPallets: 192, CostWeightFactor: d(1.2)})
	if err != nil {
		return err
	}
	for _, g := range []service.GenerateLocsReq{
		{RoomID: 1, Prefix: "F01", Aisles: 4, Racks: 10, Levels: 4, PickFaceLevel1: true},
		{RoomID: 2, Prefix: "C01", Aisles: 2, Racks: 8, Levels: 3, PickFaceLevel1: true},
		{RoomID: rd["id"].(int64), Prefix: "D01", Aisles: 3, Racks: 8, Levels: 4, PickFaceLevel1: true},
		{RoomID: rf2["id"].(int64), Prefix: "F02", Aisles: 4, Racks: 12, Levels: 4, PickFaceLevel1: true},
	} {
		if _, err := s.ms.GenerateLocations(ctx, g); err != nil {
			return err
		}
	}

	// 货主：自营(1)、海联水产(2, 零租 4 元/吨·天 最低 15 天)、鲜丰冻品(包 40 托 45 元/托·月)、绿野果蔬(包面积 18000/月)
	if _, err := s.ms.SaveOwner(ctx, service.OwnerReq{ID: 2, OwnerCode: "C001", OwnerName: "海联水产（代管）", BillingMode: "DAILY_WEIGHT", UnitStorageRate: d(4), MinChargeDays: 15, InboundHandlingRate: d(10), OutboundHandlingRate: d(10), ContactPhone: "0759-2233001"}); err != nil {
		return err
	}
	o3, err := s.ms.SaveOwner(ctx, service.OwnerReq{OwnerCode: "C002", OwnerName: "鲜丰冻品（包仓）", BillingMode: "FIXED_PALLET", UnitStorageRate: d(45), ContractPallets: 40, MinChargeDays: 1, InboundHandlingRate: d(12), OutboundHandlingRate: d(12), ContactPhone: "020-88776655"})
	if err != nil {
		return err
	}
	o4, err := s.ms.SaveOwner(ctx, service.OwnerReq{OwnerCode: "C003", OwnerName: "绿野果蔬（包面积）", BillingMode: "FIXED_AREA", UnitStorageRate: d(18000), MinChargeDays: 1, InboundHandlingRate: d(8), OutboundHandlingRate: d(8), ContactPhone: "0755-66554433"})
	if err != nil {
		return err
	}
	own3, own4 := o3["id"].(int64), o4["id"].(int64)

	type spec struct {
		owner                 int64
		code, name, cat, zone string
		std, tare, shrink     float64
		shelf, warn           int
		cost, price           float64
	}
	specs := []spec{
		{1, "BEEF-BRISKET", "冻牛腩 25kg/件", "FROZEN_MEAT", "FROZEN", 25, 0.5, 0.30, 365, 30, 38, 46},
		{1, "PORK-BELLY", "冻五花肉 20kg/件", "FROZEN_MEAT", "FROZEN", 20, 0.4, 0.35, 270, 30, 22, 27.5},
		{1, "CHICKEN-WING", "冻鸡中翅 10kg/件", "POULTRY", "FROZEN", 10, 0.2, 0.40, 365, 30, 26, 31},
		{1, "TUNA-LOIN", "超低温金枪鱼柳 15kg/件", "SEAFOOD", "DEEP_FREEZE", 15, 0.3, 0.20, 540, 45, 85, 108},
		{1, "APPLE-FUJI", "富士苹果 20kg/箱", "PRODUCE", "CHILLED", 20, 1.0, 1.20, 120, 20, 6.5, 8.8},
		{2, "SHRIMP-L", "冻南美白虾 10kg/件", "SEAFOOD", "FROZEN", 10, 0.3, 0.35, 540, 30, 0, 0},
		{2, "SQUID-T", "冻鱿鱼筒 12kg/件", "SEAFOOD", "FROZEN", 12, 0.3, 0.40, 365, 30, 0, 0},
		{2, "SALMON-F", "冰鲜三文鱼柳 18kg/件", "SEAFOOD", "DEEP_FREEZE", 18, 0.4, 0.25, 365, 30, 0, 0},
		{own3, "DUMPLING-P", "速冻猪肉水饺 10kg/件", "OTHER", "FROZEN", 10, 0.5, 0.20, 365, 30, 0, 0},
		{own3, "BEEF-ROLL", "肥牛卷 15kg/件", "FROZEN_MEAT", "FROZEN", 15, 0.3, 0.30, 365, 30, 0, 0},
		{own4, "ORANGE-NV", "脐橙 15kg/箱", "PRODUCE", "CHILLED", 15, 0.8, 1.50, 75, 15, 0, 0},
		{own4, "BROCCOLI", "西兰花 10kg/筐", "PRODUCE", "CHILLED", 10, 0.6, 2.50, 30, 7, 0, 0},
	}
	for _, sp := range specs {
		var id int64
		err := s.db.QueryRow(ctx, `SELECT id FROM base_sku WHERE sku_code=$1`, sp.code).Scan(&id)
		r, err2 := s.ms.SaveSku(ctx, service.SkuReq{ID: map[bool]int64{true: id}[err == nil], OwnerID: sp.owner, SkuCode: sp.code, SkuName: sp.name, CategoryCode: sp.cat,
			ReqTempZone: sp.zone, IsCatchWeight: true, StdUnitWeightKg: d(sp.std), TareWeightKg: d(sp.tare), WeightTolerancePct: d(5),
			StdMonthlyShrinkPct: d(sp.shrink), ShelfLifeDays: sp.shelf, WarnDaysBeforeExp: sp.warn})
		if err2 != nil {
			return fmt.Errorf("%s: %w", sp.code, err2)
		}
		s.skus = append(s.skus, skuInfo{id: r["id"].(int64), code: sp.code, name: sp.name, zone: sp.zone, owner: sp.owner, std: sp.std, tare: sp.tare,
			shrinkMonthPct: sp.shrink, shelf: sp.shelf, cost: sp.cost, price: sp.price})
	}

	// 人员：dock1(种子, 规范) + 老张(习惯手输改磅) + 库管 + 财务
	u, err := s.ms.SaveUser(ctx, 1, service.UserReq{Username: "dock2", DisplayName: "磅房-老张", Role: "DOCK_CLERK", Password: "admin123"})
	if err != nil {
		return err
	}
	s.ops.careful, s.ops.careless = 2, u["id"].(int64)
	for _, x := range []service.UserReq{{Username: "keeper1", DisplayName: "库管-老李", Role: "KEEPER", Password: "admin123"},
		{Username: "finance1", DisplayName: "财务-小陈", Role: "FINANCE", Password: "admin123"}} {
		if _, err := s.ms.SaveUser(ctx, 1, x); err != nil {
			return err
		}
	}
	return nil
}

// ---------------- 每日作业 ----------------

func (s *sim) norm(mu, sd float64) float64 { return mu + sd*s.rnd.NormFloat64() }
func (s *sim) pick(n int) int              { return s.rnd.IntN(n) }
func (s *sim) chance(p float64) bool       { return s.rnd.Float64() < p }
func r3(v float64) string                  { return decimal.NewFromFloat(v).Round(3).String() }
func r1(v float64) string                  { return decimal.NewFromFloat(v).Round(1).String() }

var customers = []string{"张记餐饮", "粤海酒楼", "鲜到家超市", "城东批发 3 号档", "好邻居生鲜", "学校食堂配送中心", "火锅连锁·总仓", "华南冷链分销"}
var manualReasons = []string{"地磅抖动复称", "托盘挂冰，人工扣减", "仪表通讯中断", "司机要求按随货单重量"}

func (s *sim) operator() (int64, float64) {
	if s.chance(0.35) {
		return s.ops.careless, 0.18
	}
	return s.ops.careful, 0.02
}

func (s *sim) runDay(day time.Time, n float64) {
	s.at = day.Add(4*time.Hour + 30*time.Minute)
	ramp := math.Min(1, 0.4+n/20) // 前 3 周出库逐步爬坡，先把库存建起来
	trucks := 2 + s.pick(4)
	for i := 0; i < trucks; i++ {
		s.at = s.at.Add(time.Duration(10+s.pick(30)) * time.Minute)
		s.inbound(day)
	}
	orders := int(math.Round(float64(2+s.pick(5)) * ramp))
	s.at = day.Add(4 * time.Hour)
	for i := 0; i < orders; i++ {
		s.at = s.at.Add(time.Duration(8+s.pick(25)) * time.Minute)
		s.outbound(day)
	}
	s.at = day.Add(14 * time.Hour)
	for i := 0; i < 1+s.pick(3); i++ {
		s.move()
	}
	if day.Weekday() == time.Sunday {
		s.at = day.Add(15 * time.Hour)
		s.cycleCount()
	}
	s.closeStalePOs(day)
	s.closeStaleSOs(day)
	s.salesReturns(day)
	s.purchaseReturns(day)
	s.settleAccounts(day)
	s.electricityAndSnapshot(day)
	if *verbose {
		log.Printf("%s 入库 %d 车 出库 %d 单", day.Format("01-02"), trucks, orders)
	}
}

func (s *sim) freeLocations(zone string, n int) []int64 {
	rows, err := s.db.Query(s.ctx, `SELECT l.id FROM base_location l JOIN base_cold_room c ON c.id=l.room_id
		WHERE NOT l.is_locked AND l.loc_type<>'STAGING'
		  AND CASE $1 WHEN 'CHILLED' THEN c.temp_zone='CHILLED' WHEN 'DEEP_FREEZE' THEN c.temp_zone='DEEP_FREEZE' ELSE c.temp_zone IN ('FROZEN','DEEP_FREEZE') END
		  AND NOT EXISTS (SELECT 1 FROM inv_balance b WHERE b.location_id=l.id AND b.qty>0)
		ORDER BY (c.temp_zone=$1) DESC, l.pick_priority + ('x'||substr(md5(l.id::text||$3),1,4))::bit(16)::int % 40, l.id LIMIT $2`, zone, n, s.salt())
	if err != nil {
		log.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		ids = append(ids, id)
	}
	return ids
}

func (s *sim) inbound(day time.Time) {
	sk := s.skus[s.pick(len(s.skus))]
	if s.chance(0.05) { // 包仓客户旺季集中到货，偶发超出包仓托数
		for _, x := range s.skus {
			if x.code == "DUMPLING-P" {
				sk = x
			}
		}
	}
	pallets := 2 + s.pick(5)
	locs := s.freeLocations(sk.zone, pallets)
	if len(locs) < pallets {
		s.stats["库满拒收车次"]++
		return
	}
	op, manualP := s.operator()
	prod := day.AddDate(0, 0, -(1 + s.pick(20)))
	if s.chance(0.04) { // 少量临期货（进口/尾货），用于驱动临期预警
		prod = day.AddDate(0, 0, -(sk.shelf - 15 - s.pick(10)))
	}
	center := s.norm(-18.5, 1.2)
	if sk.zone == "CHILLED" {
		center = s.norm(3, 1)
	} else if sk.zone == "DEEP_FREEZE" {
		center = s.norm(-24, 1.5)
	}
	warm := sk.zone != "CHILLED" && s.chance(0.04)
	if warm {
		center = -9 - s.rnd.Float64()*2
		s.stats["中心温度超标(主管授权)"]++
	}
	var lines []service.InboundLine
	for _, loc := range locs {
		qty := 40 + s.pick(21)
		net := 0.0
		for k := 0; k < qty; k++ {
			net += sk.std * (1 + s.norm(0, 0.012))
		}
		gross := net + float64(qty)*sk.tare + 25
		if s.chance(0.03) { // 点数错误：系统录入件数与实际差 3~4 件 → 均重超差标橙
			qty += []int{-4, -3, 3, 4}[s.pick(4)]
		}
		ln := service.InboundLine{LocationID: loc, Qty: qty, GrossKg: ds(r1(gross)), PalletTareKg: d(25), WeightSource: "SCALE_AUTO"}
		if s.chance(manualP) {
			raw := ds(r1(gross))
			ln.RawScaleKg = &raw
			ln.GrossKg = ds(r1(gross + s.norm(-8, 6)))
			ln.WeightSource, ln.ManualReason = "MANUAL_INPUT", manualReasons[s.pick(len(manualReasons))]
		}
		lines = append(lines, ln)
	}
	r := service.InboundReq{OwnerID: sk.owner, SkuID: sk.id, OrderNo: fmt.Sprintf("IN%s-%03d", day.Format("0102"), int(s.stats["入库车次"])+1),
		SupplierName: "仿真供应商", ProdDate: prod.Format("2006-01-02"), CarriageTempC: s.norm(-15, 2), CargoCenterTempC: math.Round(center*10) / 10,
		UnitPurchaseCost: d(sk.cost), SupervisorApproved: warm, Lines: lines}
	if sk.cost > 0 { // 自营：关联采购单，单价以采购单为准
		r.POLineID, r.Lines = s.poLineFor(sk, r.Lines, day)
		r.SupplierName = ""
	}
	if warm {
		r.ApproverUsername, r.ApproverPassword = "boss", "admin123" // 磅房无超温授权权限，老板现场授权
	}
	resp, err := s.inv.ReceivePutaway(s.ctx, op, r)
	if err != nil {
		s.warn("入库失败 %s %s: %v", day.Format("01-02"), sk.code, err)
		return
	}
	s.stats["入库车次"]++
	s.stats["入库托数"] += float64(len(resp.Lines))
	for _, l := range resp.Lines {
		w, _ := l.NetKg.Float64()
		s.stats["入库kg"] += w
		if l.OutOfTolerane {
			s.stats["入库超差托数"]++
		}
	}
}

type availRow struct {
	sku   skuInfo
	avail int
}

func (s *sim) outbound(day time.Time) {
	rows, err := s.db.Query(s.ctx, `SELECT sku_id, SUM(qty-locked_qty)::int FROM inv_balance WHERE qty>locked_qty AND inv_status='AVAILABLE' GROUP BY sku_id`)
	if err != nil {
		log.Fatal(err)
	}
	avail := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		_ = rows.Scan(&id, &n)
		avail[id] = n
	}
	rows.Close()
	var cands []availRow
	for _, sk := range s.skus {
		if avail[sk.id] >= 20 {
			cands = append(cands, availRow{sk, avail[sk.id]})
		}
	}
	if len(cands) == 0 {
		return
	}
	c := cands[s.pick(len(cands))]
	// 出库节奏：每单取该商品可用量的 5%~25%，平均周转约 3~4 周
	qty := int(float64(c.avail) * (0.05 + 0.2*s.rnd.Float64()))
	qty = max(10, min(qty, 220))
	var price *decimal.Decimal
	if c.sku.price > 0 {
		unit := c.sku.price
		if c.sku.code == "CHICKEN-WING" && s.endDay.Sub(day) < 21*24*time.Hour {
			unit = c.sku.cost * 0.97 // 行情下跌：近 3 周鸡翅成交价跌破采购成本 → 压货保本预警
		}
		p := d(unit * (0.95 + 0.1*s.rnd.Float64())).Round(2)
		price = &p
	}
	op, manualP := s.operator()
	req := service.AllocateReq{OwnerID: c.sku.owner, CustomerName: customers[s.pick(len(customers))],
		VehiclePlate: fmt.Sprintf("粤%c·%05d", 'A'+rune(s.pick(20)), s.pick(100000)), Items: []service.AllocateItem{{SkuID: c.sku.id, Qty: qty, UnitSalePrice: price}}}
	if price != nil { // 自营：按销售单配货，客户与售价以订单为准
		req.SONo, req.Items[0].Qty = s.soFor(c.sku, qty, *price, day)
		req.CustomerName, req.Items[0].UnitSalePrice = "", nil
		if req.SONo == "" { // 超信用额度未批，今天不发
			return
		}
	}
	alloc, err := s.inv.AllocateFEFO(s.ctx, req)
	if err != nil {
		s.warn("配货失败 %s: %v", c.sku.code, err)
		return
	}
	s.stats["出库单"]++
	if s.chance(0.03) {
		if _, err := s.inv.CancelOrder(s.ctx, service.CancelReq{OrderNo: alloc.OrderNo}); err != nil {
			s.warn("取消失败: %v", err)
		}
		s.stats["取消出库单"]++
		return
	}
	s.at = s.at.Add(time.Duration(15+s.pick(20)) * time.Minute) // 叉车拣货到月台
	var lines []service.WeighShipLine
	for _, p := range alloc.Picks {
		var inDate time.Time
		_ = s.db.QueryRow(s.ctx, `SELECT inbound_date FROM inv_batch WHERE batch_no=$1`, p.BatchNo).Scan(&inDate)
		age := day.Sub(inDate).Hours() / 24
		shipQty := p.Qty
		if shipQty > 5 && s.chance(0.02) {
			shipQty -= 1 + s.pick(2) // 少量缺件（实发少于预占，差额释放回可用）
			s.stats["缺件托数"]++
		}
		est, _ := p.EstWeightKg.Float64()
		// 自然干耗：按品类月干耗率随库龄折算，叠加 ±0.3% 过磅波动
		shrink := c.sku.shrinkMonthPct / 100 * age / 30 * math.Max(0.3, s.norm(1, 0.3))
		net := est / float64(p.Qty) * float64(shipQty) * (1 - shrink) * (1 + s.norm(0, 0.003))
		ln := service.WeighShipLine{AllocationID: p.AllocationID, ScannedLpn: p.LpnCode, Qty: shipQty, NetKg: ds(r3(net)), WeightSource: "SCALE_AUTO"}
		if s.chance(manualP) {
			raw := ds(r3(net))
			ln.RawScaleKg = &raw
			ln.NetKg = ds(r3(net * (1 + s.norm(0.004, 0.004))))
			ln.WeightSource, ln.ManualReason = "MANUAL_INPUT", manualReasons[s.pick(len(manualReasons))]
		}
		lines = append(lines, ln)
	}
	resp, err := s.inv.WeighShip(s.ctx, op, service.WeighShipReq{OrderNo: alloc.OrderNo, Lines: lines})
	var be *service.BizError
	if errors.As(err, &be) && strings.Contains(be.Msg, "复磅") {
		for i := range lines { // 复磅：按账面估重 99% 重新称
			lines[i].NetKg = lines[i].NetKg.Mul(d(0.99)).Round(3)
		}
		s.stats["复磅"]++
		resp, err = s.inv.WeighShip(s.ctx, op, service.WeighShipReq{OrderNo: alloc.OrderNo, Lines: lines})
	}
	if err != nil {
		s.warn("过磅出库失败 %s: %v", alloc.OrderNo, err)
		_, _ = s.inv.CancelOrder(s.ctx, service.CancelReq{OrderNo: alloc.OrderNo})
		return
	}
	w, _ := resp.TotalNetKg.Float64()
	sh, _ := resp.AutoShrinkageKg.Float64()
	rev, _ := resp.ReceivableAmt.Float64()
	s.stats["出库托数"] += float64(len(lines))
	s.stats["出库kg"] += w
	s.stats["尾箱干耗kg"] += sh
	s.stats["自营销售额"] += rev
}

func (s *sim) randomPallet() (id int64, zone string, ok bool) {
	err := s.db.QueryRow(s.ctx, `SELECT b.id, s.req_temp_zone FROM inv_balance b JOIN base_sku s ON s.id=b.sku_id
		WHERE b.qty>0 AND b.locked_qty=0 ORDER BY md5(b.id::text||$1), b.id LIMIT 1`, s.salt()).Scan(&id, &zone)
	return id, zone, err == nil
}

func (s *sim) move() {
	id, zone, ok := s.randomPallet()
	if !ok {
		return
	}
	locs := s.freeLocations(zone, 1)
	if len(locs) == 0 {
		return
	}
	if _, err := s.inv.Move(s.ctx, 4, service.MoveReq{BalanceID: id, ToLocationID: locs[0], Remark: "仿真：腾挪/合托"}); err != nil {
		s.warn("移库失败: %v", err)
		return
	}
	s.stats["移库托数"]++
}

func (s *sim) cycleCount() {
	for i := 0; i < 6; i++ {
		id, _, ok := s.randomPallet()
		if !ok {
			return
		}
		var qty int
		var w decimal.Decimal
		_ = s.db.QueryRow(s.ctx, `SELECT qty, weight_kg FROM inv_balance WHERE id=$1`, id).Scan(&qty, &w)
		cq := qty
		if s.chance(0.12) && qty > 1 {
			cq-- // 少一件（破损/串货）
		}
		wf, _ := w.Float64()
		cw := wf * float64(cq) / float64(qty) * (1 - 0.004*s.rnd.Float64())
		_, err := s.inv.CycleAdjust(s.ctx, 4, service.AdjustReq{BalanceID: id, CountedQty: cq, CountedWeight: ds(r3(cw)), Reason: "仿真：周日动态盲盘"})
		var be *service.BizError
		if err != nil && !(errors.As(err, &be) && strings.Contains(be.Msg, "无需调整")) {
			s.warn("盘点失败: %v", err)
			continue
		}
		s.stats["盘点托数"]++
	}
}

func (s *sim) electricityAndSnapshot(day time.Time) {
	// 电费来自智能电表读数（峰谷分时），先出当日读数再结算，最后固化快照
	s.iotDay(day)
	res, err := s.iot.svc.BuildDailyElectricity(s.ctx, day)
	if err != nil {
		log.Fatalf("电表电费 %s: %v", day.Format("01-02"), err)
	}
	for _, r := range res {
		a, _ := r.Amount.Float64()
		s.stats["电费"] += a
		k, _ := r.Kwh.Float64()
		s.stats["电量"] += k
		s.stats["换表"] += float64(r.Resets)
	}
	if _, err := s.snap.RunDaily(s.ctx, day); err != nil {
		log.Fatalf("快照 %s: %v", day.Format("01-02"), err)
	}
}

func (s *sim) issueStatements(start, end time.Time) {
	var owners []int64
	rows, _ := s.db.Query(s.ctx, `SELECT id FROM base_owner WHERE NOT is_self_operated ORDER BY id`)
	for rows.Next() {
		var id int64
		_ = rows.Scan(&id)
		owners = append(owners, id)
	}
	rows.Close()
	for m := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, start.Location()); m.AddDate(0, 1, 0).Before(end.AddDate(0, 0, 1)); m = m.AddDate(0, 1, 0) {
		for i, o := range owners {
			s.at = m.AddDate(0, 1, 1).Add(10*time.Hour + time.Duration(i)*7*time.Minute) // 次月 2 日逐个出账
			st, err := s.bill.Issue(s.ctx, 1, service.StatementReq{OwnerID: o, Period: m.Format("2006-01")})
			if err != nil {
				s.warn("出账失败 %d %s: %v", o, m.Format("2006-01"), err)
				continue
			}
			t, _ := st.Total.Float64()
			s.stats["已出账单"]++
			s.stats["账单金额"] += t
			s.collect(st, end)
		}
	}
}

// salt 由种子随机流生成，替代 SQL random()，保证同一种子结果可复现
func (s *sim) salt() string { return fmt.Sprintf("%x", s.rnd.Uint64()) }

// collect 模拟回款：出账后 3~25 天陆续到账；约 1/4 只回一部分、约 1/6 一直未付（形成逾期）
func (s *sim) collect(st *service.Statement, end time.Time) {
	issued := st.Issued.IssuedAt
	roll := s.rnd.Float64()
	if roll < 0.17 {
		s.stats["未回款账单"]++
		return
	}
	payDay := issued.AddDate(0, 0, 3+s.pick(23))
	if payDay.After(end) {
		s.stats["未到回款日账单"]++
		return
	}
	amt := st.Total
	if roll < 0.42 {
		amt = st.Total.Mul(d(0.4 + 0.4*s.rnd.Float64())).Round(2) // 部分回款
	}
	if !amt.IsPositive() {
		return
	}
	s.at = payDay.Add(15 * time.Hour)
	if _, err := s.bill.Receive(s.ctx, 5, service.ReceiptReq{StatementNo: st.Issued.StatementNo, Amount: amt,
		Method: []string{"BANK", "BANK", "WECHAT", "ALIPAY"}[s.pick(4)], ReceivedOn: payDay.Format("2006-01-02"), Remark: "仿真回款"}); err != nil {
		s.warn("收款失败: %v", err)
		return
	}
	a, _ := amt.Float64()
	s.stats["已回款"] += a
}

func (s *sim) warn(f string, a ...any) { s.warns = append(s.warns, fmt.Sprintf(f, a...)) }

// ---------------- 对账校验 ----------------

type check struct {
	name string
	sql  string // 返回违规行数
}

func (s *sim) reconcile(start, end time.Time) bool {
	ctx := s.ctx
	checks := []check{
		{"流水累计 ⇄ 托盘余额（件数、重量）", `SELECT COUNT(*) FROM (
			SELECT b.batch_id, b.lpn_code, b.qty, b.weight_kg, COALESCE(SUM(l.change_qty),0) q, COALESCE(SUM(l.change_weight_kg),0) w
			FROM inv_balance b LEFT JOIN inv_ledger l ON l.batch_id=b.batch_id AND l.lpn_code=b.lpn_code
			GROUP BY b.id) x WHERE q<>qty OR w<>weight_kg`},
		{"流水链 before+change=after", `SELECT COUNT(*) FROM inv_ledger WHERE before_qty+change_qty<>after_qty OR before_weight_kg+change_weight_kg<>after_weight_kg`},
		{"0 件必为 0 重（尾箱干耗平账）", `SELECT COUNT(*) FROM inv_balance WHERE qty=0 AND (weight_kg<>0 OR locked_qty<>0 OR locked_weight_kg<>0)`},
		{"锁定件数 ⇄ 未完成出库单预占", `SELECT COUNT(*) FROM inv_balance b WHERE b.locked_qty <> COALESCE((SELECT SUM(a.locked_qty) FROM ob_allocation a JOIN ob_order o ON o.id=a.order_id
			WHERE a.balance_id=b.id AND o.status='ALLOCATED' AND NOT a.shipped),0)`},
		{"已出库单的预占全部过磅", `SELECT COUNT(*) FROM ob_allocation a JOIN ob_order o ON o.id=a.order_id WHERE o.status='SHIPPED' AND NOT a.shipped`},
		{"批次初始量 ⇄ 入库流水", `SELECT COUNT(*) FROM inv_batch ib WHERE (ib.init_qty, ib.init_weight_kg) <> (SELECT COALESCE(SUM(change_qty),0), COALESCE(SUM(change_weight_kg),0)
			FROM inv_ledger l WHERE l.batch_id=ib.id AND l.tx_type IN ('INBOUND','INIT_INVENTORY'))`},
		{"温区：在库货物所在冷间与商品温区兼容", `SELECT COUNT(*) FROM inv_balance b JOIN base_sku s ON s.id=b.sku_id JOIN base_location l ON l.id=b.location_id
			JOIN base_cold_room c ON c.id=l.room_id WHERE b.qty>0 AND NOT (
			(s.req_temp_zone='CHILLED' AND c.temp_zone='CHILLED') OR (s.req_temp_zone='FROZEN' AND c.temp_zone IN ('FROZEN','DEEP_FREEZE')) OR
			(s.req_temp_zone='DEEP_FREEZE' AND c.temp_zone='DEEP_FREEZE'))`},
		{"一个库位只放一托", `SELECT COUNT(*) FROM (SELECT location_id FROM inv_balance WHERE qty>0 GROUP BY location_id HAVING COUNT(*)>1) x`},
		{"每日电费分摊合计 ⇄ 电表日电费（有货冷间 + 总表）", `SELECT COUNT(*) FROM (SELECT DISTINCT snap_date FROM dw_daily_batch_snapshot) d WHERE
			(SELECT SUM(daily_elec_cost_alloc) FROM dw_daily_batch_snapshot WHERE snap_date=d.snap_date) <>
			(SELECT COALESCE(SUM(e.amount), 0) FROM fin_daily_electricity e WHERE e.bill_date=d.snap_date AND (
				(e.room_id=0 AND EXISTS (SELECT 1 FROM dw_daily_batch_snapshot x WHERE x.snap_date=d.snap_date
					AND x.room_id NOT IN (SELECT room_id FROM fin_daily_electricity WHERE bill_date=d.snap_date)))
				OR (e.room_id<>0 AND EXISTS (SELECT 1 FROM dw_daily_batch_snapshot x WHERE x.snap_date=d.snap_date AND x.room_id=e.room_id))))`},
		{"电表日电量合计 ⇄ 累计读数差（含换表）", fmt.Sprintf(`SELECT COUNT(*) FROM iot_device d WHERE d.device_type='METER' AND ABS(
			COALESCE((SELECT SUM(kwh) FROM fin_daily_electricity f WHERE f.room_id=COALESCE(d.room_id, 0) AND f.bill_date < '%[1]s'), 0) -
			COALESCE((SELECT SUM(CASE WHEN k >= p THEN k - p ELSE k END) FROM (SELECT kwh_total k, LAG(kwh_total) OVER (ORDER BY collected_at) p
				FROM iot_meter_reading WHERE device_id=d.id AND collected_at <= '%[2]s') x WHERE p IS NOT NULL), 0)) > %[3]f`,
			end.Format("2006-01-02"), end.Format(time.RFC3339), 0.001*end.Sub(start).Hours()/24)},
		{"温度告警起点后持续超限满设定时长", `SELECT COUNT(*) FROM iot_alarm a JOIN base_cold_room c ON c.id=a.room_id
			WHERE a.alarm_type IN ('OVER_TEMP','UNDER_TEMP') AND EXISTS (SELECT 1 FROM iot_room_telemetry t WHERE t.room_id=a.room_id
			AND t.collected_at >= a.started_at AND t.collected_at < a.started_at + make_interval(mins => c.alarm_sustain_min)
			AND CASE a.alarm_type WHEN 'OVER_TEMP' THEN t.temp_c <= c.max_temp_c + c.alarm_tolerance_c ELSE t.temp_c >= c.min_temp_c - c.alarm_tolerance_c END)`},
		{"持续超温无漏报", `WITH t AS (SELECT t.room_id, t.collected_at, t.temp_c > c.max_temp_c + c.alarm_tolerance_c AS hot, c.alarm_sustain_min m
				FROM iot_room_telemetry t JOIN base_cold_room c ON c.id=t.room_id),
			g AS (SELECT *, SUM(CASE WHEN hot THEN 0 ELSE 1 END) OVER (PARTITION BY room_id ORDER BY collected_at) grp FROM t),
			runs AS (SELECT room_id, MIN(collected_at) s, MAX(collected_at) e, MAX(m) m FROM g WHERE hot GROUP BY room_id, grp)
			SELECT COUNT(*) FROM runs WHERE e - s >= make_interval(mins => m) AND NOT EXISTS (SELECT 1 FROM iot_alarm a WHERE a.room_id=runs.room_id
				AND a.alarm_type='OVER_TEMP' AND a.started_at <= runs.s + make_interval(mins => m) AND COALESCE(a.ended_at, 'infinity') >= runs.s)`},
		{"同冷间同类告警时间不重叠", `SELECT COUNT(*) FROM iot_alarm a JOIN iot_alarm b ON a.id < b.id AND COALESCE(a.room_id, 0)=COALESCE(b.room_id, 0)
			AND a.alarm_type=b.alarm_type AND COALESCE(a.device_id, 0)=COALESCE(b.device_id, 0)
			AND b.started_at < COALESCE(a.ended_at, 'infinity') AND a.started_at < COALESCE(b.ended_at, 'infinity')`},
		{"采购单行到货 ⇄ 关联批次（件数、重量）", `SELECT COUNT(*) FROM pur_order_line l WHERE (l.received_qty, l.received_weight_kg) <>
			(SELECT COALESCE(SUM(init_qty),0), COALESCE(SUM(init_weight_kg),0) FROM inv_batch WHERE po_line_id=l.id)`},
		{"采购单状态 ⇄ 到货进度", `SELECT COUNT(*) FROM pur_order o, LATERAL (SELECT BOOL_AND(received_qty=order_qty) full_, BOOL_OR(received_qty>0) any_
			FROM pur_order_line WHERE po_id=o.id) x WHERE (o.status='RECEIVED' AND NOT x.full_) OR (o.status='APPROVED' AND x.any_)
			OR (o.status='PARTIAL' AND (x.full_ OR NOT x.any_)) OR (o.status IN ('DRAFT','CANCELLED') AND x.any_)`},
		{"批次采购成本 = 采购单单价", `SELECT COUNT(*) FROM inv_batch b JOIN pur_order_line l ON l.id=b.po_line_id WHERE b.unit_purchase_cost <> l.unit_price`},
		{"自营入库全部关联采购单", `SELECT COUNT(*) FROM inv_batch b JOIN base_owner o ON o.id=b.owner_id WHERE o.is_self_operated AND b.po_line_id IS NULL
			AND NOT EXISTS (SELECT 1 FROM inv_ledger l WHERE l.batch_id=b.id AND l.tx_type='INIT_INVENTORY')`},
		{"销售单行已发 ⇄ 出库流水（件数、重量、金额）", `SELECT COUNT(*) FROM so_order_line l, LATERAL (SELECT COALESCE(-SUM(g.change_qty),0) q, COALESCE(-SUM(g.change_weight_kg),0) w,
			COALESCE(-SUM(g.change_weight_kg*g.unit_sale_price),0) amt, COUNT(g.id) n
			FROM ob_order o JOIN inv_ledger g ON g.ref_order_no=o.order_no AND g.tx_type='OUTBOUND' AND g.sku_id=l.sku_id WHERE o.so_id=l.so_id) x
			WHERE l.shipped_qty<>x.q OR l.shipped_weight_kg<>x.w OR ABS(l.shipped_amount-x.amt) > 0.005*GREATEST(x.n,1)`},
		{"销售单行已配货 ⇄ 未发出库单预占", `SELECT COUNT(*) FROM so_order_line l WHERE l.allocated_qty <> COALESCE((SELECT SUM(a.locked_qty) FROM ob_allocation a
			JOIN ob_order o ON o.id=a.order_id WHERE a.so_line_id=l.id AND o.status='ALLOCATED' AND NOT a.shipped),0)`},
		{"销售单状态 ⇄ 发货进度", `SELECT COUNT(*) FROM so_order o, LATERAL (SELECT BOOL_AND(shipped_qty=order_qty) full_, BOOL_OR(shipped_qty>0) any_, BOOL_OR(allocated_qty>0) alloc_
			FROM so_order_line WHERE so_id=o.id) x WHERE (o.status='SHIPPED' AND NOT x.full_) OR (o.status='APPROVED' AND x.any_)
			OR (o.status='PARTIAL' AND (x.full_ OR NOT x.any_)) OR (o.status IN ('DRAFT','CANCELLED','CLOSED') AND x.alloc_)`},
		{"出库售价 = 销售单单价", `SELECT COUNT(*) FROM ob_allocation a JOIN so_order_line l ON l.id=a.so_line_id WHERE a.unit_sale_price <> l.unit_price`},
		{"自营出库全部关联销售单", `SELECT COUNT(*) FROM ob_order o JOIN base_owner w ON w.id=o.owner_id WHERE w.is_self_operated AND o.so_id IS NULL`},
		{"每张自营客户出库单恰有一张应收", `SELECT COUNT(*) FROM ob_order o WHERE o.status='SHIPPED' AND o.customer_id IS NOT NULL
			AND (SELECT COUNT(*) FROM fin_partner_bill b WHERE b.direction='AR' AND b.source_no=o.order_no) <> 1`},
		{"应收 = 销售单已发货金额（逐单）", `SELECT COUNT(*) FROM so_order s WHERE (SELECT COALESCE(SUM(amount),0) FROM fin_partner_bill WHERE direction='AR' AND order_no=s.so_no)
			<> (SELECT COALESCE(SUM(shipped_amount),0) FROM so_order_line WHERE so_id=s.id)`},
		{"每车采购收货恰有一张应付，金额 = 实重 × 采购价", `SELECT COUNT(*) FROM inv_batch ib LEFT JOIN fin_partner_bill b ON b.direction='AP' AND b.source_no=ib.batch_no
			WHERE ib.po_line_id IS NOT NULL AND (b.id IS NULL OR b.amount <> ROUND(ib.init_weight_kg * ib.unit_purchase_cost, 2))`},
		{"单据已核销 = 有效收付款核销合计，状态一致", `SELECT COUNT(*) FROM fin_partner_bill b WHERE b.paid_amount <> COALESCE((SELECT SUM(a.amount) FROM fin_partner_alloc a
			JOIN fin_partner_payment y ON y.id=a.payment_id WHERE a.bill_id=b.id AND y.status='NORMAL'),0)
			OR b.status <> CASE WHEN b.paid_amount >= b.amount THEN 'PAID' WHEN b.paid_amount > 0 THEN 'PARTIAL' ELSE 'OPEN' END`},
		{"收付款金额 = 核销 + 未冲抵", `SELECT COUNT(*) FROM fin_partner_payment y WHERE y.status='NORMAL'
			AND y.amount <> y.unapplied + COALESCE((SELECT SUM(amount) FROM fin_partner_alloc WHERE payment_id=y.id),0)`},
		{"有未结单据时不留未冲抵余额", `SELECT COUNT(*) FROM fin_partner_payment y WHERE y.status='NORMAL' AND y.unapplied > 0 AND EXISTS (
			SELECT 1 FROM fin_partner_bill b WHERE b.direction=y.direction AND b.partner_id=y.partner_id AND b.owner_id=y.owner_id AND b.status<>'PAID')`},
		{"销售退货件数 ≤ 原出库件数（按出库单 × 批次）", `SELECT COUNT(*) FROM (SELECT o.ref_order_no, l.batch_id, SUM(l.qty) q FROM ret_order o JOIN ret_order_line l ON l.return_id=o.id
			WHERE o.direction='SALES' AND o.status<>'CANCELLED' GROUP BY 1,2) r
			WHERE r.q > (SELECT -SUM(change_qty) FROM inv_ledger WHERE ref_order_no=r.ref_order_no AND batch_id=r.batch_id AND tx_type='OUTBOUND')`},
		{"退货金额 = 实重 × 原售价 / 采购价，且 = 退货冲抵", `SELECT COUNT(*) FROM ret_order o WHERE o.status IN ('RECEIVED','COMPLETED') AND (
			o.amount <> (SELECT SUM(ROUND(weight_kg*unit_price,2)) FROM ret_order_line WHERE return_id=o.id)
			OR o.amount <> COALESCE((SELECT amount FROM fin_partner_payment WHERE method='RETURN' AND source_no=o.return_no),0))`},
		{"销售退货售价 = 原出库售价", `SELECT COUNT(*) FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.direction='SALES'
			AND l.unit_price <> (SELECT MAX(unit_sale_price) FROM inv_ledger WHERE ref_order_no=o.ref_order_no AND batch_id=l.batch_id AND tx_type='OUTBOUND')`},
		{"退货流水 ⇄ 退货单（收货 / 出库实重）", `SELECT COUNT(*) FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id WHERE o.status IN ('RECEIVED','COMPLETED')
			AND l.weight_kg <> (SELECT ABS(SUM(change_weight_kg)) FROM inv_ledger WHERE ref_order_no=o.return_no AND batch_id=l.batch_id AND tx_type IN ('RETURN_IN','RETURN_OUT'))`},
		{"待检托盘 = 已收货未质检的退货行", `SELECT (SELECT COUNT(*) FROM inv_balance WHERE inv_status='HOLD' AND qty>0) - (SELECT COUNT(*) FROM ret_order_line l JOIN ret_order o ON o.id=l.return_id
			WHERE o.status='RECEIVED' AND l.qc_result IS NULL)`},
		{"报损托盘余额为 0", `SELECT COUNT(*) FROM inv_balance WHERE inv_status='DAMAGED' AND (qty<>0 OR weight_kg<>0)`},
		{"账单合计 = 仓储+补差+超仓+装卸", `SELECT COUNT(*) FROM fin_statement WHERE total_amount <> storage_fee+min_charge_topup+overflow_fee+handling_fee`},
		{"账单已收金额 ⇄ 收款流水之和", `SELECT COUNT(*) FROM fin_statement s WHERE s.paid_amount <> COALESCE((SELECT SUM(amount) FROM fin_receipt WHERE statement_id=s.id),0)
			OR (s.status='PAID') <> (s.paid_amount = s.total_amount AND s.total_amount > 0)`},
		{"账单装卸费 ⇄ 绑定的装卸费流水", `SELECT COUNT(*) FROM fin_statement s WHERE s.handling_fee <> COALESCE((SELECT SUM(amount) FROM fin_handling_charge WHERE statement_id=s.id),0)`},
		{"FEFO：同一商品同一出库单内按到期日先后拣货", `SELECT COUNT(*) FROM (SELECT a.order_id, a.sku_id, ib.exp_date,
			LAG(ib.exp_date) OVER (PARTITION BY a.order_id, a.sku_id ORDER BY a.id) prev FROM ob_allocation a JOIN inv_batch ib ON ib.id=a.batch_id) x WHERE prev > exp_date`},
	}
	ok := true
	fmt.Println("\n================ 对账校验 ================")
	for _, c := range checks {
		var n int
		if err := s.db.QueryRow(ctx, c.sql).Scan(&n); err != nil {
			fmt.Printf("  ✗ %-44s 执行失败: %v\n", c.name, err)
			ok = false
			continue
		}
		mark := "✓"
		if n != 0 {
			mark, ok = "✗", false
		}
		fmt.Printf("  %s %-44s 违规 %d\n", mark, c.name, n)
	}

	// 日终快照回推：快照日 D 的结存 = 当前余额 − D 之后的流水变动（按批次汇总）
	var bad int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM (
		SELECT sn.snap_date, sn.batch_id, SUM(sn.eod_qty) sq, SUM(sn.eod_weight_kg) sw FROM dw_daily_batch_snapshot sn GROUP BY 1,2) s
		JOIN LATERAL (SELECT COALESCE((SELECT SUM(qty) FROM inv_balance WHERE batch_id=s.batch_id),0)
		                    - COALESCE((SELECT SUM(change_qty) FROM inv_ledger WHERE batch_id=s.batch_id AND operated_at >= s.snap_date + 1),0) q,
		                     COALESCE((SELECT SUM(weight_kg) FROM inv_balance WHERE batch_id=s.batch_id),0)
		                    - COALESCE((SELECT SUM(change_weight_kg) FROM inv_ledger WHERE batch_id=s.batch_id AND operated_at >= s.snap_date + 1),0) w) r ON TRUE
		WHERE r.q<>s.sq OR r.w<>s.sw`).Scan(&bad); err != nil {
		fmt.Printf("  ✗ 日终快照回推 执行失败: %v\n", err)
		ok = false
	} else {
		mark := "✓"
		if bad != 0 {
			mark, ok = "✗", false
		}
		fmt.Printf("  %s %-44s 违规 %d\n", mark, "日终快照结存 ⇄ 当前余额回推", bad)
	}

	// 收发存汇总：全期账实一致（期末 + 期后变动 = 当前库存）；拆成前后两段时前段期末 = 后段期初
	rep := &service.ReportService{DB: s.db}
	mid := s.startDay.AddDate(0, 0, int(s.endDay.Sub(s.startDay).Hours()/24/2))
	full, err1 := rep.StockMovement(ctx, service.MovementReq{From: s.startDay, To: s.endDay, GroupBy: "batch", ShowCost: true})
	first, err2 := rep.StockMovement(ctx, service.MovementReq{From: s.startDay, To: mid, GroupBy: "batch", ShowCost: true})
	second, err3 := rep.StockMovement(ctx, service.MovementReq{From: mid.AddDate(0, 0, 1), To: s.endDay, GroupBy: "batch", ShowCost: true})
	if err1 != nil || err2 != nil || err3 != nil {
		fmt.Printf("  ✗ 收发存汇总 执行失败: %v %v %v\n", err1, err2, err3)
		ok = false
	} else {
		cont := 0
		open2 := map[string]service.Qty{}
		for _, r := range second.Rows {
			open2[r.Key] = r.Open
		}
		for _, r := range first.Rows {
			if o, has := open2[r.Key]; (has && (o.Qty != r.Close.Qty || !o.Kg.Equal(r.Close.Kg))) || (!has && (r.Close.Qty != 0 || !r.Close.Kg.IsZero())) {
				cont++
			}
		}
		for _, x := range []struct {
			name string
			n    int
		}{{"收发存汇总 期末 + 期后变动 ⇄ 当前库存（按批次）", full.Unreconciled}, {"收发存汇总 前段期末 ⇄ 后段期初（按批次）", cont},
			{"收发存汇总 未归类变动（应全部落入栏目）", btoi(!full.Total.Other.Kg.IsZero() || full.Total.Other.Qty != 0)}} {
			mark := "✓"
			if x.n != 0 {
				mark, ok = "✗", false
			}
			fmt.Printf("  %s %-44s 违规 %d\n", mark, x.name, x.n)
		}
	}

	// 账单明细合计：对每张已出账单重新读取固化明细并逐行加总
	rows, _ := s.db.Query(ctx, `SELECT owner_id, period FROM fin_statement`)
	type k struct {
		o int64
		p string
	}
	var ks []k
	for rows.Next() {
		var x k
		_ = rows.Scan(&x.o, &x.p)
		ks = append(ks, x)
	}
	rows.Close()
	mism := 0
	for _, x := range ks {
		st, err := s.bill.Build(ctx, service.StatementReq{OwnerID: x.o, Period: x.p})
		if err != nil || st.Issued == nil {
			mism++
			continue
		}
		sum := decimal.Zero
		for _, l := range st.Lines {
			sum = sum.Add(l.Amount)
		}
		if !sum.Round(2).Equal(st.Total) {
			mism++
		}
	}
	mark := "✓"
	if mism != 0 {
		mark, ok = "✗", false
	}
	fmt.Printf("  %s %-44s 违规 %d（共 %d 张）\n", mark, "账单合计 = 明细逐行之和（读取固化快照）", mism, len(ks))
	return ok
}

// ---------------- 报告 ----------------

func (s *sim) report(start, end time.Time) {
	ctx := s.ctx
	st := s.stats
	fmt.Println("\n================ 仿真报告 ================")
	fmt.Printf("  期间            %s ~ %s（%d 天）\n", start.Format("2006-01-02"), end.Format("2006-01-02"), *days)
	fmt.Printf("  入库            %.0f 车 / %.0f 托 / %.1f 吨（均重超差 %.0f 托，中心温度超标授权 %.0f 车，库满拒收 %.0f 车）\n",
		st["入库车次"], st["入库托数"], st["入库kg"]/1000, st["入库超差托数"], st["中心温度超标(主管授权)"], st["库满拒收车次"])
	fmt.Printf("  出库            %.0f 单（取消 %.0f）/ %.0f 托 / %.1f 吨；缺件 %.0f 托，复磅 %.0f 次\n",
		st["出库单"], st["取消出库单"], st["出库托数"], st["出库kg"]/1000, st["缺件托数"], st["复磅"])
	fmt.Printf("  尾箱干耗核销    %.1f kg（占出库 %.3f%%）\n", st["尾箱干耗kg"], 100*st["尾箱干耗kg"]/math.Max(1, st["出库kg"]))
	fmt.Printf("  库内作业        移库 %.0f 托，盘点 %.0f 托\n", st["移库托数"], st["盘点托数"])
	fmt.Printf("  自营销售额      ¥ %.2f\n", st["自营销售额"])
	s.purchaseReport()
	s.salesReport()
	s.returnsReport()
	s.ledgerReport()
	fmt.Printf("  电费            ¥ %.2f / %.0f kWh（智能电表峰谷计费，已两级分摊到批次；换表 %.0f 次）\n", st["电费"], st["电量"], st["换表"])
	fmt.Printf("  IoT 读数        %.0f 条\n", st["IoT读数"])
	if rows, err := s.db.Query(s.ctx, `SELECT alarm_type, COUNT(*), COUNT(*) FILTER (WHERE acked_at IS NULL) FROM iot_alarm GROUP BY 1 ORDER BY 1`); err == nil {
		for rows.Next() {
			var t string
			var n, open int
			_ = rows.Scan(&t, &n, &open)
			fmt.Printf("  告警 %-10s %d 条（待确认 %d）\n", t, n, open)
		}
		rows.Close()
	}
	fmt.Printf("  3PL 账单        %.0f 张，合计 ¥ %.2f\n", st["已出账单"], st["账单金额"])
	fmt.Printf("  回款            ¥ %.2f（回款率 %.1f%%；未回款 %.0f 张，未到回款日 %.0f 张）\n", st["已回款"], 100*st["已回款"]/math.Max(1, st["账单金额"]), st["未回款账单"], st["未到回款日账单"])

	var qty int64
	var w, pallets float64
	_ = s.db.QueryRow(ctx, `SELECT COALESCE(SUM(qty),0), COALESCE(SUM(weight_kg),0)::float8, COUNT(*) FILTER (WHERE qty>0) FROM inv_balance`).Scan(&qty, &w, &pallets)
	var locs float64
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM base_location WHERE loc_type<>'STAGING'`).Scan(&locs)
	fmt.Printf("  期末在库        %d 件 / %.1f 吨 / %.0f 托（库位占用 %.0f%%）\n", qty, w/1000, pallets, 100*pallets/locs)

	fmt.Println("  改磅风控（全期）")
	rows, _ := s.db.Query(ctx, `SELECT u.display_name, COUNT(*), COUNT(*) FILTER (WHERE weight_source='MANUAL_INPUT')
		FROM inv_ledger l JOIN sys_user u ON u.id=l.operator_id WHERE tx_type IN ('INBOUND','OUTBOUND') GROUP BY u.display_name ORDER BY 1`)
	for rows.Next() {
		var n string
		var t, m float64
		_ = rows.Scan(&n, &t, &m)
		flag := ""
		if m/t > 0.05 {
			flag = "  ← 超 5% 红灯"
		}
		fmt.Printf("    %-10s 过磅 %4.0f 次，手输 %3.0f 次（%.1f%%）%s\n", n, t, m, 100*m/t, flag)
	}
	rows.Close()

	fmt.Println("  已出账单")
	rows, _ = s.db.Query(ctx, `SELECT o.owner_name, s.period, s.storage_fee, s.min_charge_topup, s.overflow_fee, s.handling_fee, s.total_amount
		FROM fin_statement s JOIN base_owner o ON o.id=s.owner_id ORDER BY s.period, o.id`)
	for rows.Next() {
		var n, p string
		var a, b, c, dd, t decimal.Decimal
		_ = rows.Scan(&n, &p, &a, &b, &c, &dd, &t)
		fmt.Printf("    %s %-16s 仓储 %10s  起租补差 %8s  超仓 %8s  装卸 %9s  合计 %10s\n", p, n, a.StringFixed(2), b.StringFixed(2), c.StringFixed(2), dd.StringFixed(2), t.StringFixed(2))
	}
	rows.Close()
	if len(s.warns) > 0 {
		fmt.Printf("  异常 %d 条（前 10 条）:\n", len(s.warns))
		for i, w := range s.warns {
			if i == 10 {
				break
			}
			fmt.Println("    -", w)
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}
