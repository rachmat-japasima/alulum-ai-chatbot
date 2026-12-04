package auth

import (
	"testing"
	"time"

	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

func TestJWTAuthenticatorRejectsLifetimeAboveSixtySeconds(t *testing.T) {
	_, err := NewJWTAuthenticator(nil, nil, nil, JWTAuthenticatorConfig{
		Issuer:          "issuer",
		Audience:        "audience",
		JWKSURL:         "http://jwks.invalid",
		JWKSHTTPTimeout: time.Second,
		JWKSCacheTTL:    time.Minute,
		JWKSNegativeTTL: 30 * time.Second,
		MaximumLifetime: 61 * time.Second,
		ClockSkew:       5 * time.Second,
	})
	if err == nil || err.Error() != "JWT maximum lifetime must be between 1ns and 60s" {
		t.Fatalf("lifetime validation error = %v", err)
	}
}

func TestJWTAuthenticatorValidatesJWKSURLAndClockSkew(t *testing.T) {
	base := JWTAuthenticatorConfig{
		Issuer:          "issuer",
		Audience:        "audience",
		JWKSURL:         "https://auth.example.test/api/auth/jwks",
		JWKSHTTPTimeout: time.Second,
		JWKSCacheTTL:    time.Minute,
		JWKSNegativeTTL: 30 * time.Second,
		MaximumLifetime: 60 * time.Second,
		ClockSkew:       5 * time.Second,
	}
	invalidURL := base
	invalidURL.JWKSURL = "/api/auth/jwks"
	if _, err := NewJWTAuthenticator(nil, nil, nil, invalidURL); err == nil {
		t.Fatal("relative JWKS URL was accepted")
	}
	excessiveSkew := base
	excessiveSkew.ClockSkew = 6 * time.Second
	if _, err := NewJWTAuthenticator(nil, nil, nil, excessiveSkew); err == nil {
		t.Fatal("clock skew above five seconds was accepted")
	}
}

func TestMFAPolicyCoversAdministrativeRoles(t *testing.T) {
	for _, role := range []string{"super_admin", "administrator"} {
		principal := access.Principal{Assignments: []access.Assignment{{RoleKey: role}}}
		if !principalRequiresMFA(principal) {
			t.Fatalf("role %q must require MFA", role)
		}
	}
	if principalRequiresMFA(access.Principal{Assignments: []access.Assignment{{RoleKey: "staff"}}}) {
		t.Fatal("ordinary staff role should not be forced to administrative MFA policy")
	}
}
