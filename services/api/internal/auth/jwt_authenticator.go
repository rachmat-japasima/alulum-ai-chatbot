package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/gorm"
)

var (
	ErrMFARequired        = errors.New("MFA enrollment is required")
	ErrOnboardingRequired = errors.New("application onboarding is incomplete")
)

type PostgresIdentityResolver struct {
	DB *gorm.DB
}

func (r PostgresIdentityResolver) ResolveApplicationUser(ctx context.Context, subject string) (uuid.UUID, error) {
	if r.DB == nil {
		return uuid.Nil, errors.New("identity database is unavailable")
	}
	parsed, err := uuid.Parse(subject)
	if err != nil || parsed.String() != subject {
		return uuid.Nil, ErrB0IdentityMissing
	}

	var row struct {
		ID                 uuid.UUID
		Status             string
		DeletedAt          sql.NullTime
		OrganizationStatus string `gorm:"column:organization_status"`
	}
	err = r.DB.WithContext(ctx).
		Table("users").
		Select("users.id, users.status, users.deleted_at, organizations.status AS organization_status").
		Joins("JOIN organizations ON organizations.id = users.organization_id").
		Where("users.auth_user_id = ?", subject).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, ErrB0IdentityMissing
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("resolve application identity: %w", err)
	}
	if row.DeletedAt.Valid || row.Status != "active" || row.OrganizationStatus != "active" {
		return uuid.Nil, ErrB0IdentityInactive
	}
	return row.ID, nil
}

type JWTAuthenticatorConfig struct {
	Issuer          string
	Audience        string
	JWKSURL         string
	JWKSHTTPTimeout time.Duration
	JWKSCacheTTL    time.Duration
	JWKSNegativeTTL time.Duration
	MaximumLifetime time.Duration
	ClockSkew       time.Duration
	Logger          *slog.Logger
}

type JWTAuthenticator struct {
	verifier *B0JWTVerifier
	access   *access.Service
	db       *gorm.DB
	logger   *slog.Logger
	audit    *audit.Service
}

func NewJWTAuthenticator(db *gorm.DB, accessService *access.Service, auditRecorder *audit.Service, config JWTAuthenticatorConfig) (*JWTAuthenticator, error) {
	if config.Issuer == "" || config.Audience == "" || config.JWKSURL == "" {
		return nil, errors.New("JWT issuer, audience, and JWKS URL are required")
	}
	parsedJWKSURL, err := url.ParseRequestURI(config.JWKSURL)
	if err != nil || parsedJWKSURL.Host == "" {
		return nil, errors.New("JWT JWKS URL must be an absolute URL")
	}
	if config.MaximumLifetime <= 0 || config.MaximumLifetime > 60*time.Second {
		return nil, errors.New("JWT maximum lifetime must be between 1ns and 60s")
	}
	if config.ClockSkew < 0 || config.ClockSkew > 5*time.Second {
		return nil, errors.New("JWT clock skew must be between 0 and 5s")
	}
	if config.JWKSHTTPTimeout <= 0 || config.JWKSCacheTTL <= 0 || config.JWKSNegativeTTL <= 0 {
		return nil, errors.New("JWKS timeout and cache TTL must be positive")
	}
	if db == nil || accessService == nil {
		return nil, errors.New("JWT authenticator requires database and access service")
	}

	httpClient := &http.Client{Timeout: config.JWKSHTTPTimeout}
	keyCache := NewB0JWKSCache(NewB0HTTPJWKSSource(httpClient, config.JWKSURL), config.JWKSCacheTTL)
	keyCache.negativeTTL = config.JWKSNegativeTTL
	verifier := &B0JWTVerifier{
		Issuer:      config.Issuer,
		Audience:    config.Audience,
		MaxLifetime: config.MaximumLifetime,
		ClockSkew:   config.ClockSkew,
		Keys:        keyCache,
		Identity:    PostgresIdentityResolver{DB: db},
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &JWTAuthenticator{verifier: verifier, access: accessService, db: db, logger: logger, audit: auditRecorder}, nil
}

func (a *JWTAuthenticator) Authenticate(ctx context.Context, bearerToken string) (access.Principal, error) {
	identity, err := a.verifier.Verify(ctx, bearerToken)
	if err != nil {
		return access.Principal{}, err
	}
	principal, err := a.access.Principal(ctx, identity.ApplicationUserID)
	if err != nil {
		return access.Principal{}, err
	}
	if !identity.MFAEnrolled && principalRequiresMFA(principal) {
		a.logger.WarnContext(ctx, "authentication_denied",
			"security_event", "mfa_required",
			"user_id", principal.UserID.String(),
			"auth_subject", identity.AuthSubject,
			"session_id", identity.SessionID,
		)
		return access.Principal{}, ErrMFARequired
	}
	if !a.onboardingComplete(ctx, principal.UserID, identity.AuthSubject) {
		a.logger.WarnContext(ctx, "authentication_denied",
			"security_event", "onboarding_required",
			"user_id", principal.UserID.String(),
			"auth_subject", identity.AuthSubject,
			"session_id", identity.SessionID,
		)
		return access.Principal{}, ErrOnboardingRequired
	}
	a.logger.InfoContext(ctx, "authentication_succeeded",
		"security_event", "identity_verified",
		"user_id", principal.UserID.String(),
		"auth_subject", identity.AuthSubject,
		"session_id", identity.SessionID,
		"mfa_enrolled", identity.MFAEnrolled,
		"key_id", identity.KeyID,
	)
	return principal, nil
}

type PendingOnboardingAuthenticator interface {
	AuthenticatePendingOnboarding(ctx context.Context, bearerToken string) (access.Principal, string, error)
	CompleteOnboarding(ctx context.Context, principal access.Principal, authSubject string) (bool, error)
}

func (a *JWTAuthenticator) AuthenticatePendingOnboarding(ctx context.Context, bearerToken string) (access.Principal, string, error) {
	identity, err := a.verifier.Verify(ctx, bearerToken)
	if err != nil {
		return access.Principal{}, "", err
	}
	principal, err := a.access.Principal(ctx, identity.ApplicationUserID)
	if err != nil {
		return access.Principal{}, "", err
	}
	if !identity.MFAEnrolled {
		return access.Principal{}, identity.AuthSubject, ErrMFARequired
	}
	return principal, identity.AuthSubject, nil
}

func (a *JWTAuthenticator) CompleteOnboarding(ctx context.Context, principal access.Principal, authSubject string) (bool, error) {
	if authSubject == "" {
		return false, ErrB0IdentityMissing
	}
	if a.audit == nil {
		return false, errors.New("security audit is unavailable")
	}
	var invitationAccepted bool
	err := a.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		result := tx.Table("users").
			Where("id = ? AND auth_user_id = ? AND status = 'active' AND deleted_at IS NULL", principal.UserID, authSubject).
			Update("auth_onboarding_completed_at", time.Now().UTC())
		if result.Error != nil {
			return fmt.Errorf("complete application onboarding: %w", result.Error)
		}
		if result.RowsAffected != 1 {
			return ErrB0IdentityMissing
		}
		invitationResult := tx.Table("staff_invitations").
			Where("application_user_id = ? AND state IN ('sent', 'claimed')", principal.UserID).
			Updates(map[string]any{"state": "accepted", "accepted_at": time.Now().UTC(), "failure_code": nil})
		invitationAccepted = invitationResult.RowsAffected == 1
		if invitationResult.Error != nil {
			return invitationResult.Error
		}
		userID := principal.UserID
		organizationID := principal.OrganizationID
		if err := a.audit.RecordTx(tx, audit.Event{
			Type: "account.activated", Outcome: "success", ActorUserID: &userID,
			OrganizationID: &organizationID,
		}); err != nil {
			return err
		}
		if invitationAccepted {
			if err := a.audit.RecordTx(tx, audit.Event{
				Type: "staff.invitation.accepted", Outcome: "success", ActorUserID: &userID,
				OrganizationID: &organizationID,
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return invitationAccepted, err
}

func (a *JWTAuthenticator) onboardingComplete(ctx context.Context, userID uuid.UUID, authSubject string) bool {
	var count int64
	err := a.db.WithContext(ctx).Table("users").
		Where("id = ? AND auth_user_id = ? AND auth_onboarding_completed_at IS NOT NULL AND status = 'active' AND deleted_at IS NULL", userID, authSubject).
		Count(&count).Error
	return err == nil && count == 1
}

func principalRequiresMFA(principal access.Principal) bool {
	for _, assignment := range principal.Assignments {
		switch assignment.RoleKey {
		case "super_admin", "administrator":
			return true
		}
	}
	return false
}
