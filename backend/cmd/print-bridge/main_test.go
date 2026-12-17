package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestBridge(t *testing.T) {
	out := filepath.Join(t.TempDir(), "lp0")
	if err := os.WriteFile(out, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	b := &bridge{target: out, origins: map[string]bool{"http://wms.local": true}}
	do := func(method, origin, body string) int {
		req := httptest.NewRequest(method, "/print/tspl", strings.NewReader(body))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		b.handle(w, req)
		return w.Code
	}
	if c := do(http.MethodPost, "http://evil.example", "PRINT 1"); c != http.StatusForbidden {
		t.Fatalf("陌生来源应拒绝, got %d", c)
	}
	if c := do(http.MethodOptions, "http://wms.local", ""); c != http.StatusNoContent {
		t.Fatalf("预检 %d", c)
	}
	if c := do(http.MethodPost, "http://wms.local", ""); c != http.StatusBadRequest {
		t.Fatalf("空数据 %d", c)
	}
	if c := do(http.MethodPost, "http://wms.local", "SIZE 100 mm,150 mm\nPRINT 1\n"); c != http.StatusNoContent {
		t.Fatalf("打印 %d", c)
	}
	got, _ := os.ReadFile(out)
	if !strings.Contains(string(got), "PRINT 1") {
		t.Fatal("数据未写入打印机")
	}
	// 中文按 GBK 下发
	b.enc = simplifiedchinese.GBK
	_ = os.WriteFile(out, nil, 0o600)
	if c := do(http.MethodPost, "http://wms.local", "冻牛腩"); c != http.StatusNoContent {
		t.Fatalf("中文打印 %d", c)
	}
	got, _ = os.ReadFile(out)
	if want, _ := simplifiedchinese.GBK.NewEncoder().String("冻牛腩"); string(got) != want {
		t.Fatalf("应为 GBK 字节, got % x", got)
	}

	// 网口条码机
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	recv := make(chan string, 1)
	go func() {
		c, _ := ln.Accept()
		buf := make([]byte, 64)
		n, _ := c.Read(buf)
		recv <- string(buf[:n])
		c.Close()
	}()
	b.target = "tcp://" + ln.Addr().String()
	if c := do(http.MethodPost, "http://wms.local", "PRINT 2"); c != http.StatusNoContent {
		t.Fatalf("TCP 打印 %d", c)
	}
	if s := <-recv; s != "PRINT 2" {
		t.Fatal(s)
	}
}
