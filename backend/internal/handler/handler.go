package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	mw "github.com/tarnMart/cold-chain-wms/backend/internal/middleware"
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
}

func fail(c *gin.Context, err error) {
	var be *service.BizError
	if errors.As(err, &be) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"error": be.Msg})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": "服务器内部错误"})
	_ = c.Error(err)
}

// postJSON 绑定请求 → 调用业务 → 统一错误处理。
func postJSON[Req any, Resp any](fn func(c *gin.Context, r Req) (Resp, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		var r Req
		if err := c.ShouldBindJSON(&r); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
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
			c.JSON(http.StatusBadRequest, gin.H{"error": "请求参数错误: " + err.Error()})
			return
		}
		resp, err := a.IoT.Ingest(c.Request.Context(), dev, r)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, resp)
	})

	authed := v1.Group("", mw.Auth(a.Secret))
	staff := authed.Group("", mw.RequireRole("BOSS", "FINANCE", "DOCK_CLERK", "KEEPER"))
	idem := mw.Idempotency(a.Locker, a.DB)

	staff.GET("/master/owners", a.list(a.Query.Owners))
	staff.GET("/master/skus", a.list(a.Query.Skus))
	staff.GET("/master/locations", a.list(a.Query.Locations))
	staff.GET("/master/rooms", a.list(a.Query.Rooms))
	staff.GET("/bi/overview", a.list(a.Query.Overview))
	staff.GET("/bi/room-heatmap/:roomId", a.list(a.Query.RoomHeatmap))
	staff.GET("/inventory/balances", a.list(a.Query.Balances))
	staff.GET("/inventory/ledger", a.list(a.Query.Ledger))

	dock := staff.Group("", mw.RequireRole("BOSS", "DOCK_CLERK"))
	dock.POST("/inbound/receive-putaway", idem, postJSON(func(c *gin.Context, r service.InboundReq) (*service.InboundResp, error) {
		r.IsInitInventory = false
		return a.Inv.ReceivePutaway(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))
	dock.POST("/inventory/init-assign", idem, postJSON(func(c *gin.Context, r service.InboundReq) (*service.InboundResp, error) {
		r.IsInitInventory = true
		return a.Inv.ReceivePutaway(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))
	dock.POST("/outbound/allocate-fefo", idem, postJSON(func(c *gin.Context, r service.AllocateReq) (*service.AllocateResp, error) {
		return a.Inv.AllocateFEFO(c.Request.Context(), r)
	}))
	dock.POST("/outbound/weigh-ship", idem, postJSON(func(c *gin.Context, r service.WeighShipReq) (*service.WeighShipResp, error) {
		return a.Inv.WeighShip(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))

	dock.POST("/outbound/cancel", idem, postJSON(func(c *gin.Context, r service.CancelReq) (*service.CancelResp, error) {
		return a.Inv.CancelOrder(c.Request.Context(), r)
	}))

	// 库内作业
	keeper := staff.Group("/inventory", mw.RequireRole("BOSS", "KEEPER", "DOCK_CLERK"))
	keeper.POST("/move", idem, postJSON(func(c *gin.Context, r service.MoveReq) (map[string]any, error) {
		return a.Inv.Move(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))
	keeper.POST("/cycle-adjust", idem, postJSON(func(c *gin.Context, r service.AdjustReq) (map[string]any, error) {
		return a.Inv.CycleAdjust(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))

	// 基础资料维护：冷间/库位/商品仅老板；货主合同老板+财务
	admin := staff.Group("/master", mw.RequireRole("BOSS"))
	admin.POST("/rooms", postJSON(func(c *gin.Context, r service.RoomReq) (map[string]any, error) {
		return a.Master.SaveRoom(c.Request.Context(), r)
	}))
	admin.POST("/locations", postJSON(func(c *gin.Context, r service.LocationReq) (map[string]any, error) {
		return a.Master.SaveLocation(c.Request.Context(), r)
	}))
	admin.POST("/locations/batch", postJSON(func(c *gin.Context, r service.GenerateLocsReq) (map[string]any, error) {
		return a.Master.GenerateLocations(c.Request.Context(), r)
	}))
	admin.POST("/skus", postJSON(func(c *gin.Context, r service.SkuReq) (map[string]any, error) {
		return a.Master.SaveSku(c.Request.Context(), r)
	}))
	staff.POST("/master/owners", mw.RequireRole("BOSS", "FINANCE"), postJSON(func(c *gin.Context, r service.OwnerReq) (map[string]any, error) {
		return a.Master.SaveOwner(c.Request.Context(), r)
	}))

	sys := staff.Group("/sys", mw.RequireRole("BOSS"))
	sys.GET("/users", a.list(a.Query.Users))
	sys.POST("/users", postJSON(func(c *gin.Context, r service.UserReq) (map[string]any, error) {
		return a.Master.SaveUser(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))

	// 3PL 月结
	bill := staff.Group("/billing", mw.RequireRole("BOSS", "FINANCE"))
	bill.GET("/statements", a.list(a.Query.Statements))
	bill.GET("/receipts", a.list(a.Query.Receipts))
	bill.POST("/statement/receive", idem, postJSON(func(c *gin.Context, r service.ReceiptReq) (*service.ReceiptResp, error) {
		return a.Bill.Receive(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))
	bill.POST("/statement/void", mw.RequireRole("BOSS"), postJSON(func(c *gin.Context, r service.VoidReq) (map[string]any, error) {
		return a.Bill.Void(c.Request.Context(), r)
	}))
	bill.POST("/statement/preview", postJSON(func(c *gin.Context, r service.StatementReq) (*service.Statement, error) {
		return a.Bill.Build(c.Request.Context(), r)
	}))
	bill.POST("/statement/issue", idem, postJSON(func(c *gin.Context, r service.StatementReq) (*service.Statement, error) {
		return a.Bill.Issue(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))

	// V2.0 温控与能耗
	staff.GET("/iot/rooms", a.list(a.Query.IoTRooms))
	staff.GET("/iot/series", a.list(a.Query.IoTSeries))
	staff.GET("/iot/alarms", a.list(a.Query.IoTAlarms))
	staff.GET("/iot/door-impact", a.list(a.Query.IoTDoorImpact))
	staff.GET("/iot/energy", a.list(a.Query.IoTEnergy))
	staff.GET("/iot/tariff", a.list(a.Query.Tariff))
	staff.POST("/iot/alarm/ack", mw.RequireRole("BOSS", "KEEPER"), postJSON(func(c *gin.Context, r service.AckReq) (map[string]any, error) {
		return a.IoT.Ack(c.Request.Context(), mw.ClaimsOf(c).UserID, r)
	}))
	admin.GET("/devices", a.list(a.Query.IoTDevices))
	admin.POST("/devices", postJSON(func(c *gin.Context, r service.DeviceReq) (map[string]any, error) {
		return a.IoT.CreateDevice(c.Request.Context(), r)
	}))
	admin.POST("/devices/rotate-token", postJSON(func(c *gin.Context, r struct {
		ID int64 `json:"id"`
	}) (map[string]any, error) {
		return a.IoT.RotateToken(c.Request.Context(), r.ID)
	}))

	boss := staff.Group("/bi", mw.RequireRole("BOSS", "FINANCE"))
	boss.GET("/scale-audit", a.list(a.Query.ScaleAudit))
	boss.GET("/batch-profit", a.list(func(c *gin.Context) (any, error) { return a.Profit.Batches(c.Request.Context()) }))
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
		c.JSON(400, gin.H{"error": "参数错误"})
		return
	}
	var id int64
	var hash, role, name string
	var owner *int64
	err := a.DB.QueryRow(c, `SELECT id, password_hash, role, display_name, owner_id FROM sys_user WHERE username=$1 AND status=1`, req.Username).
		Scan(&id, &hash, &role, &name, &owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil) {
		c.JSON(401, gin.H{"error": "用户名或密码错误"})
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
	c.JSON(200, gin.H{"token": tok, "role": role, "display_name": name})
}
