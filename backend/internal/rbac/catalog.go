// Package rbac 权限点目录、内置角色与运行时缓存。
//
// 权限点在代码里定义（接口鉴权依赖它，不能由用户随意新增）；角色及其权限存库，老板可在界面上自定义。
// 管理员角色（is_admin）隐式拥有全部权限且不可修改，避免把自己锁在系统外。
package rbac

type Perm struct {
	Code  string `json:"code"`
	Group string `json:"group"`
	Label string `json:"label"`
	Desc  string `json:"desc,omitempty"`
}

// Catalog 全部权限点（顺序即界面展示顺序）。
var Catalog = []Perm{
	{"dashboard.view", "经营看板", "经营驾驶舱", "库存、吞吐、营收与电费概览"},
	{"inbound.receive", "月台作业", "入库抄码", "到车验温、过磅组盘、上架"},
	{"inbound.init", "月台作业", "期初赋码", "上线前存量货物赋码入账"},
	{"inbound.temp_override", "月台作业", "超温收货授权", "中心温度超标时批准收货（主管）"},
	{"outbound.allocate", "月台作业", "出库下单（FEFO 预占）", ""},
	{"outbound.ship", "月台作业", "出库过磅", "扫码过磅硬扣库存、回写应收"},
	{"outbound.cancel", "月台作业", "取消出库单", "释放预占库存"},
	{"inventory.view", "库存与风控", "库存台账与热力图", "批次库存、流水、库位热力图"},
	{"inventory.move", "库存与风控", "移库", ""},
	{"inventory.adjust", "库存与风控", "盘点调整", "盘点差异过账"},
	{"audit.view", "库存与风控", "改磅风控审计", "操作员手输磅值占比"},
	{"return.qc", "库存与风控", "退货质检", "客户退回的待检货物：放行入可售或报损"},
	{"iot.view", "温控能耗", "查看温控与能耗", ""},
	{"iot.ack", "温控能耗", "确认处置告警", ""},
	{"purchase.view", "采购", "查看采购订单", "含采购单价"},
	{"purchase.edit", "采购", "新建 / 编辑采购订单", "只能编辑草稿"},
	{"purchase.approve", "采购", "审批 / 关闭采购订单", "不能审批自己下的单（超级管理员除外）"},
	{"sales.view", "销售", "查看销售订单", "含销售单价"},
	{"sales.edit", "销售", "新建 / 编辑销售订单", "只能编辑草稿"},
	{"sales.approve", "销售", "审批 / 关闭销售订单", "不能审批自己下的单（超级管理员除外）"},
	{"profit.view", "经营与财务", "批次真实净利", "含采购成本与利润，敏感"},
	{"billing.view", "经营与财务", "查看对账单与应收", ""},
	{"billing.issue", "经营与财务", "出账", "确认出具 3PL 月结对账单"},
	{"billing.receive", "经营与财务", "登记收款", ""},
	{"billing.void", "经营与财务", "作废对账单", ""},
	{"partner_ar.view", "往来账款", "查看客户应收", "自营销售出库生成的应收、账龄、信用额度"},
	{"partner_ar.receive", "往来账款", "登记客户收款", "收款自动或指定核销应收单"},
	{"partner_ap.view", "往来账款", "查看供应商应付", "采购收货生成的应付、账龄"},
	{"partner_ap.pay", "往来账款", "登记供应商付款", ""},
	{"partner_fin.void", "往来账款", "作废收付款", "撤销核销，单据恢复未结"},
	{"master.warehouse", "基础资料", "维护冷间与库位", ""},
	{"master.sku", "基础资料", "维护商品", ""},
	{"master.owner", "基础资料", "维护货主与计费合同", ""},
	{"master.partner", "基础资料", "维护供应商与客户", ""},
	{"master.device", "基础资料", "维护 IoT 设备", "登记设备、重置令牌"},
	{"sys.user", "系统", "用户管理", "新增用户、分配角色、停用、重置密码"},
	{"sys.role", "系统", "角色与权限", "新增角色、调整角色权限"},
}

var valid = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range Catalog {
		m[p.Code] = true
	}
	return m
}()

func Valid(code string) bool { return valid[code] }

func All() []string {
	out := make([]string, len(Catalog))
	for i, p := range Catalog {
		out[i] = p.Code
	}
	return out
}

// Builtin 内置角色及默认权限：与 V1 固定角色的行为保持一致，升级后无感。
var Builtin = []struct {
	Code, Name, Desc string
	Admin            bool
	Perms            []string
}{
	{"BOSS", "老板", "超级管理员：全部权限，不可修改", true, nil},
	{"FINANCE", "财务", "驾驶舱、对账单与收款、计费合同、净利与风控报表", false,
		[]string{"dashboard.view", "inventory.view", "audit.view", "iot.view", "profit.view", "billing.view", "billing.issue", "billing.receive", "master.owner", "purchase.view", "sales.view",
			"partner_ar.view", "partner_ar.receive", "partner_ap.view", "partner_ap.pay", "partner_fin.void"}},
	{"DOCK_CLERK", "磅房文员", "月台入库 / 出库 / 期初赋码 / 库内作业", false,
		[]string{"dashboard.view", "inbound.receive", "inbound.init", "outbound.allocate", "outbound.ship", "outbound.cancel", "inventory.view", "inventory.move", "inventory.adjust", "iot.view"}},
	{"KEEPER", "库管员", "库存台账、移库、盘点、温控告警处置", false,
		[]string{"dashboard.view", "inventory.view", "inventory.move", "inventory.adjust", "iot.view", "iot.ack", "return.qc"}},
}
