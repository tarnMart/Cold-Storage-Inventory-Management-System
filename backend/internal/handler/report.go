package handler

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/tarnMart/cold-chain-wms/backend/internal/i18n"
	mw "github.com/tarnMart/cold-chain-wms/backend/internal/middleware"
	"github.com/tarnMart/cold-chain-wms/backend/internal/service"
	"github.com/tarnMart/cold-chain-wms/backend/internal/xlsx"
)

// 收发存栏目名（与前端一致）
var movementLabels = map[string]string{
	"open": "期初", "in_purchase": "采购 / 代管入库", "in_return": "客户退回", "out_sales": "销售 / 代管出库",
	"out_supplier": "退供应商", "out_damage": "质检报损", "out_shrink": "自然干耗", "adjust": "盘点调整", "other": "其他", "close": "期末",
}

func (a *API) movementReq(c *gin.Context) (service.MovementReq, error) {
	parse := func(name string) (time.Time, error) {
		t, err := time.ParseInLocation("2006-01-02", c.Query(name), time.Local)
		if err != nil {
			return t, &service.BizError{Msg: "日期格式应为 YYYY-MM-DD"}
		}
		return t, nil
	}
	from, err := parse("from")
	if err != nil {
		return service.MovementReq{}, err
	}
	to, err := parse("to")
	if err != nil {
		return service.MovementReq{}, err
	}
	var owner int64
	fmt.Sscan(c.Query("owner_id"), &owner)
	return service.MovementReq{From: from, To: to, GroupBy: c.Query("group_by"), OwnerID: owner, OnlyMove: c.Query("only_move") == "1",
		ShowCost: a.RBAC.Has(mw.ClaimsOf(c).Role, "profit.view")}, nil
}

func (a *API) stockMovement(c *gin.Context) {
	r, err := a.movementReq(c)
	if err != nil {
		fail(c, err)
		return
	}
	v, err := a.Report.StockMovement(c.Request.Context(), r)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, v)
}

func (a *API) stockMovementDetail(c *gin.Context) {
	r, err := a.movementReq(c)
	if err != nil {
		fail(c, err)
		return
	}
	var sku, batch int64
	fmt.Sscan(c.Query("sku_id"), &sku)
	fmt.Sscan(c.Query("batch_id"), &batch)
	v, err := a.Report.MovementDetail(c.Request.Context(), r.From, r.To, r.OwnerID, sku, batch, r.ShowCost)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"items": v})
}

// stockMovementXLSX 导出 Excel：表头按请求语言，数值为数字单元格，末行合计。
func (a *API) stockMovementXLSX(c *gin.Context) {
	r, err := a.movementReq(c)
	if err != nil {
		fail(c, err)
		return
	}
	v, err := a.Report.StockMovement(c.Request.Context(), r)
	if err != nil {
		fail(c, err)
		return
	}
	T := func(s string) string { // 表头首字母大写（目录里字段名多为句中小写）
		v := i18n.T(c.Request, s)
		if v != "" && v[0] >= 'a' && v[0] <= 'z' {
			v = string(v[0]-32) + v[1:]
		}
		return v
	}
	head := []xlsx.Cell{xlsx.Bold{V: T("货主")}}
	widths := []float64{22}
	if v.GroupBy != "owner" {
		head = append(head, xlsx.Bold{V: T("商品编码")}, xlsx.Bold{V: T("商品名称")})
		widths = append(widths, 16, 24)
	}
	if v.GroupBy == "batch" {
		head = append(head, xlsx.Bold{V: T("批次")}, xlsx.Bold{V: T("到期日")})
		widths = append(widths, 26, 12)
	}
	sections := append(append([]string{"open"}, v.BucketKeys...), "other", "close")
	for _, s := range sections {
		head = append(head, xlsx.Bold{V: T(movementLabels[s]) + " · " + T("件数")}, xlsx.Bold{V: T(movementLabels[s]) + " · " + T("重量 kg")})
		widths = append(widths, 10, 13)
		if v.ShowCost {
			head = append(head, xlsx.Bold{V: T(movementLabels[s]) + " · " + T("成本 元")})
			widths = append(widths, 13)
		}
	}
	if v.ShowCost {
		head = append(head, xlsx.Bold{V: T("销售收入 元")})
		widths = append(widths, 14)
	}
	head = append(head, xlsx.Bold{V: T("账实核对")})
	widths = append(widths, 10)

	pick := func(row *service.MovementRow, s string) service.Qty {
		switch s {
		case "open":
			return row.Open
		case "close":
			return row.Close
		case "other":
			return row.Other
		}
		return *row.Buckets[s]
	}
	line := func(row *service.MovementRow, total bool) []xlsx.Cell {
		out := []xlsx.Cell{row.OwnerName}
		if total {
			out[0] = xlsx.Bold{V: T("合计")}
		}
		if v.GroupBy != "owner" {
			out = append(out, row.SkuCode, row.SkuName)
		}
		if v.GroupBy == "batch" {
			out = append(out, row.BatchNo, row.ExpDate)
		}
		for _, s := range sections {
			q := pick(row, s)
			out = append(out, q.Qty, q.Kg)
			if v.ShowCost {
				if q.Cost != nil {
					out = append(out, *q.Cost)
				} else {
					out = append(out, nil)
				}
			}
		}
		if v.ShowCost {
			if row.SalesAmount != nil {
				out = append(out, *row.SalesAmount)
			} else {
				out = append(out, nil)
			}
		}
		if row.Reconciled {
			out = append(out, "✓")
		} else {
			out = append(out, T("不一致"))
		}
		return out
	}
	rows := [][]xlsx.Cell{{xlsx.Bold{V: T("收发存汇总") + "  " + v.From + " ~ " + v.To}}, {}, head}
	for _, row := range v.Rows {
		rows = append(rows, line(row, false))
	}
	rows = append(rows, line(v.Total, true))
	var buf bytes.Buffer
	if err := xlsx.Write(&buf, xlsx.Sheet{Name: T("收发存汇总"), Rows: rows, FreezeRows: 3, Widths: widths}); err != nil {
		fail(c, err)
		return
	}
	name := fmt.Sprintf("%s_%s_%s.xlsx", T("收发存汇总"), v.From, v.To)
	c.Header("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
	c.Data(http.StatusOK, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", buf.Bytes())
}
