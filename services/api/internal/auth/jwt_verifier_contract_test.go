package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jws"
	"github.com/lestrrat-go/jwx/v3/jwt"
)

type jwtContractIdentity struct {
	userID uuid.UUID
	err    error
}

func (i jwtContractIdentity) ResolveApplicationUser(context.Context, string) (uuid.UUID, error) {
	return i.userID, i.err
}

func TestJWTVerifierNegativeContract(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	subject := uuid.NewString()
	applicationUserID := uuid.New()
	issuer := "https://auth.alulum.test"
	audience := "alulum-go-api"

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateJWK, err := jwk.Import(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.KeyIDKey, "current-key"); err != nil {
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

	var currentKeys atomic.Value
	currentKeys.Store(keySetJSON)
	var fetches atomic.Int32
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		w.Header().Set("content-type", "application/json")
		_, _ = w.Write(currentKeys.Load().([]byte))
	}))
	t.Cleanup(jwksServer.Close)

	verifier := B0JWTVerifier{
		Issuer:      issuer,
		Audience:    audience,
		MaxLifetime: 60 * time.Second,
		ClockSkew:   5 * time.Second,
		Keys:        NewB0JWKSCache(NewB0HTTPJWKSSource(jwksServer.Client(), jwksServer.URL), time.Minute),
		Identity:    jwtContractIdentity{userID: applicationUserID},
		Now:         func() time.Time { return now },
	}

	makeToken := func(mutate func(jwt.Token) error) string {
		t.Helper()
		token := jwt.New()
		for key, value := range map[string]any{
			"iss": issuer,
			"aud": audience,
			"sub": subject,
			"iat": now.Add(-time.Second),
			"exp": now.Add(59 * time.Second),
			"sid": "session-1",
			"mfa": true,
		} {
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
			t.Fatal(err)
		}
		return string(signed)
	}

	validToken := makeToken(nil)
	identity, err := verifier.Verify(t.Context(), validToken)
	if err != nil {
		t.Fatalf("valid token: %v", err)
	}
	if identity.ApplicationUserID != applicationUserID || identity.AuthSubject != subject || identity.SessionID != "session-1" || !identity.MFAEnrolled {
		t.Fatalf("unexpected verified identity: %+v", identity)
	}
	if fetches.Load() != 1 {
		t.Fatalf("first token fetched JWKS %d times, want 1", fetches.Load())
	}
	if _, err := verifier.Verify(t.Context(), validToken); err != nil {
		t.Fatalf("cached JWKS verification: %v", err)
	}
	if fetches.Load() != 1 {
		t.Fatalf("cached token fetched JWKS again: %d", fetches.Load())
	}

	invalidTokens := map[string]string{
		"expired":            makeToken(func(token jwt.Token) error { return token.Set("exp", now.Add(-time.Second)) }),
		"wrong issuer":       makeToken(func(token jwt.Token) error { return token.Set("iss", "https://wrong.example.test") }),
		"wrong audience":     makeToken(func(token jwt.Token) error { return token.Set("aud", "wrong-audience") }),
		"overlong lifetime":  makeToken(func(token jwt.Token) error { return token.Set("exp", now.Add(62*time.Second)) }),
		"future issued-at":   makeToken(func(token jwt.Token) error { return token.Set("iat", now.Add(6*time.Second)) }),
		"future not-before":  makeToken(func(token jwt.Token) error { return token.Set("nbf", now.Add(6*time.Second)) }),
		"missing session id": makeToken(func(token jwt.Token) error { return token.Remove("sid") }),
		"malformed mfa":      makeToken(func(token jwt.Token) error { return token.Set("mfa", "true") }),
		"malformed token":    "not-a-jwt",
	}
	for name, rawToken := range invalidTokens {
		t.Run(name, func(t *testing.T) {
			if _, err := verifier.Verify(t.Context(), rawToken); !errors.Is(err, ErrB0InvalidToken) {
				t.Fatalf("error = %v, want ErrB0InvalidToken", err)
			}
		})
	}

	_, untrustedPrivateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	untrustedJWK, err := jwk.Import(untrustedPrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := untrustedJWK.Set(jwk.KeyIDKey, "current-key"); err != nil {
		t.Fatal(err)
	}
	if err := untrustedJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	invalidSignature, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.EdDSA(), untrustedJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(invalidSignature)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("invalid signature error = %v", err)
	}

	unknownJWK, err := jwk.Import(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := unknownJWK.Set(jwk.KeyIDKey, "unknown-key"); err != nil {
		t.Fatal(err)
	}
	if err := unknownJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	unknownToken, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.EdDSA(), unknownJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(unknownToken)); !errors.Is(err, ErrB0UnknownKey) {
		t.Fatalf("unknown key error = %v", err)
	}

	hmacToken, err := jwt.Sign(jwt.New(), jwt.WithKey(jwa.HS256(), []byte("a-test-hmac-secret-with-enough-entropy")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(hmacToken)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("algorithm confusion error = %v", err)
	}

	duplicateClaims := fmt.Sprintf(
		`{"iss":%q,"iss":%q,"aud":%q,"sub":%q,"iat":%d,"exp":%d,"sid":"session-1","mfa":true}`,
		issuer, issuer, audience, subject, now.Add(-time.Second).Unix(), now.Add(59*time.Second).Unix(),
	)
	duplicateToken, err := jws.Sign([]byte(duplicateClaims), jws.WithKey(jwa.EdDSA(), privateJWK))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := verifier.Verify(t.Context(), string(duplicateToken)); !errors.Is(err, ErrB0InvalidToken) {
		t.Fatalf("duplicate claim error = %v", err)
	}

	for _, testCase := range []struct {
		name string
		err  error
	}{
		{name: "missing app user", err: ErrB0IdentityMissing},
		{name: "inactive app user", err: ErrB0IdentityInactive},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			verifierWithFailure := verifier
			verifierWithFailure.Identity = jwtContractIdentity{err: testCase.err}
			if _, err := verifierWithFailure.Verify(t.Context(), validToken); !errors.Is(err, testCase.err) {
				t.Fatalf("error = %v, want %v", err, testCase.err)
			}
		})
	}
}

func TestJWKSCacheFailsClosedAndRefreshesUnknownKey(t *testing.T) {
	fail := atomic.Bool{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if fail.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, nil)
	}))
	t.Cleanup(server.Close)

	cache := NewB0JWKSCache(NewB0HTTPJWKSSource(server.Client(), server.URL), time.Nanosecond)
	fail.Store(true)
	if _, err := cache.key(t.Context(), "key"); !errors.Is(err, ErrB0KeySetUnavailable) {
		t.Fatalf("JWKS outage error = %v", err)
	}
}

func TestJWKSNegativeCacheSuppressesRepeatedUnknownKids(t *testing.T) {
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateJWK, err := jwk.Import(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.KeyIDKey, "known"); err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.AlgorithmKey, jwa.EdDSA()); err != nil {
		t.Fatal(err)
	}
	publicJWK, err := privateJWK.PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	set := jwk.NewSet()
	if err := set.AddKey(publicJWK); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	var fetches atomic.Int32
	cache := NewB0JWKSCache(func(context.Context) ([]byte, error) {
		fetches.Add(1)
		return payload, nil
	}, time.Hour)
	now := time.Unix(1_800_000_000, 0)
	cache.now = func() time.Time { return now }
	cache.negativeTTL = 30 * time.Second

	for range 5 {
		if _, err := cache.key(t.Context(), "forged"); !errors.Is(err, ErrB0UnknownKey) {
			t.Fatalf("unknown key error = %v", err)
		}
	}
	if fetches.Load() != 1 {
		t.Fatalf("negative cache fetched %d times, want 1", fetches.Load())
	}
	now = now.Add(31 * time.Second)
	if _, err := cache.key(t.Context(), "forged"); !errors.Is(err, ErrB0UnknownKey) {
		t.Fatalf("expired negative cache error = %v", err)
	}
	if fetches.Load() != 2 {
		t.Fatalf("expired negative cache fetched %d times, want 2", fetches.Load())
	}
}
