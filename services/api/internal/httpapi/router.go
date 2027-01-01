package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/adminusers"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/auth"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/authrecovery"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/conversations"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/education"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/knowledge"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/monitoring"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffadmin"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffinvitation"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/whatsapp"
	"log/slog"
)

// Contract body caps from the approved knowledge intake design. The global
// 1 MiB limiter is replaced per route, not nested, so these routes can stream
// their approved payloads.
const (
	knowledgeMultipartBodyLimit  = 27_000_000
	knowledgeExtractionBodyLimit = 12_582_912
	knowledgeBodyReadTimeout     = 120 * time.Second
)

type PingChecker interface {
	Ping(ctx context.Context) error
}

type SchemaChecker interface {
	Check(ctx context.Context) error
}

type Dependencies struct {
	Logger                *slog.Logger
	Environment           string
	AllowedOrigins        []string
	Authenticator         auth.Authenticator
	Education             *education.Service
	Conversations         *conversations.Service
	Knowledge             knowledge.Searcher
	StaffInvitations      *staffinvitation.Service
	AuthRecovery          *authrecovery.Service
	Audit                 *audit.Service
	StaffAdmin            *staffadmin.Service
	AdminUsers            *adminusers.Service
	Monitoring            *monitoring.Service
	VerifierMetrics       *knowledge.VerifierMetricsRecorder
	VerifierEnabled       bool
	KnowledgeIntake       knowledgeIntake
	ObjectStore           knowledge.ObjectStore
	KnowledgeServiceToken string
	WhatsAppWebhook       whatsapp.Ingestor
	WAHAWebhookSecret     string
	WAHASession           string
	Database              PingChecker
	Schema                SchemaChecker
	Draining              func() bool
}

func NewRouter(deps Dependencies) *gin.Engine {
	if deps.Environment != "development" && deps.Environment != "test" {
		gin.SetMode(gin.ReleaseMode)
	}
	router := gin.New()
	router.HandleMethodNotAllowed = true
	router.Use(requestContext(), securityHeaders(), requestSizeLimit(1<<20), accessLog(deps.Logger), auditRequestOutcome(deps.Audit, deps.Logger), recovery(deps.Logger), cors(deps.AllowedOrigins))
	router.NoRoute(func(c *gin.Context) {
		writeError(c, http.StatusNotFound, "NOT_FOUND", "The requested resource was not found.", nil)
	})
	router.NoMethod(func(c *gin.Context) {
		writeError(c, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "The requested method is not allowed.", nil)
	})

	router.GET("/health/live", liveHandler)
	router.GET("/health/ready", readyHandler(deps.Draining, deps.Database, deps.Schema, deps.ObjectStore))

	handlers := handlers{education: deps.Education, conversations: deps.Conversations, knowledge: deps.Knowledge, staffInvitations: deps.StaffInvitations, authRecovery: deps.AuthRecovery, audit: deps.Audit, staffAdmin: deps.StaffAdmin, adminUsers: deps.AdminUsers, monitoring: deps.Monitoring, verifierMetrics: deps.VerifierMetrics, verifierEnabled: deps.VerifierEnabled, whatsappIngestor: deps.WhatsAppWebhook, wahaWebhookSecret: deps.WAHAWebhookSecret, wahaSession: deps.WAHASession}
	router.GET("/internal/metrics", requireServiceAuthentication(deps.KnowledgeServiceToken, deps.Logger), handlers.metrics)
	intakeHandlers := newKnowledgeHandlers(deps.KnowledgeIntake, deps.ObjectStore, deps.Logger, "")
	router.POST("/webhooks/whatsapp", handlers.whatsappWebhook)
	router.POST("/api/v1/auth/onboarding/complete", requirePendingOnboarding(deps.Authenticator, deps.Logger), handlers.completeOnboarding)
	router.POST("/internal/v1/knowledge/search", requireServiceAuthentication(deps.KnowledgeServiceToken, deps.Logger), handlers.searchKnowledge)
	v1 := router.Group("/api/v1")
	v1.Use(requireAuthentication(deps.Authenticator, deps.Audit, deps.Logger))
	{
		v1.GET("/auth/me", handlers.me)
		v1.GET("/education-units", handlers.listEducationUnits)
		v1.POST("/conversations", handlers.createConversation)
		v1.GET("/conversations", handlers.listConversations)
		v1.GET("/conversations/:id", handlers.getConversation)
		v1.GET("/conversations/:id/messages", handlers.listConversationMessages)
		v1.POST("/conversations/:id/messages", handlers.streamConversationMessage)
		v1.GET("/ai/runs/:id", handlers.getExecution)
		v1.POST("/staff-invitations", handlers.prepareStaffInvitation)
		v1.POST("/staff-invitations/:id/link", handlers.linkStaffInvitation)
		v1.POST("/staff-invitations/:id/sent", handlers.markStaffInvitationSent)
		v1.POST("/staff-invitations/:id/fail", handlers.failStaffInvitation)
		v1.POST("/auth/recovery/mfa", handlers.prepareMFARecovery)
		v1.POST("/auth/recovery/mfa/:id/transition", handlers.transitionMFARecovery)
		v1.POST("/staff/:id/status", handlers.setStaffStatus)
		v1.GET("/admin/conversations", handlers.listAdminConversations)
		v1.GET("/admin/conversations/assignees", handlers.listAdminConversationAssignees)
		v1.GET("/admin/conversations/:id", handlers.getAdminConversation)
		v1.GET("/admin/conversations/:id/messages", handlers.listAdminConversationMessages)
		v1.POST("/admin/conversations/:id/messages", handlers.adminReplyConversation)
		v1.POST("/admin/conversations/:id/takeover", handlers.takeoverConversation)
		v1.POST("/admin/conversations/:id/reassign", handlers.reassignConversation)
		v1.POST("/admin/conversations/:id/return-to-ai", handlers.returnConversationToAI)
		v1.POST("/admin/conversations/:id/unit", handlers.assignConversationUnit)
		v1.GET("/admin/users", handlers.listAdminUsers)
		v1.GET("/admin/users/:id", handlers.getAdminUser)
		v1.POST("/admin/users/:id/assignments", handlers.createAdminAssignment)
		v1.PATCH("/admin/users/:id/assignments/:assignment_id", handlers.updateAdminAssignment)
		v1.GET("/admin/access-catalog", handlers.accessCatalog)
		v1.GET("/admin/audit-events", handlers.listAuditEvents)
		v1.GET("/admin/monitoring/snapshot", handlers.monitoringSnapshot)
		v1.GET("/knowledge/intake-policy", intakeHandlers.intakePolicy)
		v1.GET("/knowledge/intake-requests/:idempotency_key", intakeHandlers.intakeLookup)
		v1.POST("/knowledge/documents",
			knowledgeBodyLimit(knowledgeMultipartBodyLimit), knowledgeBodyDeadline(knowledgeBodyReadTimeout),
			intakeHandlers.createDocument)
		v1.GET("/knowledge/documents", intakeHandlers.listDocuments)
		v1.GET("/knowledge/documents/:id", intakeHandlers.documentDetail)
		v1.GET("/knowledge/documents/:id/versions", intakeHandlers.listVersions)
		v1.POST("/knowledge/documents/:id/versions",
			knowledgeBodyLimit(knowledgeMultipartBodyLimit), knowledgeBodyDeadline(knowledgeBodyReadTimeout),
			intakeHandlers.createVersion)
		v1.GET("/knowledge/documents/:id/versions/:version_id", intakeHandlers.versionDetail)
		v1.GET("/knowledge/documents/:id/versions/:version_id/extraction", intakeHandlers.extractionPreview)
		v1.PUT("/knowledge/documents/:id/versions/:version_id/extraction",
			knowledgeBodyLimit(knowledgeExtractionBodyLimit), knowledgeBodyDeadline(knowledgeBodyReadTimeout),
			intakeHandlers.updateExtraction)
		v1.POST("/knowledge/documents/:id/versions/:version_id/review", intakeHandlers.reviewVersion)
		v1.POST("/knowledge/documents/:id/versions/:version_id/publish", intakeHandlers.publishVersion)
		v1.POST("/knowledge/documents/:id/versions/:version_id/reprocess", intakeHandlers.reprocessVersion)
		v1.GET("/knowledge/documents/:id/versions/:version_id/source", intakeHandlers.sourceDownload)
		v1.GET("/knowledge/documents/:id/versions/:version_id/preview", intakeHandlers.previewSource)
		v1.POST("/knowledge/documents/:id/archive", intakeHandlers.archiveDocument)
	}
	return router
}

func readyHandler(
	draining func() bool,
	database PingChecker,
	schema SchemaChecker,
	store knowledge.ObjectStore,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		if draining != nil && draining() {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "draining"})
			return
		}
		ctx, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		if database == nil || database.Ping(ctx) != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
			return
		}
		if schema == nil || schema.Check(ctx) != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
			return
		}
		if checker, ok := store.(knowledge.ObjectStoreHealthChecker); ok && checker.Check(ctx) != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "not_ready"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ready"})
	}
}

func liveHandler(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
