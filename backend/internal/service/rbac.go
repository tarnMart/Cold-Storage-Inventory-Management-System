package service

import (
	"context"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

// RoleService 角色与权限维护。防越权：非管理员只能授予自己拥有的权限，且不能改动自己所在的角色。
type RoleService struct {
	DB   *pgxpool.Pool
	RBAC *rbac.Store
}

type RoleReq struct {
	Code        string   `json:"code"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Perms       []string `json:"perms"`
	IsNew       bool     `json:"is_new"`
}

var roleCodeRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,23}$`)

func (s *RoleService) List(ctx context.Context) ([]map[string]any, error) {
	rows, err := s.DB.Query(ctx, `SELECT r.code, r.name, r.description, r.is_builtin, r.is_admin, r.updated_at,
		(SELECT COUNT(*) FROM sys_user u WHERE u.role=r.code) AS user_count,
		(SELECT COUNT(*) FROM sys_user u WHERE u.role=r.code AND u.status=1) AS active_users
		FROM sys_role r ORDER BY r.is_admin DESC, r.is_builtin DESC, r.created_at`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, pgx.RowToMap)
	if err != nil {
		return nil, err
	}
	for _, r := range out {
		r["perms"] = s.RBAC.Perms(r["code"].(string))
	}
	return out, nil
}

func (s *RoleService) Save(ctx context.Context, actorRole string, r RoleReq) (map[string]any, error) {
	r.Code, r.Name = strings.ToUpper(strings.TrimSpace(r.Code)), strings.TrimSpace(r.Name)
	if !roleCodeRe.MatchString(r.Code) {
		return nil, biz("角色编码须为 2~24 位大写字母、数字或下划线，且以字母开头")
	}
	if r.Name == "" {
		return nil, biz("角色名称不能为空")
	}
	perms := []string{}
	seen := map[string]bool{}
	for _, p := range r.Perms {
		if !rbac.Valid(p) {
			return nil, biz("未知权限点 %s", p)
		}
		if !seen[p] {
			seen[p] = true
			perms = append(perms, p)
		}
	}
	actorAdmin := s.RBAC.IsAdmin(actorRole)
	if r.Code == actorRole && !actorAdmin {
		return nil, biz("不能修改自己所在角色的权限")
	}
	if !actorAdmin {
		for _, p := range perms {
			if !s.RBAC.Has(actorRole, p) {
				return nil, biz("不能授予自己没有的权限：%s", permLabel(p))
			}
		}
	}
	err := inTx(ctx, s.DB, func(tx pgx.Tx) error {
		var admin bool
		err := tx.QueryRow(ctx, `SELECT is_admin FROM sys_role WHERE code=$1 FOR UPDATE`, r.Code).Scan(&admin)
		switch {
		case err == pgx.ErrNoRows:
			if !r.IsNew {
				return biz("角色不存在")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO sys_role (code, name, description) VALUES ($1,$2,NULLIF($3,''))`, r.Code, r.Name, r.Description); err != nil {
				return dbErr(err, "角色编码或名称")
			}
		case err != nil:
			return err
		case r.IsNew:
			return biz("角色编码 %s 已存在", r.Code)
		case admin:
			return biz("超级管理员角色拥有全部权限，不可修改")
		default:
			if _, err := tx.Exec(ctx, `UPDATE sys_role SET name=$2, description=NULLIF($3,''), updated_at=NOW() WHERE code=$1`, r.Code, r.Name, r.Description); err != nil {
				return dbErr(err, "角色名称")
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sys_role_permission WHERE role_code=$1`, r.Code); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO sys_role_permission (role_code, perm_code) SELECT $1, unnest($2::text[])`, r.Code, perms)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := s.RBAC.Reload(ctx); err != nil {
		return nil, err
	}
	return map[string]any{"code": r.Code, "perms": len(perms)}, nil
}

func (s *RoleService) Delete(ctx context.Context, actorRole, code string) (map[string]any, error) {
	var builtin bool
	var users int
	if err := s.DB.QueryRow(ctx, `SELECT is_builtin, (SELECT COUNT(*) FROM sys_user WHERE role=$1) FROM sys_role WHERE code=$1`, code).Scan(&builtin, &users); err != nil {
		return nil, biz("角色不存在")
	}
	if builtin {
		return nil, biz("内置角色不能删除")
	}
	if code == actorRole {
		return nil, biz("不能删除自己所在的角色")
	}
	if users > 0 {
		return nil, biz("还有 %d 个用户使用该角色（含停用），请先调整这些用户的角色", users)
	}
	if _, err := s.DB.Exec(ctx, `DELETE FROM sys_role WHERE code=$1`, code); err != nil {
		return nil, err
	}
	return map[string]any{"code": code}, s.RBAC.Reload(ctx)
}

func permLabel(code string) string {
	for _, p := range rbac.Catalog {
		if p.Code == code {
			return p.Label
		}
	}
	return code
}

// ChangePassword 本人改密：须验证旧密码。
func (s *RoleService) ChangePassword(ctx context.Context, uid int64, oldPw, newPw string) (map[string]any, error) {
	if len(newPw) < 8 {
		return nil, biz("新密码至少 8 位")
	}
	var hash string
	if err := s.DB.QueryRow(ctx, `SELECT password_hash FROM sys_user WHERE id=$1`, uid).Scan(&hash); err != nil {
		return nil, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(oldPw)) != nil {
		return nil, biz("原密码错误")
	}
	nh, err := bcrypt.GenerateFromPassword([]byte(newPw), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	_, err = s.DB.Exec(ctx, `UPDATE sys_user SET password_hash=$2 WHERE id=$1`, uid, string(nh))
	return map[string]any{"ok": true}, err
}

// verifyApprover 现场授权：校验授权人账号密码，且其角色拥有指定权限；返回授权人 ID。
func verifyApprover(ctx context.Context, q pgx.Tx, store *rbac.Store, username, password, perm string) (int64, error) {
	var id int64
	var hash, role string
	var status int
	err := q.QueryRow(ctx, `SELECT id, password_hash, role, status FROM sys_user WHERE username=$1`, username).Scan(&id, &hash, &role, &status)
	if err != nil || status != 1 || bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return 0, biz("授权人账号或密码错误")
	}
	if store == nil || !store.Has(role, perm) {
		return 0, biz("授权人没有「%s」权限", permLabel(perm))
	}
	return id, nil
}
