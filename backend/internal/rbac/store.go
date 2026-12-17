package rbac

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Store 运行时权限缓存：角色 → 权限集合（变更后 Reload），用户 → 角色/状态（短 TTL，保证停用、改角色及时生效）。
type Store struct {
	DB *pgxpool.Pool

	mu    sync.RWMutex
	roles map[string]roleEntry
	users map[int64]userEntry
	TTL   time.Duration
}

type roleEntry struct {
	name  string
	admin bool
	perms map[string]bool
}

type userEntry struct {
	role   string
	active bool
	at     time.Time
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{DB: db, users: map[int64]userEntry{}, TTL: 10 * time.Second}
}

func (s *Store) Reload(ctx context.Context) error {
	rows, err := s.DB.Query(ctx, `SELECT r.code, r.name, r.is_admin, p.perm_code FROM sys_role r LEFT JOIN sys_role_permission p ON p.role_code=r.code`)
	if err != nil {
		return err
	}
	defer rows.Close()
	m := map[string]roleEntry{}
	for rows.Next() {
		var code, name string
		var admin bool
		var perm *string
		if err := rows.Scan(&code, &name, &admin, &perm); err != nil {
			return err
		}
		e, ok := m[code]
		if !ok {
			e = roleEntry{name: name, admin: admin, perms: map[string]bool{}}
		}
		if perm != nil {
			e.perms[*perm] = true
		}
		m[code] = e
	}
	if err := rows.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.roles = m
	s.users = map[int64]userEntry{}
	s.mu.Unlock()
	return nil
}

// InvalidateUser 用户改角色 / 停用 / 改密后立即失效其缓存。
func (s *Store) InvalidateUser(id int64) {
	s.mu.Lock()
	delete(s.users, id)
	s.mu.Unlock()
}

// User 返回用户当前角色与是否启用（以库为准，不信任令牌里的角色）。
func (s *Store) User(ctx context.Context, id int64) (role string, active bool, err error) {
	s.mu.RLock()
	e, ok := s.users[id]
	s.mu.RUnlock()
	if ok && time.Since(e.at) < s.TTL {
		return e.role, e.active, nil
	}
	var status int
	if err := s.DB.QueryRow(ctx, `SELECT role, status FROM sys_user WHERE id=$1`, id).Scan(&role, &status); err != nil {
		return "", false, err
	}
	s.mu.Lock()
	s.users[id] = userEntry{role: role, active: status == 1, at: time.Now()}
	s.mu.Unlock()
	return role, status == 1, nil
}

func (s *Store) Has(role, perm string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.roles[role]
	return ok && (e.admin || e.perms[perm])
}

func (s *Store) IsAdmin(role string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.roles[role].admin
}

func (s *Store) RoleName(role string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if e, ok := s.roles[role]; ok {
		return e.name
	}
	return role
}

// Perms 角色拥有的权限点（管理员返回全部），按目录顺序。
func (s *Store) Perms(role string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e := s.roles[role]
	out := []string{}
	for _, p := range Catalog {
		if e.admin || e.perms[p.Code] {
			out = append(out, p.Code)
		}
	}
	return out
}
