// Package i18n 把面向用户的提示按请求语言输出。源码里的文案一律写中文；英文见 en.go。
//
// 业务错误多为 fmt 格式化后再层层包装的（如 "第 %d 行：%s"，%s 又是一条领域错误），
// 所以翻译按"已格式化的消息"进行：先查整句，再用各中文格式串生成的正则去匹配，
// 匹配到的 %s / %v 片段递归翻译后，套进对应的英文格式串。
package i18n

import (
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
)

type pattern struct {
	re    *regexp.Regexp
	en    string
	verbs []byte // 每个占位符的动词，s/v 递归翻译
}

var patterns []pattern

var verbRe = regexp.MustCompile(`%(?:\.\d+)?[sdvf]|%%`)

func init() {
	for zh, en := range catalog {
		if !verbRe.MatchString(zh) {
			continue
		}
		var b strings.Builder
		var verbs []byte
		last := 0
		for _, loc := range verbRe.FindAllStringIndex(zh, -1) {
			b.WriteString(regexp.QuoteMeta(zh[last:loc[0]]))
			v := zh[loc[0]:loc[1]]
			switch {
			case v == "%%":
				b.WriteString("%")
			case strings.HasSuffix(v, "d"):
				b.WriteString(`(-?\d+)`)
				verbs = append(verbs, 'd')
			case strings.HasSuffix(v, "f"):
				b.WriteString(`(-?[\d.]+)`)
				verbs = append(verbs, 'f')
			default:
				b.WriteString(`(.*?)`)
				verbs = append(verbs, 's')
			}
			last = loc[1]
		}
		b.WriteString(regexp.QuoteMeta(zh[last:]))
		// 英文格式串里的动词统一换成 %s：填入的是捕获到（或已翻译）的文本
		patterns = append(patterns, pattern{re: regexp.MustCompile("^" + b.String() + "$"), en: verbRe.ReplaceAllStringFunc(en, func(v string) string {
			if v == "%%" {
				return v
			}
			return "%s"
		}), verbs: verbs})
	}
	// 字面部分越长越具体，优先匹配
	sort.Slice(patterns, func(i, j int) bool { return len(patterns[i].re.String()) > len(patterns[j].re.String()) })
}

// Translate 返回 msg 的英文；不认识的原样返回。
func Translate(msg string) string {
	if msg == "" {
		return msg
	}
	if en, ok := catalog[msg]; ok {
		return en
	}
	for _, p := range patterns {
		m := p.re.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		args := make([]any, len(m)-1)
		for i, g := range m[1:] {
			if p.verbs[i] == 's' {
				g = Translate(g)
			}
			args[i] = g
		}
		return capFirst(fmt.Sprintf(p.en, args...))
	}
	return msg
}

func capFirst(s string) string {
	if s != "" && s[0] >= 'a' && s[0] <= 'z' {
		return strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

// Lang 取请求语言：前端发 X-Lang；脚本可用 Accept-Language。默认中文。
func Lang(r *http.Request) string {
	if l := r.Header.Get("X-Lang"); l != "" {
		if strings.HasPrefix(strings.ToLower(l), "en") {
			return "en"
		}
		return "zh"
	}
	if strings.HasPrefix(strings.ToLower(r.Header.Get("Accept-Language")), "en") {
		return "en"
	}
	return "zh"
}

// T 按请求语言输出 msg。
func T(r *http.Request, msg string) string {
	if Lang(r) == "en" {
		return Translate(msg)
	}
	return msg
}
