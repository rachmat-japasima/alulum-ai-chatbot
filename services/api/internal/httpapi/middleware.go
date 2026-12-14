package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
)

const (
	principalKey = "authenticated_principal"
	requestIDKey = "request_id"
	traceIDKey   = "trace_id"

	// originalRequestBodyKey keeps the unwrapped request body so knowledge
	// routes can replace the default 1 MiB cap with their contract limit.
	originalRequestBodyKey = "http_original_request_body"
)

var validRequestID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
var validTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

func requestContext() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := c.GetHeader("X-Request-ID")
		if !validRequestID.MatchString(requestID) {
			requestID = randomHex(16)
		}
		traceID := strings.ToLower(c.GetHeader("X-Trace-ID"))
		if !validTraceID.MatchString(traceID) {
			traceID = randomHex(16)
		}
		c.Set(requestIDKey, requestID)
		c.Set(traceIDKey, traceID)
		c.Header("X-Request-ID", requestID)
		c.Header("X-Trace-ID", traceID)
		c.Next()
	}
}

func securityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Referrer-Policy", "no-referrer")
		c.Next()
	}
}

func requestSizeLimit(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && c.Request.Method != http.MethodGet && c.Request.Method != http.MethodHead {
			// Preserve the unwrapped body so a knowledge route can install its
			// larger contract cap instead of nesting under the 1 MiB default.
			c.Set(originalRequestBodyKey, c.Request.Body)
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// knowledgeBodyLimit is the K6 route-wiring seam for multipart uploads
// (27,000,000) and extraction edits (12,582,912). It replaces the default body
// cap rather than nesting a second limit, so the global 1 MiB middleware does
// not block knowledge routes. Knowledge handlers also call
// applyKnowledgeBodyLimit defensively, so the contract holds even if a route is
// wired without this middleware.
func knowledgeBodyLimit(maxBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		applyKnowledgeBodyLimit(c, maxBytes)
		c.Next()
	}
}

func applyKnowledgeBodyLimit(c *gin.Context, maxBytes int64) {
	if maxBytes <= 0 || c.Request.Body == nil {
		return
	}
	body := c.Request.Body
	if preserved, ok := c.Get(originalRequestBodyKey); ok {
		if original, ok := preserved.(io.ReadCloser); ok {
			body = original
		}
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, body, maxBytes)
}

// knowledgeBodyDeadline sets the 120s knowledge body read deadline. K6 installs
// it per knowledge route; handlers call setKnowledgeBodyDeadline as well. A
// response writer that does not support deadlines (httptest) is ignored and the
// server-level timeout still applies in production.
func knowledgeBodyDeadline(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		setKnowledgeBodyDeadline(c, timeout)
		c.Next()
	}
}

func setKnowledgeBodyDeadline(c *gin.Context, timeout time.Duration) {
	if timeout <= 0 {
		return
	}
	_ = http.NewResponseController(c.Writer).SetReadDeadline(time.Now().Add(timeout))
}

func accessLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		c.Next()
		logger.InfoContext(c.Request.Context(), "http_request",
			"method", c.Request.Method,
			"route", c.FullPath(),
			"status", c.Writer.Status(),
			"duration_ms", time.Since(started).Milliseconds(),
			"request_id", c.GetString(requestIDKey),
			"trace_id", c.GetString(traceIDKey),
		)
		for _, requestError := range c.Errors {
			logger.ErrorContext(c.Request.Context(), "http_request_error",
				"route", c.FullPath(),
				"request_id", c.GetString(requestIDKey),
				"trace_id", c.GetString(traceIDKey),
				"error", requestError.Err,
			)
		}
	}
}

func recovery(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(c.Request.Context(), "http_panic", "request_id", c.GetString(requestIDKey), "error", recovered)
				writeError(c, http.StatusInternalServerError, "INTERNAL_ERROR", "An internal error occurred.", nil)
				c.Abort()
			}
		}()
		c.Next()
	}
}

func cors(allowedOrigins []string) gin.HandlerFunc {
	allowed := make(map[string]struct{}, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[origin] = struct{}{}
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		_, originAllowed := allowed[origin]
		if origin != "" && originAllowed {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
			c.Header("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Authorization,Content-Type,Idempotency-Key,X-Request-ID,X-Trace-ID")
			c.Header("Access-Control-Expose-Headers", "X-Request-ID,X-Trace-ID,X-Run-ID,X-Conversation-ID,X-Idempotency-Replay,X-Run-Status,X-Run-Error-Code")
			c.Header("Access-Control-Max-Age", "600")
		}
		if c.Request.Method == http.MethodOptions {
			if origin != "" && !originAllowed {
				writeError(c, http.StatusForbidden, "ORIGIN_FORBIDDEN", "The request origin is not allowed.", nil)
				c.Abort()
				return
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

func requireAuthentication(authenticator auth.Authenticator, auditRecorder *audit.Service, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authenticator == nil {
			writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is not configured.", nil)
			c.Abort()
			return
		}
		token, err := bearerToken(c.GetHeader("Authorization"))
		if err != nil {
			writeError(c, http.StatusUnauthorized, "UNAUTHENTICATED", "A valid bearer token is required.", nil)
			c.Abort()
			return
		}
		principal, err := authenticator.Authenticate(c.Request.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrB0InvalidToken), errors.Is(err, auth.ErrB0UnknownKey):
				writeError(c, http.StatusUnauthorized, "UNAUTHENTICATED", "A valid bearer token is required.", nil)
			case errors.Is(err, auth.ErrMFARequired):
				writeError(c, http.StatusForbidden, "MFA_REQUIRED", "MFA enrollment is required.", nil)
			case errors.Is(err, auth.ErrOnboardingRequired):
				writeError(c, http.StatusForbidden, "ONBOARDING_REQUIRED", "Application onboarding is incomplete.", nil)
			case errors.Is(err, auth.ErrB0IdentityMissing), errors.Is(err, auth.ErrB0IdentityInactive), errors.Is(err, access.ErrUserNotFound), errors.Is(err, access.ErrInactiveUser):
				writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
			default:
				logger.ErrorContext(c.Request.Context(), "authentication_error", "request_id", c.GetString(requestIDKey), "error", err)
				writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.", nil)
			}
			c.Abort()
			return
		}
		c.Set(principalKey, principal)
		if auditRecorder != nil {
			userID := principal.UserID
			orgID := principal.OrganizationID
			if err := auditRecorder.Record(c.Request.Context(), audit.Event{
				Type: "authentication.succeeded", Outcome: "success",
				ActorUserID: &userID, OrganizationID: &orgID,
				RequestID: c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey),
				Metadata: map[string]any{"route": c.FullPath(), "method": c.Request.Method},
			}); err != nil {
				logger.ErrorContext(c.Request.Context(), "security_audit_failed", "request_id", c.GetString(requestIDKey), "error", err)
				writeError(c, http.StatusServiceUnavailable, "AUDIT_UNAVAILABLE", "Security auditing is unavailable.", nil)
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

func auditRequestOutcome(auditRecorder *audit.Service, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if auditRecorder == nil || c.Writer.Status() < 400 {
			return
		}
		eventType := "request.denied"
		outcome := "denied"
		if c.Writer.Status() == http.StatusUnauthorized {
			eventType = "authentication.failed"
			outcome = "failure"
		} else if c.Writer.Status() >= 500 {
			eventType = "request.failed"
			outcome = "failure"
		}
		principal := currentPrincipal(c)
		event := audit.Event{
			Type: eventType, Outcome: outcome,
			RequestID: c.GetString(requestIDKey), TraceID: c.GetString(traceIDKey),
			Metadata: map[string]any{"route": c.FullPath(), "method": c.Request.Method, "status": c.Writer.Status()},
		}
		if principal.UserID != uuid.Nil {
			userID := principal.UserID
			organizationID := principal.OrganizationID
			event.ActorUserID = &userID
			event.OrganizationID = &organizationID
		}
		if err := auditRecorder.Record(context.WithoutCancel(c.Request.Context()), event); err != nil {
			logger.ErrorContext(c.Request.Context(), "security_audit_failed", "request_id", c.GetString(requestIDKey), "error", err)
		}
	}
}

func requirePendingOnboarding(authenticator auth.Authenticator, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		pending, ok := authenticator.(auth.PendingOnboardingAuthenticator)
		if !ok {
			writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is not configured.", nil)
			c.Abort()
			return
		}
		token, err := bearerToken(c.GetHeader("Authorization"))
		if err != nil {
			writeError(c, http.StatusUnauthorized, "UNAUTHENTICATED", "A valid bearer token is required.", nil)
			c.Abort()
			return
		}
		principal, subject, err := pending.AuthenticatePendingOnboarding(c.Request.Context(), token)
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrUnauthenticated), errors.Is(err, auth.ErrB0InvalidToken), errors.Is(err, auth.ErrB0UnknownKey):
				writeError(c, http.StatusUnauthorized, "UNAUTHENTICATED", "A valid bearer token is required.", nil)
			case errors.Is(err, auth.ErrMFARequired):
				writeError(c, http.StatusForbidden, "MFA_REQUIRED", "MFA enrollment and verification are required.", nil)
			case errors.Is(err, auth.ErrB0IdentityMissing), errors.Is(err, auth.ErrB0IdentityInactive), errors.Is(err, access.ErrUserNotFound), errors.Is(err, access.ErrInactiveUser):
				writeError(c, http.StatusForbidden, "FORBIDDEN", "You do not have permission to perform this action.", nil)
			default:
				logger.ErrorContext(c.Request.Context(), "authentication_error", "request_id", c.GetString(requestIDKey), "error", err)
				writeError(c, http.StatusServiceUnavailable, "AUTH_UNAVAILABLE", "Authentication is currently unavailable.", nil)
			}
			c.Abort()
			return
		}
		c.Set(principalKey, principal)
		c.Set("pending_onboarding_authenticator", authenticator)
		c.Set("pending_onboarding_subject", subject)
		c.Next()
	}
}

func requireServiceAuthentication(expectedToken string, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		if expectedToken == "" {
			writeError(c, http.StatusServiceUnavailable, "INTERNAL_AUTH_UNAVAILABLE", "Internal service authentication is not configured.", nil)
			c.Abort()
			return
		}
		token, err := bearerToken(c.GetHeader("Authorization"))
		if err != nil || subtle.ConstantTimeCompare([]byte(token), []byte(expectedToken)) != 1 {
			writeError(c, http.StatusUnauthorized, "UNAUTHORIZED", "A valid internal service credential is required.", nil)
			c.Abort()
			return
		}
		logger.DebugContext(c.Request.Context(), "internal_service_authenticated", "request_id", c.GetString(requestIDKey))
		c.Next()
	}
}

func bearerToken(header string) (string, error) {
	parts := strings.Fields(header)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", auth.ErrUnauthenticated
	}
	return parts[1], nil
}

func randomHex(bytesCount int) string {
	buffer := make([]byte, bytesCount)
	if _, err := rand.Read(buffer); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(buffer)
}
