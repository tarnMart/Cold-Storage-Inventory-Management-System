package middleware

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"github.com/tarnMart/cold-chain-wms/backend/internal/i18n"
)

type bodyWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *bodyWriter) Write(b []byte) (int, error) { w.buf.Write(b); return w.ResponseWriter.Write(b) }

// Locker 防并发重复提交的短锁。多实例部署用 Redis；单机私有化可用进程内锁。
type Locker interface {
	TryLock(ctx context.Context, key string) bool
	Unlock(key string)
}

type RedisLocker struct{ R *redis.Client }

func (l RedisLocker) TryLock(ctx context.Context, key string) bool {
	ok, err := l.R.SetNX(ctx, "idem:"+key, 1, 60*time.Second).Result()
	return err == nil && ok
}
func (l RedisLocker) Unlock(key string) { l.R.Del(context.Background(), "idem:"+key) }

type LocalLocker struct{ m sync.Map }

func (l *LocalLocker) TryLock(_ context.Context, key string) bool {
	_, loaded := l.m.LoadOrStore(key, struct{}{})
	return !loaded
}
func (l *LocalLocker) Unlock(key string) { l.m.Delete(key) }

// Idempotency 过账接口强制 X-Idempotency-Key：
// Locker 挡住并发重复提交；成功响应落库 sys_idempotency，重放时原样返回（Redis 丢失也不重复过账）。
func Idempotency(locker Locker, db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		key := c.GetHeader("X-Idempotency-Key")
		if len(key) < 8 || len(key) > 64 {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"error": i18n.T(c.Request, "缺少或非法的 X-Idempotency-Key")})
			return
		}
		ctx := c.Request.Context()
		var code int
		var body []byte
		err := db.QueryRow(ctx, `SELECT status_code, response FROM sys_idempotency WHERE idem_key=$1`, key).Scan(&code, &body)
		if err == nil {
			c.Header("X-Idempotent-Replay", "true")
			c.Data(code, "application/json", body)
			c.Abort()
			return
		} else if !errors.Is(err, pgx.ErrNoRows) {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if !locker.TryLock(ctx, key) {
			c.AbortWithStatusJSON(http.StatusConflict, gin.H{"error": i18n.T(c.Request, "相同单据正在处理中，请勿重复提交")})
			return
		}
		defer locker.Unlock(key)

		w := &bodyWriter{ResponseWriter: c.Writer}
		c.Writer = w
		c.Next()
		if c.Writer.Status() < 300 && json.Valid(w.buf.Bytes()) {
			_, _ = db.Exec(context.Background(), `INSERT INTO sys_idempotency (idem_key, route, status_code, response) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
				key, c.FullPath(), c.Writer.Status(), w.buf.Bytes())
		}
	}
}
