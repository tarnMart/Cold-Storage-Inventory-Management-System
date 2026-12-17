//go:build integration

package service

import (
	"context"
	"errors"
	"sort"
	"testing"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

func TestRBAC(t *testing.T) {
	db := setupDB(t)
	defer db.Close()
	ctx := context.Background()
	store := rbac.NewStore(db)
	if err := store.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	var be *BizError
	isBiz := func(err error) bool { return errors.As(err, &be) }

	// 迁移里的内置角色默认权限必须与代码保持一致
	for _, r := range rbac.Builtin {
		want := append([]string(nil), r.Perms...)
		if r.Admin {
			want = rbac.All()
		}
		got := store.Perms(r.Code)
		sort.Strings(want)
		sort.Strings(got)
		if len(want) != len(got) {
			t.Fatalf("%s 权限与代码不一致: db=%v code=%v", r.Code, got, want)
		}
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("%s 权限与代码不一致: db=%v code=%v", r.Code, got, want)
			}
		}
	}

	rs := &RoleService{DB: db, RBAC: store}
	ms := &MasterService{DB: db, RBAC: store}

	// 老板新建自定义角色：质检员
	if _, err := rs.Save(ctx, "BOSS", RoleReq{Code: "qc", Name: "质检员", Perms: []string{"inventory.view", "inbound.temp_override", "inbound.temp_override"}, IsNew: true}); err != nil {
		t.Fatal(err)
	}
	if !store.Has("QC", "inbound.temp_override") || store.Has("QC", "billing.view") || len(store.Perms("QC")) != 2 {
		t.Fatalf("自定义角色权限 %v", store.Perms("QC"))
	}
	for name, req := range map[string]RoleReq{
		"重复编码":    {Code: "QC", Name: "质检2", IsNew: true},
		"非法编码":    {Code: "1x", Name: "x", IsNew: true},
		"未知权限点":   {Code: "QC", Name: "质检员", Perms: []string{"nuke.all"}},
		"修改超级管理员": {Code: "BOSS", Name: "老板", Perms: []string{"inventory.view"}},
	} {
		if _, err := rs.Save(ctx, "BOSS", req); !isBiz(err) {
			t.Fatalf("%s 应拒绝: %v", name, err)
		}
	}

	// 一个有 sys.role 的非管理员（人事主管）：不能授予自己没有的权限、不能改自己的角色
	if _, err := rs.Save(ctx, "BOSS", RoleReq{Code: "HR", Name: "人事主管", Perms: []string{"sys.role", "sys.user", "inventory.view", "inbound.temp_override"}, IsNew: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := rs.Save(ctx, "HR", RoleReq{Code: "QC", Name: "质检员", Perms: []string{"inventory.view", "billing.void"}}); !isBiz(err) {
		t.Fatal("不能授予自己没有的权限")
	}
	if _, err := rs.Save(ctx, "HR", RoleReq{Code: "HR", Name: "人事主管", Perms: []string{"sys.role"}}); !isBiz(err) {
		t.Fatal("不能修改自己所在角色")
	}
	if _, err := rs.Save(ctx, "HR", RoleReq{Code: "QC", Name: "质检员", Perms: []string{"inventory.view"}}); err != nil {
		t.Fatalf("在自己权限范围内调整其他角色应允许: %v", err)
	}

	// 用户分配
	hr, err := ms.SaveUser(ctx, 1, UserReq{Username: "hr1", DisplayName: "人事", Role: "HR", Password: "password123"})
	if err != nil {
		t.Fatal(err)
	}
	hrID := hr["id"].(int64)
	if _, err := ms.SaveUser(ctx, 1, UserReq{Username: "x1", DisplayName: "x", Role: "NOPE", Password: "password123"}); !isBiz(err) {
		t.Fatal("不存在的角色应拒绝")
	}
	if _, err := ms.SaveUser(ctx, hrID, UserReq{Username: "b2", DisplayName: "二老板", Role: "BOSS", Password: "password123"}); !isBiz(err) {
		t.Fatal("非管理员不能创建超级管理员")
	}
	if _, err := ms.SaveUser(ctx, hrID, UserReq{Username: "f2", DisplayName: "财务2", Role: "FINANCE", Password: "password123"}); !isBiz(err) {
		t.Fatal("财务角色含人事主管没有的权限，不能分配")
	}
	if _, err := ms.SaveUser(ctx, hrID, UserReq{ID: hrID, Username: "hr1", DisplayName: "人事", Role: "QC"}); !isBiz(err) {
		t.Fatal("不能改自己的角色")
	}
	if _, err := ms.SaveUser(ctx, hrID, UserReq{ID: 2, Username: "dock1", DisplayName: "磅房-小王", Role: "QC"}); !isBiz(err) {
		t.Fatal("不能调整权限超过自己的用户（dock1 原角色含出库等权限）")
	}
	if _, err := ms.SaveUser(ctx, 1, UserReq{ID: 1, Username: "boss", DisplayName: "老板", Role: "BOSS", Status: 2}); !isBiz(err) {
		t.Fatal("不能停用自己")
	}
	b2, _ := ms.SaveUser(ctx, 1, UserReq{Username: "boss2", DisplayName: "二老板", Role: "BOSS", Password: "password123"})
	if _, err := ms.SaveUser(ctx, b2["id"].(int64), UserReq{ID: 1, Username: "boss", DisplayName: "老板", Role: "BOSS", Status: 2}); err != nil {
		t.Fatalf("还有其他管理员时可以停用: %v", err)
	}
	if _, err := ms.SaveUser(ctx, 1, UserReq{ID: b2["id"].(int64), Username: "boss2", DisplayName: "二老板", Role: "FINANCE"}); !isBiz(err) {
		t.Fatal("最后一个启用的超级管理员不能降级")
	}
	// 停用立即生效（缓存已失效）
	if _, active, _ := store.User(ctx, 1); active {
		t.Fatal("停用后应立即失效")
	}
	if _, err := ms.SaveUser(ctx, b2["id"].(int64), UserReq{ID: 1, Username: "boss", DisplayName: "老板", Role: "BOSS", Status: 1}); err != nil {
		t.Fatal(err)
	}

	// 删除角色：使用中 / 内置 不能删
	if _, err := rs.Delete(ctx, "BOSS", "HR"); !isBiz(err) {
		t.Fatal("有用户的角色不能删")
	}
	if _, err := rs.Delete(ctx, "BOSS", "KEEPER"); !isBiz(err) {
		t.Fatal("内置角色不能删")
	}
	if _, err := rs.Delete(ctx, "BOSS", "QC"); err != nil || store.Has("QC", "inventory.view") {
		t.Fatalf("删除空角色 %v", err)
	}

	// 超温收货授权：磅房（dock1, id=2）没有该权限
	inv := &InventoryService{DB: db, RBAC: store}
	warm := func(u, p string) InboundReq {
		return InboundReq{OwnerID: 1, SkuID: 1, OrderNo: "IN-W", ProdDate: "2026-12-01", CargoCenterTempC: -8, SupervisorApproved: true,
			ApproverUsername: u, ApproverPassword: p, Lines: []InboundLine{{LocationID: 1, Qty: 10, GrossKg: d("260")}}}
	}
	if _, err := inv.ReceivePutaway(ctx, 2, warm("", "")); !isBiz(err) {
		t.Fatal("只勾选授权、无授权人应拒绝")
	}
	if _, err := inv.ReceivePutaway(ctx, 2, warm("boss", "wrong")); !isBiz(err) {
		t.Fatal("授权人密码错误应拒绝")
	}
	if _, err := inv.ReceivePutaway(ctx, 2, warm("dock1", "admin123")); !isBiz(err) {
		t.Fatal("授权人无权限应拒绝")
	}
	if _, err := inv.ReceivePutaway(ctx, 2, warm("boss", "admin123")); err != nil {
		t.Fatal(err)
	}
	if by := scalar[int64](t, db, `SELECT temp_override_by FROM inv_batch WHERE inbound_order_no='IN-W'`); by != 1 {
		t.Fatalf("授权人应记为老板 id=1，实际 %d", by)
	}
}
