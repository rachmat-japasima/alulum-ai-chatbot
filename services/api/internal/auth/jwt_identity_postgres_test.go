package auth

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/platform/database"
)

func TestPostgresIdentityResolverMapsExactlyOneActiveUser(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	client, err := database.Open(t.Context(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })

	resolver := PostgresIdentityResolver{DB: client.DB}
	authenticator := &JWTAuthenticator{db: client.DB}
	subject := uuid.NewString()
	authSubject := uuid.MustParse(subject)
	applicationUserID := uuid.New()
	email := "jwt-map-" + applicationUserID.String() + "@example.test"

	if _, err := client.SQL.ExecContext(t.Context(), `
		INSERT INTO users (
			id, email, display_name, organization_id, auth_user_id,
			auth_onboarding_completed_at
		) VALUES (
			$1, $2, 'JWT identity test',
			'10000000-0000-0000-0000-000000000001', $3, $4
		)
	`, applicationUserID, email, authSubject, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = client.SQL.ExecContext(t.Context(), `DELETE FROM users WHERE id = $1`, applicationUserID)
	})

	resolved, err := resolver.ResolveApplicationUser(t.Context(), subject)
	if err != nil {
		t.Fatalf("resolve active identity: %v", err)
	}
	if resolved != applicationUserID {
		t.Fatalf("resolved user = %s, want %s", resolved, applicationUserID)
	}
	if !authenticator.onboardingComplete(t.Context(), applicationUserID, subject) {
		t.Fatal("completed onboarding was not accepted")
	}

	if _, err := client.SQL.ExecContext(t.Context(), `
		INSERT INTO users (email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at)
		VALUES ($1, 'Duplicate auth mapping', '10000000-0000-0000-0000-000000000001', $2, now())
	`, "duplicate-"+email, authSubject); err == nil {
		t.Fatal("duplicate auth_user_id mapping was accepted")
	}

	for _, testCase := range []struct {
		name      string
		status    string
		deletedAt any
		onboarded any
		want      error
	}{
		{name: "inactive", status: "inactive", deletedAt: nil, onboarded: time.Now(), want: ErrB0IdentityInactive},
		{name: "deleted", status: "active", deletedAt: time.Now(), onboarded: time.Now(), want: ErrB0IdentityInactive},
		{name: "onboarding incomplete", status: "active", deletedAt: nil, onboarded: nil, want: nil},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			if _, err := client.SQL.ExecContext(t.Context(), `
				UPDATE users
				SET status = $2, deleted_at = $3, auth_onboarding_completed_at = $4
				WHERE id = $1
			`, applicationUserID, testCase.status, testCase.deletedAt, testCase.onboarded); err != nil {
				t.Fatal(err)
			}
			resolved, err := resolver.ResolveApplicationUser(t.Context(), subject)
			if testCase.want == nil {
				if err != nil || resolved != applicationUserID {
					t.Fatalf("pending identity result = %s, error = %v", resolved, err)
				}
				if authenticator.onboardingComplete(t.Context(), applicationUserID, subject) {
					t.Fatal("incomplete onboarding was accepted by application auth")
				}
			} else if !errors.Is(err, testCase.want) {
				t.Fatalf("error = %v, want %v", err, testCase.want)
			}
		})
	}

	if _, err := resolver.ResolveApplicationUser(t.Context(), uuid.NewString()); !errors.Is(err, ErrB0IdentityMissing) {
		t.Fatalf("missing identity error = %v", err)
	}
	if _, err := resolver.ResolveApplicationUser(t.Context(), "NOT-"+subject); !errors.Is(err, ErrB0IdentityMissing) {
		t.Fatalf("non-canonical subject error = %v", err)
	}
}
