package config

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// NewPool 创建连接池，并把会话时区设为园区时区：CURRENT_DATE、::date 转换、"今日"统计都按园区本地日界计算。
func NewPool(ctx context.Context, url, tz string) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	if tz != "" {
		cfg.ConnConfig.RuntimeParams["timezone"] = tz
	}
	return pgxpool.NewWithConfig(ctx, cfg)
}
