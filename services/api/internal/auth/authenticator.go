package auth

import (
	"context"
	"crypto/subtle"
	"errors"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrUnavailable     = errors.New("authentication provider is unavailable")
)

type Authenticator interface {
	Authenticate(ctx context.Context, bearerToken string) (access.Principal, error)
}

// DevelopmentAuthenticator is an explicit local integration aid. Production
// authentication remains blocked by ADR-008.
type DevelopmentAuthenticator struct {
	token     string
	userID    uuid.UUID
	accessSvc *access.Service
}

func NewDevelopmentAuthenticator(token, userID string, accessSvc *access.Service) (*DevelopmentAuthenticator, error) {
	parsed, err := uuid.Parse(userID)
	if err != nil {
		return nil, errors.New("AUTH_DEV_USER_ID must be a UUID")
	}
	if token == "" || parsed == uuid.Nil {
		return nil, errors.New("development bearer token and user ID are required")
	}
	return &DevelopmentAuthenticator{token: token, userID: parsed, accessSvc: accessSvc}, nil
}

func (a *DevelopmentAuthenticator) Authenticate(ctx context.Context, bearerToken string) (access.Principal, error) {
	if subtle.ConstantTimeCompare([]byte(bearerToken), []byte(a.token)) != 1 {
		return access.Principal{}, ErrUnauthenticated
	}
	return a.accessSvc.Principal(ctx, a.userID)
}
