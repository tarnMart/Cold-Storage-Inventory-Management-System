package rbac

import "testing"

// 迁移脚本里的默认权限必须与代码目录一致，且都是合法权限点。
func TestBuiltinPermsValid(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range Catalog {
		if seen[p.Code] {
			t.Fatalf("权限点重复 %s", p.Code)
		}
		seen[p.Code] = true
	}
	for _, r := range Builtin {
		for _, p := range r.Perms {
			if !Valid(p) {
				t.Fatalf("%s 的默认权限 %s 不在目录里", r.Code, p)
			}
		}
	}
}
