package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
	"log/slog"
)

type PingChecker interface {
	Ping(ctx context.Context) error
}

type Dependencies struct {
	Logger         *slog.Logger
	Environment    string
	AllowedOrigins []string
	Authenticator  auth.Authenticator
	Education      *education.Service
	Database       PingChecker
	Redis          PingChecker
}

func NewRouter(deps Dependencies) *gin.Engine {
	if deps.Environment != "development" && deps.Environment != "test" {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.Use(requestContext(), securityHeaders(), requestSizeLimit(1<<20), accessLog(deps.Logger), recovery(deps.Logger), cors(deps.AllowedOrigins))
	router.NoRoute(func(c *gin.Context) {
		writeError(c, http.StatusNotFound, "NOT_FOUND", "The requested resource was not found.", nil)
	})
	router.NoMethod(func(c *gin.Context) {
		writeError(c, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "The requested method is not allowed.", nil)
	})

	router.GET("/health/live", liveHandler)
	router.GET("/health/ready", readyHandler(deps.Database, deps.Redis))

	handlers := handlers{education: deps.Education}
	v1 := router.Group("/api/v1")
	v1.Use(requireAuthentication(deps.Authenticator, deps.Logger))
	{
		v1.GET("/auth/me", handlers.me)
		v1.GET("/education-units", handlers.listEducationUnits)
	}
	return router
}

func readyHandler(checkers ...PingChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		for _, checker := range checkers {
			if checker == nil || checker.Ping(ctx) != nil {
				c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
				return
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	}
}

func liveHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
