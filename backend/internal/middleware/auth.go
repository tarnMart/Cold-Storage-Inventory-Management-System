package middleware

import (
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"

	"github.com/tarnMart/cold-chain-wms/backend/internal/i18n"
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

// TokenHeader 是浏览器端传令牌的请求头。部署在反向代理 / 预览网关之后时，Authorization 头可能被网关
// 当作自己的凭证截留或改写，所以前端用独立的头；Authorization: Bearer 仍兼容（脚本、第三方调用）。
const TokenHeader = "X-Auth-Token"

// AuthCode 标记"本系统判定的未登录"，前端只在看到它时才清除登录态，网关自己返回的 401 不会把用户踢下线。
const AuthCode = "WMS_AUTH"

func unauthorized(c *gin.Context, msg string) {
	c.Header("X-WMS-Auth", "required")
	c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": i18n.T(c.Request, msg), "code": AuthCode})
}

// Auth 校验令牌后以库里的用户状态与角色为准：停用、改角色在缓存 TTL（10 秒）内生效，不必等令牌过期。
func Auth(secret []byte, store *rbac.Store) gin.HandlerFunc {
	return func(c *gin.Context) {
		raw := c.GetHeader(TokenHeader)
		if raw == "" {
			raw = strings.TrimPrefix(c.GetHeader("Authorization"), "Bearer ")
		}
		claims := &Claims{}
		_, err := jwt.ParseWithClaims(raw, claims, func(*jwt.Token) (any, error) { return secret, nil },
			jwt.WithValidMethods([]string{"HS256"}))
		if err != nil {
			unauthorized(c, "未登录或登录已过期")
			return
		}
		role, active, err := store.User(c.Request.Context(), claims.UserID)
		if err != nil || !active {
			unauthorized(c, "账号已停用或不存在")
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
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": i18n.T(c.Request, "无权限：需要「"+label(perms[0])+"」权限，请联系管理员分配")})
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
