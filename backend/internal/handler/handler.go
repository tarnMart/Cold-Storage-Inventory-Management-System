package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/tarnMart/cold-chain-wms/backend/internal/i18n"
	mw "github.com/tarnMart/cold-chain-wms/backend/internal/middleware"
	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
)

type API struct {
	DB     *pgxpool.Pool
	Locker mw.Locker
	Secret []byte
	Inv    *service.InventoryService
	Query  *service.QueryService
	Master *service.MasterService
	Bill   *service.BillingService
	Profit *service.ProfitService
	IoT    *service.IoTService
	Roles  *service.RoleService
	Pur    *service.PurchaseService
	Report *service.ReportService
	RBAC   *rbac.Store
}

func fail(c *gin.Context, err error) {
	var be *service.BizError
	if errors.As(err, &be) {
		body := gin.H{"error": i18n.T(c.Request, be.Msg)}
		if be.Code != "" {
			body["code"] = be.Code
		}
		c.JSON(http.StatusUnprocessableEntity, body)
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": i18n.T(c.Request, "服务器内部错误")})
	_ = c.Error(err)
}

// postJSON 绑定请求 → 调用业务 → 统一错误处理。
func postJSON[Req any, Resp any](fn func(c *gin.Context, r Req) (Resp, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var r Req
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": i18n.T(c.Request, "请求参数错误: "+err.Error())})
			return
		}
		resp, err := fn(c, r)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, resp)
	}
}

func (a *API) Register(r *gin.Engine) {
	r.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })
	v1 := r.Group("/api/v1")
	v1.POST("/auth/login", a.login)

	// 边缘采集端：设备令牌鉴权（不走用户 JWT）
	v1.POST("/iot/ingest", func(c *gin.Context) {
		dev, err := a.IoT.AuthDevice(c.Request.Context(), c.GetHeader("X-Device-Token"))
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
		var r service.IngestReq
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": i18n.T(c.Request, "请求参数错误: "+err.Error())})
			return
		}
		resp, err := a.IoT.Ingest(c.Request.Context(), dev, r)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	authed := v1.Group("", mw.Auth(a.Secret, a.RBAC))
	idem := mw.Idempotency(a.Locker, a.DB)
	can := func(perms ...string) gin.HandlerFunc { return mw.RequirePerm(a.RBAC, perms...) }
	ctx := func(c *gin.Context) context.Context { return c.Request.Context() }
	uid := func(c *gin.Context) int64 { return mw.ClaimsOf(c).UserID }

	// 当前用户与权限（前端据此裁剪菜单和按钮；接口另行强制校验）
	authed.GET("/auth/me", a.me)
	authed.POST("/auth/password", postJSON(func(c *gin.Context, r struct {
		Old string `json:"old_password"`
		New string `json:"new_password"`
	}) (map[string]any, error) {
		return a.Roles.ChangePassword(ctx(c), uid(c), r.Old, r.New)
	}))

	// 基础资料只读：各作业页下拉都要用，登录即可
	authed.GET("/master/owners", a.list(a.Query.Owners))
	authed.GET("/master/skus", a.list(a.Query.Skus))
	authed.GET("/master/locations", a.list(a.Query.Locations))
	authed.GET("/master/rooms", a.list(a.Query.Rooms))

	authed.GET("/bi/overview", can("dashboard.view"), a.list(a.Query.Overview))
	authed.GET("/bi/room-heatmap/:roomId", can("inventory.view"), a.list(a.Query.RoomHeatmap))
	authed.GET("/inventory/balances", can("inventory.view", "outbound.allocate", "outbound.ship"), a.list(a.Query.Balances))
	authed.GET("/inventory/ledger", can("inventory.view"), a.list(a.Query.Ledger))
	// 收发存汇总（成本与销售收入需「批次真实净利」权限）
	authed.GET("/reports/stock-movement", can("inventory.view"), a.stockMovement)
	authed.GET("/reports/stock-movement/detail", can("inventory.view"), a.stockMovementDetail)
	authed.GET("/reports/stock-movement.xlsx", can("inventory.view"), a.stockMovementXLSX)

	authed.POST("/inbound/receive-putaway", can("inbound.receive"), idem, postJSON(func(c *gin.Context, r service.InboundReq) (*service.InboundResp, error) {
		r.IsInitInventory = false
		return a.Inv.ReceivePutaway(ctx(c), uid(c), r)
	}))
	authed.POST("/inventory/init-assign", can("inbound.init"), idem, postJSON(func(c *gin.Context, r service.InboundReq) (*service.InboundResp, error) {
		r.IsInitInventory = true
		return a.Inv.ReceivePutaway(ctx(c), uid(c), r)
	}))
	authed.POST("/outbound/allocate-fefo", can("outbound.allocate"), idem, postJSON(func(c *gin.Context, r service.AllocateReq) (*service.AllocateResp, error) {
		return a.Inv.AllocateFEFO(ctx(c), r)
	}))
	authed.POST("/outbound/weigh-ship", can("outbound.ship"), idem, postJSON(func(c *gin.Context, r service.WeighShipReq) (*service.WeighShipResp, error) {
		return a.Inv.WeighShip(ctx(c), uid(c), r)
	}))
	authed.POST("/outbound/cancel", can("outbound.cancel"), idem, postJSON(func(c *gin.Context, r service.CancelReq) (*service.CancelResp, error) {
		return a.Inv.CancelOrder(ctx(c), r)
	}))
	authed.POST("/inventory/move", can("inventory.move"), idem, postJSON(func(c *gin.Context, r service.MoveReq) (map[string]any, error) {
		return a.Inv.Move(ctx(c), uid(c), r)
	}))
	authed.POST("/inventory/cycle-adjust", can("inventory.adjust"), idem, postJSON(func(c *gin.Context, r service.AdjustReq) (map[string]any, error) {
		return a.Inv.CycleAdjust(ctx(c), uid(c), r)
	}))

	// 基础资料维护
	authed.POST("/master/rooms", can("master.warehouse"), postJSON(func(c *gin.Context, r service.RoomReq) (map[string]any, error) {
		return a.Master.SaveRoom(ctx(c), r)
	}))
	authed.POST("/master/locations", can("master.warehouse"), postJSON(func(c *gin.Context, r service.LocationReq) (map[string]any, error) {
		return a.Master.SaveLocation(ctx(c), r)
	}))
	authed.POST("/master/locations/batch", can("master.warehouse"), postJSON(func(c *gin.Context, r service.GenerateLocsReq) (map[string]any, error) {
		return a.Master.GenerateLocations(ctx(c), r)
	}))
	authed.POST("/master/skus", can("master.sku"), postJSON(func(c *gin.Context, r service.SkuReq) (map[string]any, error) {
		return a.Master.SaveSku(ctx(c), r)
	}))
	authed.POST("/master/owners", can("master.owner"), postJSON(func(c *gin.Context, r service.OwnerReq) (map[string]any, error) {
		return a.Master.SaveOwner(ctx(c), r)
	}))
	authed.GET("/master/devices", can("master.device"), a.list(a.Query.IoTDevices))
	authed.POST("/master/devices", can("master.device"), postJSON(func(c *gin.Context, r service.DeviceReq) (map[string]any, error) {
		return a.IoT.CreateDevice(ctx(c), r)
	}))
	authed.POST("/master/devices/rotate-token", can("master.device"), postJSON(func(c *gin.Context, r struct {
		ID int64 `json:"id"`
	}) (map[string]any, error) {
		return a.IoT.RotateToken(ctx(c), r.ID)
	}))

	// 系统：用户、角色与权限
	authed.GET("/sys/users", can("sys.user"), a.list(a.Query.Users))
	authed.POST("/sys/users", can("sys.user"), postJSON(func(c *gin.Context, r service.UserReq) (map[string]any, error) {
		return a.Master.SaveUser(ctx(c), uid(c), r)
	}))
	authed.GET("/sys/permissions", can("sys.role", "sys.user"), func(c *gin.Context) {
		items := make([]rbac.Perm, len(rbac.Catalog))
		for i, p := range rbac.Catalog {
			items[i] = rbac.Perm{Code: p.Code, Group: i18n.T(c.Request, p.Group), Label: i18n.T(c.Request, p.Label), Desc: i18n.T(c.Request, p.Desc)}
		}
		c.JSON(http.StatusOK, gin.H{"items": items})
	})
	authed.GET("/sys/roles", can("sys.role", "sys.user"), a.list(func(c *gin.Context) (any, error) {
		rows, err := a.Roles.List(ctx(c))
		for _, r := range rows { // 内置角色的名称 / 说明按语言输出；自建角色名是数据，原样返回
			if b, _ := r["is_builtin"].(bool); b {
				r["name"] = i18n.T(c.Request, fmt.Sprint(r["name"]))
				if d, ok := r["description"].(string); ok {
					r["description"] = i18n.T(c.Request, d)
				}
			}
		}
		return rows, err
	}))
	authed.POST("/sys/roles", can("sys.role"), postJSON(func(c *gin.Context, r service.RoleReq) (map[string]any, error) {
		return a.Roles.Save(ctx(c), mw.ClaimsOf(c).Role, r)
	}))
	authed.POST("/sys/roles/delete", can("sys.role"), postJSON(func(c *gin.Context, r struct {
		Code string `json:"code"`
	}) (map[string]any, error) {
		return a.Roles.Delete(ctx(c), mw.ClaimsOf(c).Role, r.Code)
	}))

	// 进销存 · 往来单位与采购
	authed.GET("/master/partners", a.list(a.Query.Partners))
	authed.POST("/master/partners", can("master.partner"), postJSON(func(c *gin.Context, r service.PartnerReq) (map[string]any, error) {
		return a.Pur.SavePartner(ctx(c), r)
	}))
	authed.GET("/purchase/orders", can("purchase.view"), a.list(a.Query.PurchaseOrders))
	authed.GET("/purchase/orders/:poNo", can("purchase.view"), func(c *gin.Context) {
		v, err := a.Query.PurchaseOrderDetail(c)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	authed.GET("/purchase/open-lines", can("inbound.receive", "purchase.view"), a.list(a.Query.OpenPOLines))
	authed.POST("/purchase/orders", can("purchase.edit"), postJSON(func(c *gin.Context, r service.POReq) (map[string]any, error) {
		return a.Pur.SavePO(ctx(c), uid(c), r)
	}))
	authed.POST("/purchase/orders/action", can("purchase.approve", "purchase.edit"), postJSON(func(c *gin.Context, r service.POActionReq) (map[string]any, error) {
		// 审批与关闭需审批权限；作废草稿有编辑权限即可
		if r.Action != "cancel" && !a.RBAC.Has(mw.ClaimsOf(c).Role, "purchase.approve") {
			return nil, &service.BizError{Msg: "无权限：审批 / 关闭采购单需要「审批 / 关闭采购订单」权限"}
		}
		return a.Pur.Action(ctx(c), uid(c), mw.ClaimsOf(c).Role, r)
	}))

	// 进销存 · 销售订单
	authed.GET("/sales/orders", can("sales.view"), a.list(a.Query.SalesOrders))
	authed.GET("/sales/orders/:soNo", can("sales.view"), func(c *gin.Context) {
		v, err := a.Query.SalesOrderDetail(c)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	authed.GET("/sales/open-lines", can("outbound.allocate", "sales.view"), a.list(a.Query.OpenSOLines))
	authed.POST("/sales/orders", can("sales.edit"), postJSON(func(c *gin.Context, r service.SOReq) (map[string]any, error) {
		return a.Pur.SaveSO(ctx(c), uid(c), r)
	}))
	authed.POST("/sales/orders/action", can("sales.approve", "sales.edit"), postJSON(func(c *gin.Context, r service.SOActionReq) (map[string]any, error) {
		if r.Action != "cancel" && !a.RBAC.Has(mw.ClaimsOf(c).Role, "sales.approve") {
			return nil, &service.BizError{Msg: "无权限：审批 / 关闭销售单需要「审批 / 关闭销售订单」权限"}
		}
		return a.Pur.SOAction(ctx(c), uid(c), mw.ClaimsOf(c).Role, r)
	}))

	// 进销存 · 自营往来账（客户应收 / 供应商应付）
	ledgerView := func(c *gin.Context) {
		perm := "partner_ar.view"
		if c.Query("direction") == "AP" {
			perm = "partner_ap.view"
		}
		if !a.RBAC.Has(mw.ClaimsOf(c).Role, perm) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": i18n.T(c.Request, "无权限")})
		}
	}
	authed.GET("/partner/ledger", ledgerView, a.list(a.Query.PartnerLedger))
	authed.GET("/partner/bills", ledgerView, a.list(a.Query.PartnerBills))
	authed.GET("/partner/payments", ledgerView, a.list(a.Query.PartnerPayments))
	authed.GET("/partner/statement", ledgerView, func(c *gin.Context) {
		v, err := a.Query.PartnerStatement(c)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	authed.GET("/partner/credit", can("partner_ar.view", "sales.approve", "sales.edit"), func(c *gin.Context) {
		v, err := a.Query.CustomerCredit(c)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, v)
	})
	authed.POST("/partner/payments", can("partner_ar.receive", "partner_ap.pay"), postJSON(func(c *gin.Context, r service.PaymentReq) (map[string]any, error) {
		perm := map[string]string{"AR": "partner_ar.receive", "AP": "partner_ap.pay"}[r.Direction]
		if perm == "" || !a.RBAC.Has(mw.ClaimsOf(c).Role, perm) {
			return nil, &service.BizError{Msg: "无权限登记该方向的收付款"}
		}
		return a.Pur.RegisterPayment(ctx(c), uid(c), r)
	}))
	authed.POST("/partner/payments/void", can("partner_fin.void"), postJSON(func(c *gin.Context, r service.VoidPaymentReq) (map[string]any, error) {
		return a.Pur.VoidPayment(ctx(c), r)
	}))

	// 进销存 · 退货（销售退货 / 采购退货）
	role := func(c *gin.Context) string { return mw.ClaimsOf(c).Role }
	returnView := func(c *gin.Context) {
		dir := c.Query("direction")
		if no := c.Param("returnNo"); no != "" {
			d, err := a.Query.ReturnDirection(c.Request.Context(), no)
			if err != nil {
				fail(c, err)
				c.Abort()
				return
			}
			dir = d
		}
		if dir != "PURCHASE" {
			dir = "SALES"
		}
		if !a.Pur.CanViewReturn(role(c), dir) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": i18n.T(c.Request, "无权限")})
		}
	}
	authed.GET("/returns", returnView, a.list(a.Query.Returns))
	authed.GET("/returns/:returnNo/lines", returnView, a.list(a.Query.ReturnLines))
	authed.GET("/returns-src/sales-orders", can("sales.edit"), a.list(a.Query.SalesReturnCandidates))
	authed.GET("/returns-src/sales-batches", can("sales.edit"), a.list(a.Query.SalesReturnable))
	authed.GET("/returns-src/purchase-pallets", can("purchase.edit"), a.list(a.Query.PurchaseReturnable))
	authed.POST("/returns", can("sales.edit", "purchase.edit"), postJSON(func(c *gin.Context, r service.ReturnReq) (map[string]any, error) {
		return a.Pur.SaveReturn(ctx(c), uid(c), role(c), r)
	}))
	authed.POST("/returns/action", can("sales.edit", "sales.approve", "purchase.edit", "purchase.approve"), postJSON(func(c *gin.Context, r service.ReturnActionReq) (map[string]any, error) {
		return a.Pur.ReturnAction(ctx(c), uid(c), role(c), r)
	}))
	authed.POST("/returns/receive", can("inbound.receive"), postJSON(func(c *gin.Context, r service.ReturnWeighReq) (map[string]any, error) {
		return a.Pur.ReceiveSalesReturn(ctx(c), uid(c), role(c), r)
	}))
	authed.POST("/returns/qc", can("return.qc"), postJSON(func(c *gin.Context, r service.ReturnQCReq) (map[string]any, error) {
		return a.Pur.QCSalesReturn(ctx(c), uid(c), role(c), r)
	}))
	authed.POST("/returns/ship", can("outbound.ship"), postJSON(func(c *gin.Context, r service.ReturnWeighReq) (map[string]any, error) {
		return a.Pur.ShipPurchaseReturn(ctx(c), uid(c), role(c), r)
	}))

	// 3PL 月结与应收
	authed.GET("/billing/statements", can("billing.view"), a.list(a.Query.Statements))
	authed.GET("/billing/receipts", can("billing.view"), a.list(a.Query.Receipts))
	authed.POST("/billing/statement/preview", can("billing.view"), postJSON(func(c *gin.Context, r service.StatementReq) (*service.Statement, error) {
		return a.Bill.Build(ctx(c), r)
	}))
	authed.POST("/billing/statement/issue", can("billing.issue"), idem, postJSON(func(c *gin.Context, r service.StatementReq) (*service.Statement, error) {
		return a.Bill.Issue(ctx(c), uid(c), r)
	}))
	authed.POST("/billing/statement/receive", can("billing.receive"), idem, postJSON(func(c *gin.Context, r service.ReceiptReq) (*service.ReceiptResp, error) {
		return a.Bill.Receive(ctx(c), uid(c), r)
	}))
	authed.POST("/billing/statement/void", can("billing.void"), postJSON(func(c *gin.Context, r service.VoidReq) (map[string]any, error) {
		return a.Bill.Void(ctx(c), r)
	}))

	// V2.0 温控与能耗
	authed.GET("/iot/rooms", can("iot.view", "inventory.view"), a.list(a.Query.IoTRooms))
	authed.GET("/iot/series", can("iot.view"), a.list(a.Query.IoTSeries))
	authed.GET("/iot/alarms", can("iot.view"), a.list(a.Query.IoTAlarms))
	authed.GET("/iot/door-impact", can("iot.view"), a.list(a.Query.IoTDoorImpact))
	authed.GET("/iot/energy", can("iot.view"), a.list(a.Query.IoTEnergy))
	authed.GET("/iot/tariff", can("iot.view"), a.list(a.Query.Tariff))
	authed.POST("/iot/alarm/ack", can("iot.ack"), postJSON(func(c *gin.Context, r service.AckReq) (map[string]any, error) {
		return a.IoT.Ack(ctx(c), uid(c), r)
	}))

	authed.GET("/bi/scale-audit", can("audit.view"), a.list(a.Query.ScaleAudit))
	authed.GET("/bi/batch-profit", can("profit.view"), a.list(func(c *gin.Context) (any, error) { return a.Profit.Batches(ctx(c)) }))
}

func (a *API) me(c *gin.Context) {
	cl := mw.ClaimsOf(c)
	var name, username string
	if err := a.DB.QueryRow(c, `SELECT display_name, username FROM sys_user WHERE id=$1`, cl.UserID).Scan(&name, &username); err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": cl.UserID, "username": username, "display_name": name, "role": cl.Role,
		"role_name": i18n.T(c.Request, a.RBAC.RoleName(cl.Role)), "is_admin": a.RBAC.IsAdmin(cl.Role), "permissions": a.RBAC.Perms(cl.Role)})
}

func (a *API) list(fn func(c *gin.Context) (any, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		v, err := fn(c)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"items": v})
	}
}

func (a *API) login(c *gin.Context) {
	var req struct{ Username, Password string }
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": i18n.T(c.Request, "参数错误")})
		return
	}
	var id int64
	var hash, role, name string
	var owner *int64
	err := a.DB.QueryRow(c, `SELECT id, password_hash, role, display_name, owner_id FROM sys_user WHERE username=$1 AND status=1`, req.Username).
		Scan(&id, &hash, &role, &name, &owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil) {
		c.JSON(401, gin.H{"error": i18n.T(c.Request, "用户名或密码错误")})
		return
	} else if err != nil {
		fail(c, err)
		return
	}
	var oid int64
	if owner != nil {
		oid = *owner
	}
	tok, err := mw.IssueToken(a.Secret, id, role, oid)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"token": tok, "role": role, "display_name": name, "role_name": i18n.T(c.Request, a.RBAC.RoleName(role)), "permissions": a.RBAC.Perms(role)})
}
