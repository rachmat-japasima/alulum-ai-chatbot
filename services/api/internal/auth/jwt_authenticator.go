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
		ID                    uuid.UUID
		Status                string
		DeletedAt             sql.NullTime
		OnboardingCompletedAt sql.NullTime `gorm:"column:auth_onboarding_completed_at"`
		OrganizationStatus    string       `gorm:"column:organization_status"`
	}
	err = r.DB.WithContext(ctx).
		Table("users").
		Select("users.id, users.status, users.deleted_at, users.auth_onboarding_completed_at, organizations.status AS organization_status").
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
	if !row.OnboardingCompletedAt.Valid {
		return uuid.Nil, ErrOnboardingRequired
	}
	return row.ID, nil
}

type JWTAuthenticatorConfig struct {
	Issuer          string
	Audience        string
	JWKSURL         string
	JWKSHTTPTimeout time.Duration
	JWKSCacheTTL    time.Duration
	MaximumLifetime time.Duration
	ClockSkew       time.Duration
	Logger          *slog.Logger
}

type JWTAuthenticator struct {
	verifier *B0JWTVerifier
	access   *access.Service
	logger   *slog.Logger
}

func NewJWTAuthenticator(db *gorm.DB, accessService *access.Service, config JWTAuthenticatorConfig) (*JWTAuthenticator, error) {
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
	if config.JWKSHTTPTimeout <= 0 || config.JWKSCacheTTL <= 0 {
		return nil, errors.New("JWKS timeout and cache TTL must be positive")
	}
	if db == nil || accessService == nil {
		return nil, errors.New("JWT authenticator requires database and access service")
	}

	httpClient := &http.Client{Timeout: config.JWKSHTTPTimeout}
	verifier := &B0JWTVerifier{
		Issuer:      config.Issuer,
		Audience:    config.Audience,
		MaxLifetime: config.MaximumLifetime,
		ClockSkew:   config.ClockSkew,
		Keys:        NewB0JWKSCache(NewB0HTTPJWKSSource(httpClient, config.JWKSURL), config.JWKSCacheTTL),
		Identity:    PostgresIdentityResolver{DB: db},
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &JWTAuthenticator{verifier: verifier, access: accessService, logger: logger}, nil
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

func principalRequiresMFA(principal access.Principal) bool {
	for _, assignment := range principal.Assignments {
		switch assignment.RoleKey {
		case "super_admin", "administrator":
			return true
		}
	}
	return false
}
