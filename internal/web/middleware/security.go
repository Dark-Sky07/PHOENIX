package middleware

import (
	"crypto/rand"
	"encoding/base64"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Dark-Sky07/phoenix/internal/web/session"

	"github.com/gin-gonic/gin"
)

// SecurityHeadersMiddleware adds browser hardening headers to panel responses.
func SecurityHeadersMiddleware(directHTTPS bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		nonce := newCSPNonce()
		c.Set("csp_nonce", nonce)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self' 'nonce-"+nonce+"'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self' data:; connect-src 'self' ws: wss:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
		if directHTTPS {
			c.Header("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		c.Next()
	}
}

// MaxRequestBodyBytes bounds ordinary JSON/form request parsing. A database
// restore has a dedicated 512 MiB limit in its controller and is the only
// intentionally large request path.
const MaxRequestBodyBytes int64 = 16 << 20

// RequestBodyLimitMiddleware caps request bodies before Gin binders allocate
// them. This protects both public endpoints and authenticated panel APIs from
// oversized JSON or form requests; MaxBytesReader also covers chunked bodies
// whose Content-Length cannot be checked up front.
func RequestBodyLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body == nil || isLargeDatabaseImport(c.Request.URL.Path) {
			c.Next()
			return
		}
		if c.Request.ContentLength > MaxRequestBodyBytes {
			c.AbortWithStatus(http.StatusRequestEntityTooLarge)
			return
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxRequestBodyBytes)
		c.Next()
	}
}

func isLargeDatabaseImport(path string) bool {
	return strings.HasSuffix(path, "/panel/api/server/importDB")
}

func newCSPNonce() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return base64.RawStdEncoding.EncodeToString(b[:])
}

// CSRFMiddleware rejects unsafe requests that do not include the session CSRF token.
// Bearer-token-authenticated callers (api_authed flag set by APIController.checkAPIAuth)
// short-circuit the CSRF check — they are not browser sessions, so the
// cross-site request forgery threat model doesn't apply to them.
func CSRFMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.GetBool("api_authed") {
			c.Next()
			return
		}
		if isSafeMethod(c.Request.Method) {
			c.Next()
			return
		}
		if !session.ValidateCSRFToken(c) {
			c.AbortWithStatus(http.StatusForbidden)
			return
		}
		c.Next()
	}
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

// RateLimitConfig controls per-IP token-bucket rate limiting.
type RateLimitConfig struct {
	RequestsPerSecond float64
	Burst             int
	CleanupInterval   time.Duration
	EntryTTL          time.Duration
	MaxEntries        int
	Now               func() time.Time
}

type ipBucket struct {
	tokens   float64
	lastSeen time.Time
}

// RateLimitMiddleware enforces a per-IP token bucket using Gin's c.ClientIP().
func RateLimitMiddleware(cfg RateLimitConfig) gin.HandlerFunc {
	if cfg.RequestsPerSecond <= 0 {
		cfg.RequestsPerSecond = 60
	}
	if cfg.Burst <= 0 {
		cfg.Burst = 120
	}
	if cfg.CleanupInterval <= 0 {
		cfg.CleanupInterval = 2 * time.Minute
	}
	if cfg.EntryTTL <= 0 {
		cfg.EntryTTL = 5 * time.Minute
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = 50000
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	var (
		mu        sync.Mutex
		buckets   = make(map[string]*ipBucket)
		lastSweep = nowFn()
	)

	return func(c *gin.Context) {
		now := nowFn()
		ip := c.ClientIP()
		if ip == "" {
			ip = "unknown"
		}

		mu.Lock()
		if now.Sub(lastSweep) >= cfg.CleanupInterval {
			for k, b := range buckets {
				if now.Sub(b.lastSeen) > cfg.EntryTTL {
					delete(buckets, k)
				}
			}
			lastSweep = now
		}
		b, ok := buckets[ip]
		if !ok {
			if len(buckets) >= cfg.MaxEntries {
				for k, existing := range buckets {
					if now.Sub(existing.lastSeen) > cfg.EntryTTL {
						delete(buckets, k)
					}
				}
				lastSweep = now
				if len(buckets) >= cfg.MaxEntries {
					mu.Unlock()
					c.Header("Retry-After", "1")
					c.AbortWithStatus(http.StatusTooManyRequests)
					return
				}
			}
			b = &ipBucket{tokens: float64(cfg.Burst), lastSeen: now}
			buckets[ip] = b
		} else {
			elapsed := now.Sub(b.lastSeen).Seconds()
			if elapsed > 0 {
				b.tokens = math.Min(float64(cfg.Burst), b.tokens+elapsed*cfg.RequestsPerSecond)
			}
			b.lastSeen = now
		}
		if b.tokens < 1 {
			waitSec := int(math.Ceil((1 - b.tokens) / cfg.RequestsPerSecond))
			if waitSec < 1 {
				waitSec = 1
			}
			mu.Unlock()
			c.Header("Retry-After", strconv.Itoa(waitSec))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"success": false,
				"msg":     "Too many requests",
			})
			return
		}
		b.tokens -= 1
		mu.Unlock()
		c.Next()
	}
}
