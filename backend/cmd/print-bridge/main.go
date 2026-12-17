// print-bridge 月台电脑本地静默打印桥：浏览器 → http://127.0.0.1:17890 → 条码机（TSPL 原始指令）。
//
// 环境变量：
//
//	PRINTER_TSPL     打印目标：tcp://192.168.1.50:9100（网口条码机）或设备/共享路径（/dev/usb/lp0、\\.\USB001、\\localhost\TSC）
//	ALLOWED_ORIGINS  允许调用的 WMS 页面来源，逗号分隔，如 http://wms.local,https://wms.example.com
//	PRINTER_ENCODING 打印机中文字库编码，默认 GBK（TSS24.BF2 等国产字库）；设为 UTF-8 则不转换
//	BRIDGE_ADDR      监听地址，默认 127.0.0.1:17890（只监听本机，禁止改成 0.0.0.0）
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/simplifiedchinese"
)

const maxJob = 1 << 20

type bridge struct {
	target  string
	origins map[string]bool
	enc     encoding.Encoding // nil = 原样透传
}

func (b *bridge) send(data []byte) error {
	if strings.HasPrefix(b.target, "tcp://") {
		conn, err := net.DialTimeout("tcp", strings.TrimPrefix(b.target, "tcp://"), 3*time.Second)
		if err != nil {
			return err
		}
		defer conn.Close()
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		_, err = conn.Write(data)
		return err
	}
	f, err := os.OpenFile(b.target, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(data)
	return err
}

// cors 只放行白名单来源；同时应答 Chrome 私有网络访问预检（公网页面访问 127.0.0.1 需要）。
func (b *bridge) cors(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin != "" && !b.origins[origin] {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return false
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return false
	}
	return true
}

func (b *bridge) handle(w http.ResponseWriter, r *http.Request) {
	if !b.cors(w, r) {
		return
	}
	switch r.URL.Path {
	case "/health":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "tspl": b.target != ""})
	case "/print/tspl":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if b.target == "" {
			http.Error(w, "PRINTER_TSPL 未配置", http.StatusServiceUnavailable)
			return
		}
		data, err := io.ReadAll(io.LimitReader(r.Body, maxJob+1))
		if err != nil || len(data) == 0 || len(data) > maxJob {
			http.Error(w, "打印数据为空或超过 1MB", http.StatusBadRequest)
			return
		}
		if b.enc != nil {
			if data, err = b.enc.NewEncoder().Bytes(data); err != nil {
				http.Error(w, "含打印机字库无法表示的字符", http.StatusBadRequest)
				return
			}
		}
		if err := b.send(data); err != nil {
			log.Printf("print failed: %v", err)
			http.Error(w, fmt.Sprintf("打印机通讯失败: %v", err), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func main() {
	addr := os.Getenv("BRIDGE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:17890"
	}
	if host, _, _ := net.SplitHostPort(addr); host != "127.0.0.1" && host != "localhost" {
		log.Fatal("BRIDGE_ADDR 只能监听本机 (127.0.0.1)")
	}
	b := &bridge{target: os.Getenv("PRINTER_TSPL"), origins: map[string]bool{}, enc: simplifiedchinese.GBK}
	if e := strings.ToUpper(os.Getenv("PRINTER_ENCODING")); e == "UTF-8" || e == "UTF8" {
		b.enc = nil
	}
	for _, o := range strings.Split(os.Getenv("ALLOWED_ORIGINS"), ",") {
		if o = strings.TrimSpace(o); o != "" {
			b.origins[o] = true
		}
	}
	if len(b.origins) == 0 {
		log.Fatal("必须配置 ALLOWED_ORIGINS（WMS 页面地址），防止其他网站驱动打印机")
	}
	log.Printf("print-bridge on %s → %q, origins=%v", addr, b.target, os.Getenv("ALLOWED_ORIGINS"))
	srv := &http.Server{Addr: addr, Handler: http.HandlerFunc(b.handle), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
