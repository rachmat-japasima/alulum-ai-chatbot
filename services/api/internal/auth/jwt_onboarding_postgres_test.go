package auth

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestOnboardingAuditFailureRollsBackApplicationState(t *testing.T) {
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	origin := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	userID := uuid.New()
	authSubject := uuid.New()
	if err := db.Exec(`
		INSERT INTO users (id, email, display_name, organization_id, auth_user_id)
		VALUES (?, ?, 'Onboarding Audit Test', ?, ?)
	`, userID, fmt.Sprintf("onboarding-audit-%s@example.test", userID), origin, authSubject).Error; err != nil {
		t.Fatal(err)
	}
	var roleID uuid.UUID
	if err := db.Raw(`SELECT id FROM roles WHERE key = 'authorized_staff'`).Row().Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	invitationID := uuid.New()
	if err := db.Exec(`
		INSERT INTO staff_invitations (
			id, email, email_normalized, display_name, organization_id, role_id,
			scope_type, created_by, state, auth_user_id, application_user_id,
			expires_at, accepted_at
		) VALUES (?, ?, lower(?), 'Onboarding Audit Test', ?, ?, 'all_units', ?,
		          'sent', ?, ?, now() + interval '1 hour', NULL)
	`, invitationID, fmt.Sprintf("onboarding-audit-%s@example.test", userID),
		fmt.Sprintf("onboarding-audit-%s@example.test", userID), origin, roleID,
		userID, authSubject, userID).Error; err != nil {
		t.Fatal(err)
	}
	authenticator := &JWTAuthenticator{db: db, audit: audit.NewService(db)}
	principal := access.Principal{UserID: userID, OrganizationID: origin}

	if err := db.Exec(`
		CREATE OR REPLACE FUNCTION p84e1_reject_onboarding_audit() RETURNS trigger AS $$
		BEGIN
			IF NEW.event_type = 'account.activated' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER p84e1_reject_onboarding_audit_insert
		BEFORE INSERT ON security_audit_events
		FOR EACH ROW EXECUTE FUNCTION p84e1_reject_onboarding_audit();
	`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := authenticator.CompleteOnboarding(t.Context(), principal, authSubject.String()); err == nil {
		t.Fatal("expected injected onboarding audit failure")
	}
	var state struct {
		Completed   bool
		InviteState string
	}
	if err := db.Raw(`
		SELECT users.auth_onboarding_completed_at IS NOT NULL AS completed,
		       staff_invitations.state AS invite_state
		FROM users JOIN staff_invitations ON staff_invitations.application_user_id = users.id
		WHERE users.id = ?
	`, userID).Row().Scan(&state.Completed, &state.InviteState); err != nil {
		t.Fatal(err)
	}
	if state.Completed || state.InviteState != "sent" {
		t.Fatalf("onboarding mutation escaped rollback: %+v", state)
	}
	if err := db.Exec(`
		DROP TRIGGER p84e1_reject_onboarding_audit_insert ON security_audit_events;
		DROP FUNCTION p84e1_reject_onboarding_audit()
	`).Error; err != nil {
		t.Fatal(err)
	}
	accepted, err := authenticator.CompleteOnboarding(t.Context(), principal, authSubject.String())
	if err != nil || !accepted {
		t.Fatalf("onboarding completion accepted=%v error=%v", accepted, err)
	}
}
