package auth

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

func TestAuthLogsOmitRawSessionID(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if bytes.Contains(source, []byte(`"session_id"`)) {
			t.Fatalf("%s references raw session log field session_id", name)
		}
	}
	if checked == 0 {
		t.Fatal("no auth sources checked")
	}

	authenticator, err := os.ReadFile("jwt_authenticator.go")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(authenticator, []byte("identity.SessionID")) || bytes.Contains(authenticator, []byte("SessionID")) {
		t.Fatal("JWT authenticator must not pass verified session identity into logs")
	}
	for _, required := range []string{"authentication_denied", "authentication_succeeded", `"auth_subject"`, `"security_event"`} {
		if !bytes.Contains(authenticator, []byte(required)) {
			t.Fatalf("auth audit log field %s was accidentally removed", required)
		}
	}
}

type redactionIdentity struct{ userID uuid.UUID }

func (i redactionIdentity) ResolveApplicationUser(context.Context, string) (uuid.UUID, error) {
	return i.userID, nil
}

type redactionRepository struct{ principal access.Principal }

func (r redactionRepository) LoadPrincipal(context.Context, uuid.UUID) (access.Principal, error) {
	return r.principal, nil
}

func TestAuthenticateLogsOmitRawSessionIDBehavior(t *testing.T) {
	now := time.Unix(1_800_000_000, 0).UTC()
	subject := uuid.NewString()
	userID := uuid.New()
	sessionID := "raw-session-id-must-not-be-logged"

	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateJWK, err := jwk.Import(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := privateJWK.Set(jwk.KeyIDKey, "redaction-key"); err != nil {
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
		Issuer:      "https://auth.redaction.test",
		Audience:    "alulum-go-api",
		MaxLifetime: 60 * time.Second,
		ClockSkew:   5 * time.Second,
		Keys: NewB0JWKSCache(func(context.Context) ([]byte, error) {
			return keySetJSON, nil
		}, time.Minute),
		Identity: redactionIdentity{userID: userID},
		Now:      func() time.Time { return now },
	}
	token := jwt.New()
	for key, value := range map[string]any{
		"iss": "https://auth.redaction.test",
		"aud": "alulum-go-api",
		"sub": subject,
		"iat": now.Add(-time.Second),
		"exp": now.Add(30 * time.Second),
		"sid": sessionID,
		"mfa": false,
	} {
		if err := token.Set(key, value); err != nil {
			t.Fatal(err)
		}
	}
	signed, err := jwt.Sign(token, jwt.WithKey(jwa.EdDSA(), privateJWK))
	if err != nil {
		t.Fatal(err)
	}

	var logBuffer bytes.Buffer
	authenticator := &JWTAuthenticator{
		verifier: verifier,
		access: access.NewService(redactionRepository{principal: access.Principal{
			UserID: userID,
			Assignments: []access.Assignment{
				{RoleKey: "administrator", Scope: access.Scope{Type: access.ScopeSystem}},
			},
		}}),
		logger: slog.New(slog.NewJSONHandler(&logBuffer, nil)),
	}
	if _, err := authenticator.Authenticate(context.Background(), string(signed)); !errors.Is(err, ErrMFARequired) {
		t.Fatalf("Authenticate error = %v, want ErrMFARequired", err)
	}
	logged := logBuffer.String()
	for _, required := range []string{
		`"security_event":"mfa_required"`,
		`"user_id":"` + userID.String() + `"`,
		`"auth_subject":"` + subject + `"`,
	} {
		if !strings.Contains(logged, required) {
			t.Fatalf("auth log missing %s: %s", required, logged)
		}
	}
	for _, forbidden := range []string{sessionID, `"session_id"`} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("auth log leaked %q: %s", forbidden, logged)
		}
	}
}
