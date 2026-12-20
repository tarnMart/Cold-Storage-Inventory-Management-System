package xlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestWrite(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, Sheet{Name: "收发存", FreezeRows: 1, Widths: []float64{20, 10},
		Rows: [][]Cell{{Bold{"商品"}, Bold{"件数"}}, {"冻牛腩 <25kg>", 120}, {"合计 & 小计", 3.5}, {nil, int64(7)}}}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var sheet string
	for _, f := range zr.File {
		if f.Name == "xl/worksheets/sheet1.xml" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			sheet = string(b)
		}
	}
	for _, want := range []string{`<c r="A1" t="inlineStr" s="1">`, `冻牛腩 &lt;25kg&gt;`, `<c r="B2"><v>120</v></c>`, `<c r="B3"><v>3.5</v></c>`, `合计 &amp; 小计`, `state="frozen"`, `<c r="B4"><v>7</v></c>`} {
		if !strings.Contains(sheet, want) {
			t.Fatalf("sheet missing %q:\n%s", want, sheet)
		}
	}
	if colName(0) != "A" || colName(25) != "Z" || colName(26) != "AA" || colName(27) != "AB" {
		t.Fatal("column names")
	}
}
