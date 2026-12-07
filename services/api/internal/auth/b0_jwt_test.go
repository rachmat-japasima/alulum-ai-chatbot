//go:build b0proof

package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
	_ "github.com/lib/pq"
)

type b0Fixture struct {
	DatabaseURL        string          `json:"databaseUrl"`
	Issuer             string          `json:"issuer"`
	Audience           string          `json:"audience"`
	AuthUserID         string          `json:"authUserId"`
	ApplicationUserID  string          `json:"applicationUserId"`
	TokenBeforeRotate  string          `json:"tokenBeforeRotation"`
	TokenAfterRotate   string          `json:"tokenAfterRotation"`
	JWKSBeforeRotation json.RawMessage `json:"jwksBeforeRotation"`
	JWKSAfterRotation  json.RawMessage `json:"jwksAfterRotation"`
	SessionRevoked     bool            `json:"sessionRevokedBeforeVerification"`
}

func readB0Fixture(t *testing.T) b0Fixture {
	t.Helper()
	path := os.Getenv("B0_AUTH_FIXTURE")
	if path == "" {
		t.Fatal("B0_AUTH_FIXTURE is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var fixture b0Fixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	return fixture
}

func b0JSONServer(t *testing.T, current *atomic.Value) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write(current.Load().([]byte))
	}))
	t.Cleanup(server.Close)
	return server
}

func TestB0BetterAuthJWTAgainstJWKS(t *testing.T) {
	fixture := readB0Fixture(t)
	if !fixture.SessionRevoked {
		t.Fatal("fixture must prove the source session was revoked before verification")
	}
	db, err := sql.Open("postgres", fixture.DatabaseURL)
	if err != nil {
		t.Fatalf("open PostgreSQL: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if err := db.PingContext(t.Context()); err != nil {
		t.Fatalf("ping PostgreSQL: %v", err)
	}

	var current atomic.Value
	current.Store([]byte(fixture.JWKSBeforeRotation))
	var fetches atomic.Int32
	baseServer := b0JSONServer(t, &current)
	countingClient := &http.Client{Transport: b0RoundTripFunc(func(request *http.Request) (*http.Response, error) {
		fetches.Add(1)
		return http.DefaultTransport.RoundTrip(request)
	})}

	verifier := B0JWTVerifier{
		Issuer:      fixture.Issuer,
		Audience:    fixture.Audience,
		MaxLifetime: 60 * time.Second,
		ClockSkew:   5 * time.Second,
		Keys:        NewB0JWKSCache(NewB0HTTPJWKSSource(countingClient, baseServer.URL), 5*time.Minute),
		Identity:    B0PostgresIdentityResolver{DB: db},
	}

	before, err := verifier.Verify(t.Context(), fixture.TokenBeforeRotate)
	if err != nil {
		t.Fatalf("verify Better Auth token before rotation: %v", err)
	}
	if before.AuthSubject != fixture.AuthUserID {
		t.Fatalf("subject = %q, want %q", before.AuthSubject, fixture.AuthUserID)
	}
	if before.ApplicationUserID.String() != fixture.ApplicationUserID {
		t.Fatalf("application user = %s, want %s", before.ApplicationUserID, fixture.ApplicationUserID)
	}
	if !before.MFAEnrolled {
		t.Fatal("MFA enrollment claim was not verified")
	}
	if lifetime := before.ExpiresAt.Sub(before.IssuedAt); lifetime != 60*time.Second {
		t.Fatalf("JWT lifetime = %s, want 60s", lifetime)
	}
	if fetches.Load() != 1 {
		t.Fatalf("JWKS fetches after first token = %d, want 1", fetches.Load())
	}

	if _, err := verifier.Verify(t.Context(), fixture.TokenBeforeRotate); err != nil {
		t.Fatalf("verify cached-key token: %v", err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("JWKS fetched despite cache hit: %d", fetches.Load())
	}

	current.Store([]byte(fixture.JWKSAfterRotation))
	after, err := verifier.Verify(t.Context(), fixture.TokenAfterRotate)
	if err != nil {
		t.Fatalf("verify rotated Better Auth token: %v", err)
	}
	if after.KeyID == before.KeyID {
		t.Fatalf("rotation retained key ID %q", before.KeyID)
	}
	if fetches.Load() != 2 {
		t.Fatalf("JWKS fetches after unknown-kid refresh = %d, want 2", fetches.Load())
	}
	_, err = verifier.Verify(t.Context(), fixture.TokenBeforeRotate)
	if !errors.Is(err, ErrB0UnknownKey) {
		t.Fatalf("removed key error = %v, want ErrB0UnknownKey", err)
	}

	if _, err := db.ExecContext(t.Context(), `UPDATE public.b0_application_users SET status = 'inactive' WHERE auth_user_id = $1`, fixture.AuthUserID); err != nil {
		t.Fatalf("mark application user inactive: %v", err)
	}
	_, err = verifier.Verify(t.Context(), fixture.TokenAfterRotate)
	if !errors.Is(err, ErrB0IdentityInactive) {
		t.Fatalf("inactive user error = %v, want ErrB0IdentityInactive", err)
	}
}

type b0RoundTripFunc func(*http.Request) (*http.Response, error)

func (f b0RoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

type b0StaticIdentity struct {
	userID uuid.UUID
	err    error
}

func (r b0StaticIdentity) ResolveApplicationUser(context.Context, string) (uuid.UUID, error) {
	return r.userID, r.err
}

func TestB0RejectsInvalidJWTs(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	subject := uuid.NewString()
	applicationUserID := uuid.New()

	_, rawPrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}
	privateJWK, err := jwk.Import(rawPrivateKey)
	if err != nil {
		t.Fatalf("import private JWK: %v", err)
	}
	if err := privateJWK.Set(jwk.KeyIDKey, "b0-test-key"); err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	publicJWK, err := privateJWK.PublicKey()
	if err != nil {
		t.Fatalf("derive public JWK: %v", err)
	}
	set := jwk.NewSet()
	if err := set.AddKey(publicJWK); err != nil {
		t.Fatalf("add public JWK: %v", err)
	}
	setJSON, err := json.Marshal(set)
	if err != nil {
		t.Fatalf("marshal JWKS: %v", err)
	}

	var current atomic.Value
	current.Store(setJSON)
	server := b0JSONServer(t, &current)
	verifier := B0JWTVerifier{
		Issuer:      "https://issuer.b0.invalid",
		Audience:    "audience-b0",
		MaxLifetime: 60 * time.Second,
		ClockSkew:   5 * time.Second,
		Keys:        NewB0JWKSCache(NewB0HTTPJWKSSource(server.Client(), server.URL), time.Minute),
		Identity:    b0StaticIdentity{userID: applicationUserID},
		Now:         func() time.Time { return now },
	}

	makeToken := func(mutate func(jwt.Token) error) string {
		t.Helper()
		token := jwt.New()
		claims := map[string]any{
			"iss": "https://issuer.b0.invalid",
			"aud": "audience-b0",
			"sub": subject,
			"iat": now.Add(-time.Second),
			"exp": now.Add(59 * time.Second),
			"sid": "b0-session-id",
			"mfa": true,
		}
		for key, value := range claims {
			if err := token.Set(key, value); err != nil {
				t.Fatal(err)
			}
		}
		if mutate != nil {
			if err := mutate(token); err != nil {
				t.Fatal(err)
			}
		}
		signed, err := jwt.Sign(token, jwt.WithKey(jwa.EdDSA(), privateJWK))
		if err != nil {
			t.Fatalf("sign test JWT: %v", err)
		}
		return string(signed)
	}

	valid := makeToken(nil)
	if _, err := verifier.Verify(t.Context(), valid); err != nil {
		t.Fatalf("verify valid test JWT: %v", err)
	}

	tests := []struct {
		name  string
		token string
	}{
		{"expired", makeToken(func(token jwt.Token) error { return token.Set("exp", now.Add(-time.Second)) })},
		{"wrong issuer", makeToken(func(token jwt.Token) error { return token.Set("iss", "https://wrong.invalid") })},
		{"wrong audience", makeToken(func(token jwt.Token) error { return token.Set("aud", "wrong-audience") })},
		{"lifetime over 60 seconds", makeToken(func(token jwt.Token) error { return token.Set("exp", now.Add(62*time.Second)) })},
		{"future issued-at", makeToken(func(token jwt.Token) error { return token.Set("iat", now.Add(6*time.Second)) })},
		{"future not-before", makeToken(func(token jwt.Token) error { return token.Set("nbf", now.Add(6*time.Second)) })},
		{"missing session ID", makeToken(func(token jwt.Token) error { return token.Remove("sid") })},
		{"malformed MFA claim", makeToken(func(token jwt.Token) error { return token.Set("mfa", "true") })},
		{"malformed token", "not-a-jwt"},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := verifier.Verify(t.Context(), testCase.token); !errors.Is(err, ErrB0InvalidToken) {
				t.Fatalf("error = %v, want ErrB0InvalidToken", err)
			}
		})
	}

	_, untrustedPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	untrustedJWK, err := jwk.Import(untrustedPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if err := untrustedJWK.Set(jwk.KeyIDKey, "b0-test-key"); err != nil {
		t.Fatal(err)
	}
	if err := untrustedJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	invalidSignatureToken, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.EdDSA(), untrustedJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(invalidSignatureToken)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("invalid signature error = %v, want ErrB0InvalidToken", err)
	}

	unknownKeyJWK, err := jwk.Import(rawPrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := unknownKeyJWK.Set(jwk.KeyIDKey, "unknown-key"); err != nil {
		t.Fatal(err)
	}
	if err := unknownKeyJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	unknownKidToken, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.EdDSA(), unknownKeyJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(unknownKidToken)); !errors.Is(err, ErrB0UnknownKey) {
		t.Fatalf("unknown kid error = %v, want ErrB0UnknownKey", err)
	}

	hmacToken, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.HS256(), []byte("test-hmac-secret-with-enough-length")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(hmacToken)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("HMAC algorithm error = %v, want ErrB0InvalidToken", err)
	}

	duplicateClaims := fmt.Sprintf(
		`{"iss":%q,"iss":%q,"aud":%q,"sub":%q,"iat":%d,"exp":%d,"sid":%q,"mfa":true}`,
		"https://issuer.b0.invalid",
		"https://issuer.b0.invalid",
		"audience-b0",
		subject,
		now.Add(-time.Second).Unix(),
		now.Add(59*time.Second).Unix(),
		"b0-session-id",
	)
	duplicateToken, err := jws.Sign([]byte(duplicateClaims), jws.WithKey(jwa.EdDSA(), privateJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(duplicateToken)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("duplicate claim error = %v, want ErrB0InvalidToken", err)
	}

	inactiveVerifier := verifier
	inactiveVerifier.Identity = b0StaticIdentity{err: ErrB0IdentityInactive}
	if _, err := inactiveVerifier.Verify(t.Context(), valid); !errors.Is(err, ErrB0IdentityInactive) {
		t.Fatalf("inactive identity error = %v, want ErrB0IdentityInactive", err)
	}

	unprovisionedVerifier := verifier
	unprovisionedVerifier.Identity = b0StaticIdentity{err: ErrB0IdentityMissing}
	if _, err := unprovisionedVerifier.Verify(t.Context(), valid); !errors.Is(err, ErrB0IdentityMissing) {
		t.Fatalf("unprovisioned identity error = %v, want ErrB0IdentityMissing", err)
	}
}
