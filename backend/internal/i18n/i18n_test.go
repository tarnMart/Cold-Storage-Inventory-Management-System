package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestTranslate(t *testing.T) {
	cases := map[string]string{
		"用户名或密码错误": "Incorrect username or password",
		"第 3 行：商品要求 FROZEN，目标冷间为 CHILLED，禁止上架（化冻风险）": "Row 3: The product requires FROZEN but the target room is CHILLED; put-away is not allowed (thaw risk)",
		"托盘 B001-01: 可用库存不足":        "Pallet B001-01: Not enough available stock",
		"只有草稿可以审批（当前：已审批）":          "Only drafts can be approved (current: Approved)",
		"商品中心温度 -12.5℃ 超标，需主管授权后收货": "Core temperature -12.5℃ is out of range; supervisor authorization is required",
		"冷间名称不能为空":                  "Room name is required",
		"第 2 条湿度超出 0~100%":          "Reading 2: humidity outside 0~100%",
		"没有翻译的句子":                   "没有翻译的句子",
	}
	for zh, want := range cases {
		if got := Translate(zh); got != want {
			t.Errorf("Translate(%q)\n got  %q\n want %q", zh, got, want)
		}
	}
}

func TestLang(t *testing.T) {
	r, _ := http.NewRequest("GET", "/", nil)
	if Lang(r) != "zh" {
		t.Fatal("默认中文")
	}
	r.Header.Set("Accept-Language", "en-US,en;q=0.9")
	if Lang(r) != "en" {
		t.Fatal("Accept-Language en")
	}
	r.Header.Set("X-Lang", "zh")
	if T(r, "无权限") != "无权限" {
		t.Fatal("X-Lang 优先")
	}
}

// 每一条 biz(...) 业务错误格式串都要有英文。
func TestCatalogCoversBizMessages(t *testing.T) {
	dir := filepath.Join("..", "service")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var missing []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			name := ""
			switch fn := call.Fun.(type) {
			case *ast.Ident:
				name = fn.Name
			case *ast.SelectorExpr:
				name = fn.Sel.Name
			}
			if name != "biz" && name != "Sprintf" {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, _ := strconv.Unquote(lit.Value)
			if name == "Sprintf" && !strings.HasPrefix(s, "超出信用额度") { // Sprintf 只检查拼进 BizError 的那条
				return true
			}
			if strings.Trim(s, "%sdv: ") == "" { // 纯透传（biz("%s", err)）
				return true
			}
			if _, ok := catalog[s]; !ok {
				missing = append(missing, e.Name()+": "+s)
			}
			return true
		})
	}
	if len(missing) > 0 {
		t.Fatalf("%d 条业务错误缺少英文：\n%s", len(missing), strings.Join(missing, "\n"))
	}
}
