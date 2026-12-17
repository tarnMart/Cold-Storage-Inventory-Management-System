package service

import (
	"context"
	"time"
)

type clockKey struct{}

// WithClock 注入业务时间（仿真/补录用）。生产请求不注入，回落到系统时间。
func WithClock(ctx context.Context, now func() time.Time) context.Context {
	return context.WithValue(ctx, clockKey{}, now)
}

func nowFrom(ctx context.Context) time.Time {
	if f, ok := ctx.Value(clockKey{}).(func() time.Time); ok {
		return f()
	}
	return time.Now()
}
