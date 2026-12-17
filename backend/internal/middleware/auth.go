package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/tarnMart/cold-chain-wms/backend/internal/rbac"
)

type Claims struct {
	UserID  int64  `json:"uid"`
	Role    string `json:"role"`
	OwnerID int64  `json:"oid,omitempty"` // 预留：货主自助门户的数据隔离
	jwt.RegisteredClaims
}

func IssueToken(secret []byte, uid int64, role string, ownerID int64) (string, error) {
	c := Claims{UserID: uid, Role: role, OwnerID: ownerID, RegisteredClaims: jwt.RegisteredClaims{
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(12 * time.Hour)),
	}}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(secret)
}

// Auth 校验令牌后以库里的用户状态与角色为准：停用、改角色在缓存 TTL（10 秒）内生效，不必等令牌过期。
func Auth(secret []byte, store *rbac.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		claims := &Claims{}
		_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return secret, nil },
			jwt.WithValidMethods([]string{"HS256"}))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "未登录或登录已过期"})
			return
		}
		role, active, err := store.User(c.Request.Context(), claims.UserID)
		if err != nil || !active {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "账号已停用或不存在"})
			return
		}
		claims.Role = role
		c.Set("claims", claims)
		c.Next()
	}
}

// RequirePerm 拥有任一权限点即放行。
func RequirePerm(store *rbac.Store, perms ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		cl := ClaimsOf(c)
		for _, p := range perms {
			if store.Has(cl.Role, p) {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "无权限：需要「" + label(perms[0]) + "」权限，请联系管理员分配"})
	}
}

func label(code string) string {
	for _, p := range rbac.Catalog {
		if p.Code == code {
			return p.Label
		}
	}
	return code
}

func ClaimsOf(c *gin.Context) *Claims { return c.MustGet("claims").(*Claims) }
