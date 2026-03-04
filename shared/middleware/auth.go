package middleware

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/laundryos/shared/auth"
	apperrors "github.com/laundryos/shared/errors"
	"go.uber.org/zap"
)

const PrincipalKey = "principal"

// Auth validates the Firebase Bearer token and stores the Principal in context.
// checkRevoked=true for write routes, false for read routes.
func Auth(firebase *auth.FirebaseClient, checkRevoked bool, log *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		authHeader := c.GetHeader("Authorization")
		if authHeader == "" {
			respondError(c, apperrors.Unauthorized("Authorization header required"))
			return
		}

		if !strings.HasPrefix(authHeader, "Bearer ") {
			respondError(c, apperrors.Unauthorized("Authorization header must be Bearer token"))
			return
		}

		principal, err := firebase.VerifyToken(c.Request.Context(), authHeader, checkRevoked)
		if err != nil {
			log.Warn("token verification failed",
				zap.String("ip", c.ClientIP()),
				zap.Error(err),
			)
			// Always return 401 — never distinguish expired vs invalid.
			respondError(c, apperrors.Unauthorized("invalid or expired token"))
			return
		}

		c.Set(PrincipalKey, principal)
		c.Next()
	}
}

// RequirePermission checks that the authenticated principal holds the required permission.
func RequirePermission(permission string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetPrincipal(c)
		if principal == nil {
			respondError(c, apperrors.Unauthorized("authentication required"))
			return
		}

		if !principal.HasPermission(permission) {
			respondError(c, apperrors.Forbidden(
				"permission denied: "+permission+" required",
			))
			return
		}

		c.Next()
	}
}

// RequireRoles checks the principal is one of the given roles.
func RequireRoles(roles ...string) gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetPrincipal(c)
		if principal == nil {
			respondError(c, apperrors.Unauthorized("authentication required"))
			return
		}

		for _, role := range roles {
			if principal.Role == role {
				c.Next()
				return
			}
		}

		respondError(c, apperrors.Forbidden("insufficient role"))
	}
}

// GetPrincipal extracts the Principal from Gin context.
// Returns nil if not authenticated (should not happen after Auth middleware).
func GetPrincipal(c *gin.Context) *auth.Principal {
	v, exists := c.Get(PrincipalKey)
	if !exists {
		return nil
	}
	p, _ := v.(*auth.Principal)
	return p
}

// Tenant injects org_id and store_id from the authenticated principal
// into the request context for downstream use.
func Tenant() gin.HandlerFunc {
	return func(c *gin.Context) {
		principal := GetPrincipal(c)
		if principal != nil {
			c.Set("org_id", principal.OrgID)
			c.Set("store_id", principal.StoreID)
		}
		c.Next()
	}
}

// respondError writes a Problem Details (RFC 9457) error response and aborts.
func respondError(c *gin.Context, err *apperrors.AppError) {
	body := gin.H{
		"type":    "https://api.laundryos.com/errors/" + strings.ToLower(err.Code),
		"title":   err.Message,
		"status":  err.StatusCode,
		"detail":  err.Error(),
		"traceId": c.GetHeader("X-Trace-ID"),
	}
	if len(err.Fields) > 0 {
		body["errors"] = err.Fields
	}
	c.AbortWithStatusJSON(err.StatusCode, body)
}

// RequestID attaches a unique trace ID to every request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := c.GetHeader("X-Trace-ID")
		if traceID == "" {
			traceID = generateTraceID()
		}
		c.Set("trace_id", traceID)
		c.Header("X-Trace-ID", traceID)
		c.Next()
	}
}

// CORS sets permissive CORS headers for development.
// In production, restrict AllowOrigins to your frontend domains.
func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Trace-ID, Idempotency-Key")

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func generateTraceID() string {
	// Use crypto/rand in production — simplified here
	return "trace-" + randomHex(16)
}

func randomHex(n int) string {
	const hex = "0123456789abcdef"
	b := make([]byte, n)
	for i := range b {
		b[i] = hex[i%16] // simplified; use crypto/rand in production
	}
	return string(b)
}
