package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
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

func TestAuthenticatePendingOnboardingMFAIsRoleAware(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	subject := uuid.NewString()
	userID := uuid.New()

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateJWK, err := jwk.Import(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.KeyIDKey, "pending-onboarding-key"); err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	publicJWK, err := privateJWK.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	keySet := jwk.NewSet()
	if err := keySet.AddKey(publicJWK); err != nil {
		t.Fatal(err)
	}
	keySetJSON, err := json.Marshal(keySet)
	if err != nil {
		t.Fatal(err)
	}

	verifier := &B0JWTVerifier{
		Issuer:      "https://auth.pending-onboarding.test",
		Audience:    "alulum-go-api",
		MaxLifetime: 60 * time.Second,
		ClockSkew:   5 * time.Second,
		Keys: NewB0JWKSCache(func(context.Context) ([]byte, error) {
			return keySetJSON, nil
		}, time.Minute),
		Identity: redactionIdentity{userID: userID},
		Now:      func() time.Time { return now },
	}

	signToken := func(mfaEnrolled bool) string {
		t.Helper()
		token := jwt.New()
		for key, value := range map[string]any{
			"iss": verifier.Issuer,
			"aud": verifier.Audience,
			"sub": subject,
			"iat": now.Add(-time.Second),
			"exp": now.Add(30 * time.Second),
			"sid": "pending-session",
			"mfa": mfaEnrolled,
		} {
			if err := token.Set(key, value); err != nil {
				t.Fatal(err)
			}
		}
		signed, err := jwt.Sign(token, jwt.WithKey(jwa.EdDSA(), privateJWK))
		if err != nil {
			t.Fatal(err)
		}
		return string(signed)
	}

	for _, testCase := range []struct {
		name        string
		role        string
		mfaEnrolled bool
		wantErr     error
	}{
		{name: "optional authorized_staff without MFA", role: "authorized_staff", mfaEnrolled: false},
		{name: "optional authorized_staff with MFA", role: "authorized_staff", mfaEnrolled: true},
		{name: "mandatory super_admin without MFA", role: "super_admin", mfaEnrolled: false, wantErr: ErrMFARequired},
		{name: "mandatory administrator without MFA", role: "administrator", mfaEnrolled: false, wantErr: ErrMFARequired},
		{name: "mandatory administrator with MFA", role: "administrator", mfaEnrolled: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			authenticator := &JWTAuthenticator{
				verifier: verifier,
				access: access.NewService(redactionRepository{principal: access.Principal{
					UserID: userID,
					Assignments: []access.Assignment{
						{RoleKey: testCase.role, Scope: access.Scope{Type: access.ScopeSystem}},
					},
				}}),
			}
			principal, gotSubject, err := authenticator.AuthenticatePendingOnboarding(context.Background(), signToken(testCase.mfaEnrolled))
			if testCase.wantErr != nil {
				if !errors.Is(err, testCase.wantErr) {
					t.Fatalf("error = %v, want %v", err, testCase.wantErr)
				}
				if gotSubject != subject {
					t.Fatalf("subject = %q, want %q", gotSubject, subject)
				}
				return
			}
			if err != nil {
				t.Fatalf("pending onboarding rejected: %v", err)
			}
			if principal.UserID != userID || gotSubject != subject {
				t.Fatalf("principal=%+v subject=%q, want user=%s subject=%q", principal, gotSubject, userID, subject)
			}
		})
	}
}
