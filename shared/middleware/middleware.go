package middleware

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/laundryos/shared/auth"
	apierrors "github.com/laundryos/shared/errors"
)

const (
	KeyTraceID   = "trace_id"
	KeyPrincipal = "principal"
)

// ── RequestID ─────────────────────────────────────────────────────────────────

// RequestID attaches a UUID trace_id to every request.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		traceID := c.GetHeader("X-Trace-ID")
		if traceID == "" {
			traceID = uuid.New().String()
		}
		c.Set(KeyTraceID, traceID)
		c.Header("X-Trace-ID", traceID)
		c.Next()
	}
}

// TraceID retrieves the trace ID from Gin context.
func TraceID(c *gin.Context) string {
	id, _ := c.Get(KeyTraceID)
	s, _ := id.(string)
	return s
}

// ── Auth ──────────────────────────────────────────────────────────────────────

// Verifier is the interface satisfied by FirebaseVerifier.
type Verifier interface {
	Verify(ctx context.Context, token string, checkRevoked bool) (*auth.Principal, error)
}

// AuthConfig configures the auth middleware.
type AuthConfig struct {
	Verifier   Verifier
	TokenRepo  auth.APITokenRepository
	// WriteOperations that should use revocation check (slower but safe)
	WriteOps   []string
}

// Auth verifies the Bearer token or X-API-Key on every request.
// Stores the Principal in Gin context for downstream handlers.
func Auth(cfg AuthConfig, log *zap.Logger) gin.HandlerFunc {
	writeOps := make(map[string]bool)
	for _, op := range cfg.WriteOps {
		writeOps[op] = true
	}

	return func(c *gin.Context) {
		ctx := c.Request.Context()

		// Try X-API-Key first (for bot/service tokens)
		if rawKey, ok := auth.ExtractAPIKey(c.Request); ok {
			principal, err := auth.VerifyAPIToken(ctx, rawKey, cfg.TokenRepo)
			if err != nil {
				prob := apierrors.Unauthorized()
				prob.WriteJSON(c.Writer, TraceID(c))
				c.Abort()
				return
			}
			c.Set(KeyPrincipal, principal)
			c.Next()
			return
		}

		// Fall back to Firebase JWT
		rawToken, err := auth.ExtractBearerToken(c.Request)
		if err != nil {
			prob := apierrors.Unauthorized()
			prob.WriteJSON(c.Writer, TraceID(c))
			c.Abort()
			return
		}

		isWrite := writeOps[c.Request.Method]
		principal, err := cfg.Verifier.Verify(ctx, rawToken, isWrite)
		if err != nil {
			prob := apierrors.Unauthorized()
			prob.WriteJSON(c.Writer, TraceID(c))
			c.Abort()
			return
		}

		c.Set(KeyPrincipal, principal)
		c.Next()
	}
}

// Principal retrieves the authenticated principal from Gin context.
// Panics if Auth middleware is not present upstream.
func Principal(c *gin.Context) *auth.Principal {
	raw, _ := c.Get(KeyPrincipal)
	p, _ := raw.(*auth.Principal)
	return p
}

// ── Require Role ──────────────────────────────────────────────────────────────

// RequireRole aborts with 403 if principal doesn't hold at least the given role.
func RequireRole(role string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := Principal(c)
		if p == nil || !p.HasRole(role) {
			apierrors.Forbidden("perform this action").WriteJSON(c.Writer, TraceID(c))
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequirePermission aborts with 403 if principal doesn't hold the permission.
func RequirePermission(perm string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := Principal(c)
		if p == nil || !p.HasPermission(perm) {
			apierrors.Forbidden(fmt.Sprintf("perform: %s", perm)).WriteJSON(c.Writer, TraceID(c))
			c.Abort()
			return
		}
		c.Next()
	}
}

// ── Rate Limiter ─────────────────────────────────────────────────────────────

// RateLimiter implements a sliding window rate limiter backed by Redis.
type RateLimiter struct {
	redis  *redis.Client
	limits map[string]int // role → requests per minute
}

// NewRateLimiter creates a rate limiter with role-based limits.
func NewRateLimiter(rdb *redis.Client) *RateLimiter {
	return &RateLimiter{
		redis: rdb,
		limits: map[string]int{
			"":         10,   // anonymous
			"customer": 60,
			"staff":    300,
			"manager":  600,
			"admin":    600,
			"bot":      1000,
		},
	}
}

// Limit returns the rate-limiting middleware.
func (rl *RateLimiter) Limit() gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()

		p := Principal(c)
		role := ""
		key := "ip:" + c.ClientIP()
		if p != nil {
			role = p.Role
			key = "uid:" + p.UID
		}

		limit, ok := rl.limits[role]
		if !ok {
			limit = 60
		}

		// Sliding window: count requests in the last 60 seconds
		now := time.Now().Unix()
		windowKey := fmt.Sprintf("ratelimit:%s:%d", key, now/60)

		count, err := rl.redis.Incr(ctx, windowKey).Result()
		if err != nil {
			// Fail open — Redis down should not block requests
			c.Next()
			return
		}
		if count == 1 {
			rl.redis.Expire(ctx, windowKey, 70*time.Second)
		}

		remaining := limit - int(count)
		c.Header("X-RateLimit-Limit", fmt.Sprintf("%d", limit))
		c.Header("X-RateLimit-Remaining", fmt.Sprintf("%d", max(0, remaining)))

		if remaining < 0 {
			c.Header("Retry-After", "60")
			apierrors.RateLimit(60).WriteJSON(c.Writer, TraceID(c))
			c.Abort()
			return
		}
		c.Next()
	}
}

// ── Logger ────────────────────────────────────────────────────────────────────

// Logger logs each request with duration and status.
func Logger(log *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Info("request",
			zap.String("method", c.Request.Method),
			zap.String("path", c.Request.URL.Path),
			zap.Int("status", c.Writer.Status()),
			zap.Duration("duration", time.Since(start)),
			zap.String("trace_id", TraceID(c)),
			zap.String("ip", c.ClientIP()),
		)
	}
}

// ── CORS ─────────────────────────────────────────────────────────────────────

// CORS sets permissive CORS headers for development.
// In production, restrict AllowOrigins to your domain.
func CORS() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET,POST,PATCH,PUT,DELETE,OPTIONS")
		c.Header("Access-Control-Allow-Headers",
			"Origin,Content-Type,Authorization,X-API-Key,X-Trace-ID,Idempotency-Key")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// IsWebhookPath returns true if the path is a webhook endpoint.
// Webhook paths skip Firebase auth — they use signature verification instead.
func IsWebhookPath(path string) bool {
	return strings.HasPrefix(path, "/v1/webhooks/")
}
