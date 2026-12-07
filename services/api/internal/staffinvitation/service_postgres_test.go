package staffinvitation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func invitationTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	databaseURL := os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(databaseURL), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func invitationPrincipal(t *testing.T, db *gorm.DB) (access.Principal, uuid.UUID, uuid.UUID) {
	t.Helper()
	organizationID := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	userID := uuid.New()
	if err := db.Exec(`
		INSERT INTO users (id, email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at)
		VALUES (?, ?, 'Invitation Tester', ?, ?, now())
	`, userID, fmt.Sprintf("inviter-%s@example.test", userID), organizationID, uuid.New()).Error; err != nil {
		t.Fatal(err)
	}
	var roleIDText string
	if err := db.Raw(`SELECT id::text FROM roles WHERE key = 'super_admin'`).Scan(&roleIDText).Error; err != nil {
		t.Fatal(err)
	}
	roleID, err := uuid.Parse(roleIDText)
	if err != nil {
		t.Fatal(err)
	}
	assignmentID := uuid.New()
	if err := db.Exec(`
		INSERT INTO user_role_assignments (id, user_id, role_id, scope_type, status, created_by, organization_id)
		VALUES (?, ?, ?, 'system', 'active', ?, ?)
	`, assignmentID, userID, roleID, userID, organizationID).Error; err != nil {
		t.Fatal(err)
	}
	rolePermissions := []string{"users.manage"}
	principal, err := access.NewService(access.NewPostgresRepository(db)).Principal(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	_ = rolePermissions
	return principal, organizationID, userID
}

func inviteUnit(t *testing.T, db *gorm.DB, organizationID uuid.UUID) uuid.UUID {
	t.Helper()
	unitID := uuid.New()
	if err := db.Exec(`
		INSERT INTO education_units (id, code, name, slug, organization_id, status)
		VALUES (?, ?, 'Invitation Unit', ?, ?, 'active')
	`, unitID, "INV-"+unitID.String()[:8], "inv-"+unitID.String(), organizationID).Error; err != nil {
		t.Fatal(err)
	}
	return unitID
}

func TestPrepareLinkAndIdentityPolicy(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))
	email := fmt.Sprintf("staff-%s@example.test", uuid.New())

	invitation, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: email, DisplayName: "Invited Staff", RoleKey: "authorized_staff",
		ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
	})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	authUserID := uuid.New()
	linked, err := service.Link(t.Context(), principal, invitation.ID, authUserID)
	if err != nil {
		t.Fatalf("link: %v", err)
	}
	if linked.State != "ready" || linked.ApplicationUserID == nil {
		t.Fatalf("unexpected linked invitation: %+v", linked)
	}
	var row struct {
		Onboarding *time.Time
		RoleKey    string
		ScopeCount int
	}
	if err := db.Raw(`
		SELECT u.auth_onboarding_completed_at AS onboarding, roles.key AS role_key,
		       (SELECT count(*) FROM user_role_assignment_scopes s WHERE s.assignment_id = a.id) AS scope_count
		FROM users u
		JOIN user_role_assignments a ON a.user_id = u.id AND a.status = 'active'
		JOIN roles ON roles.id = a.role_id
		WHERE u.id = ?
	`, *linked.ApplicationUserID).Scan(&row).Error; err != nil {
		t.Fatal(err)
	}
	if row.Onboarding != nil || row.RoleKey != "authorized_staff" || row.ScopeCount != 1 {
		t.Fatalf("unexpected application identity: %+v", row)
	}
	if _, err := service.Link(t.Context(), principal, invitation.ID, uuid.New()); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("replay error = %v", err)
	}
}

func TestConcurrentInvitationExpiryAndConflict(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))
	email := fmt.Sprintf("concurrent-%s@example.test", uuid.New())

	var successes int
	var conflicts int
	var lock sync.Mutex
	var waitGroup sync.WaitGroup
	for range 8 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, err := service.Prepare(context.Background(), principal, PrepareInput{
				Email: email, DisplayName: "Concurrent Staff", RoleKey: "authorized_staff",
				ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
			})
			lock.Lock()
			defer lock.Unlock()
			if err == nil {
				successes++
			} else if errors.Is(err, ErrActiveInvitation) {
				conflicts++
			} else {
				t.Errorf("unexpected prepare error: %v", err)
			}
		}()
	}
	waitGroup.Wait()
	if successes != 1 || conflicts != 7 {
		t.Fatalf("concurrent prepare successes=%d conflicts=%d", successes, conflicts)
	}

	expiredEmail := fmt.Sprintf("expired-%s@example.test", uuid.New())
	expired, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: expiredEmail, DisplayName: "Expired Staff", RoleKey: "authorized_staff",
		ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`UPDATE staff_invitations SET expires_at = now() - interval '1 second' WHERE id = ?`, expired.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(t.Context(), principal, expired.ID, uuid.New()); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired link error = %v", err)
	}

	conflictEmail := fmt.Sprintf("conflict-%s@example.test", uuid.New())
	conflictInvitation, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: conflictEmail, DisplayName: "Conflict Staff", RoleKey: "authorized_staff",
		ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
		INSERT INTO users (email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at)
		VALUES (?, 'Existing Staff', ?, ?, now())
	`, conflictEmail, organizationID, uuid.New()).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.Link(t.Context(), principal, conflictInvitation.ID, uuid.New()); !errors.Is(err, ErrIdentityConflict) {
		t.Fatalf("identity conflict error = %v", err)
	}
}

func expireInvitation(t *testing.T, db *gorm.DB, invitationID uuid.UUID) {
	t.Helper()
	if err := db.Exec(`UPDATE staff_invitations SET expires_at = now() - interval '1 second' WHERE id = ?`, invitationID).Error; err != nil {
		t.Fatal(err)
	}
}

func invitationState(t *testing.T, db *gorm.DB, invitationID uuid.UUID) string {
	t.Helper()
	var state string
	if err := db.Raw(`SELECT state FROM staff_invitations WHERE id = ?`, invitationID).Row().Scan(&state); err != nil {
		t.Fatal(err)
	}
	return state
}

func prepareInvitation(t *testing.T, service *Service, principal access.Principal, unitID uuid.UUID, label string) Invitation {
	t.Helper()
	invitation, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: fmt.Sprintf("%s-%s@example.test", label, uuid.New()), DisplayName: label,
		RoleKey: "authorized_staff", ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
	})
	if err != nil {
		t.Fatal(err)
	}
	return invitation
}

func TestUnknownInvitationSemantics(t *testing.T) {
	db := invitationTestDB(t)
	principal, _, _ := invitationPrincipal(t, db)
	service := NewService(db, audit.NewService(db))

	unknownID := uuid.New()
	_, err := service.Link(t.Context(), principal, unknownID, uuid.New())
	if !errors.Is(err, ErrInvalidState) {
		t.Fatalf("unknown invitation link error = %v", err)
	}
	if strings.Contains(err.Error(), "lock invitation") || strings.Contains(err.Error(), "no rows") {
		t.Fatalf("unknown invitation link leaked internal detail: %v", err)
	}
	if err := service.MarkSent(t.Context(), principal, unknownID); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("unknown invitation sent error = %v", err)
	}
	if err := service.Fail(t.Context(), principal, unknownID, ""); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("unknown invitation fail error = %v", err)
	}
}

func TestExpiredLifecyclePersistsExpiredState(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))

	expiredLink := prepareInvitation(t, service, principal, unitID, "expired-link")
	expireInvitation(t, db, expiredLink.ID)
	if _, err := service.Link(t.Context(), principal, expiredLink.ID, uuid.New()); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired link error = %v", err)
	}
	if state := invitationState(t, db, expiredLink.ID); state != "expired" {
		t.Fatalf("expired link persisted state = %q", state)
	}
	var identities int64
	if err := db.Raw(`SELECT count(*) FROM users WHERE lower(email) = lower(?)`, expiredLink.Email).Row().Scan(&identities); err != nil {
		t.Fatal(err)
	}
	if identities != 0 {
		t.Fatalf("expired link created %d application identities", identities)
	}
	if _, err := service.Link(t.Context(), principal, expiredLink.ID, uuid.New()); !errors.Is(err, ErrExpired) {
		t.Fatalf("already persisted expired link error = %v", err)
	}

	expiredSent := prepareInvitation(t, service, principal, unitID, "expired-sent")
	if _, err := service.Link(t.Context(), principal, expiredSent.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	expireInvitation(t, db, expiredSent.ID)
	if err := service.MarkSent(t.Context(), principal, expiredSent.ID); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired sent error = %v", err)
	}
	if state := invitationState(t, db, expiredSent.ID); state != "expired" {
		t.Fatalf("expired sent persisted state = %q", state)
	}
	if err := service.MarkSent(t.Context(), principal, expiredSent.ID); !errors.Is(err, ErrExpired) {
		t.Fatalf("already persisted expired sent error = %v", err)
	}

	expiredFail := prepareInvitation(t, service, principal, unitID, "expired-fail")
	expireInvitation(t, db, expiredFail.ID)
	if err := service.Fail(t.Context(), principal, expiredFail.ID, ""); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired fail error = %v", err)
	}
	if state := invitationState(t, db, expiredFail.ID); state != "expired" {
		t.Fatalf("expired fail persisted state = %q", state)
	}
	if err := service.Fail(t.Context(), principal, expiredFail.ID, ""); !errors.Is(err, ErrExpired) {
		t.Fatalf("already persisted expired fail error = %v", err)
	}
}

func TestExpiredInvitationConcurrentLinkDoesNotMutate(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))
	invitation := prepareInvitation(t, service, principal, unitID, "expired-race")
	expireInvitation(t, db, invitation.ID)

	var waitGroup sync.WaitGroup
	var lock sync.Mutex
	var expiredCount, other int
	for range 6 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			_, err := service.Link(context.Background(), principal, invitation.ID, uuid.New())
			lock.Lock()
			defer lock.Unlock()
			if errors.Is(err, ErrExpired) {
				expiredCount++
			} else {
				other++
				t.Errorf("expired race link error = %v", err)
			}
		}()
	}
	waitGroup.Wait()
	if expiredCount != 6 || other != 0 {
		t.Fatalf("expired=%d other=%d", expiredCount, other)
	}
	if state := invitationState(t, db, invitation.ID); state != "expired" {
		t.Fatalf("expired race persisted state = %q", state)
	}
	var identities int64
	if err := db.Raw(`SELECT count(*) FROM users WHERE lower(email) = lower(?)`, invitation.Email).Row().Scan(&identities); err != nil {
		t.Fatal(err)
	}
	if identities != 0 {
		t.Fatalf("expired race created %d application identities", identities)
	}
}

func TestFailOwnershipPrecedesExpiry(t *testing.T) {
	db := invitationTestDB(t)
	owner, organizationID, _ := invitationPrincipal(t, db)
	other, _, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))

	failureCode := func(invitationID uuid.UUID) *string {
		t.Helper()
		var code *string
		if err := db.Raw(`SELECT failure_code FROM staff_invitations WHERE id = ?`, invitationID).Row().Scan(&code); err != nil {
			t.Fatal(err)
		}
		return code
	}

	expiredInvitation := prepareInvitation(t, service, owner, unitID, "other-user-expired")
	expireInvitation(t, db, expiredInvitation.ID)
	if err := service.Fail(t.Context(), other, expiredInvitation.ID, "TAKEDOWN"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("other user failing expired invitation error = %v", err)
	}
	if state := invitationState(t, db, expiredInvitation.ID); state != "preparing" {
		t.Fatalf("other user mutated expired invitation state = %q", state)
	}
	if code := failureCode(expiredInvitation.ID); code != nil {
		t.Fatalf("other user mutated expired invitation failure_code = %q", *code)
	}

	if err := service.Fail(t.Context(), owner, expiredInvitation.ID, ""); !errors.Is(err, ErrExpired) {
		t.Fatalf("owner failing expired invitation error = %v", err)
	}
	if state := invitationState(t, db, expiredInvitation.ID); state != "expired" {
		t.Fatalf("owner expired invitation persisted state = %q", state)
	}

	activeInvitation := prepareInvitation(t, service, owner, unitID, "other-user-active")
	if err := service.Fail(t.Context(), other, activeInvitation.ID, ""); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("other user failing active invitation error = %v", err)
	}
	if state := invitationState(t, db, activeInvitation.ID); state != "preparing" {
		t.Fatalf("other user mutated active invitation state = %q", state)
	}
}

func TestInvitationFailureCodeCountsCharacters(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))

	storedCode := func(invitationID uuid.UUID) string {
		t.Helper()
		var code *string
		if err := db.Raw(`SELECT failure_code FROM staff_invitations WHERE id = ?`, invitationID).Row().Scan(&code); err != nil {
			t.Fatal(err)
		}
		if code == nil {
			return ""
		}
		return *code
	}

	multibyte := strings.Repeat("é", 41) // 41 characters, 82 bytes
	multibyteInvitation := prepareInvitation(t, service, principal, unitID, "multibyte-code")
	if err := service.Fail(t.Context(), principal, multibyteInvitation.ID, multibyte); err != nil {
		t.Fatal(err)
	}
	if stored := storedCode(multibyteInvitation.ID); stored != multibyte || !utf8.ValidString(stored) {
		t.Fatalf("multibyte failure_code = %q", stored)
	}

	limitInvitation := prepareInvitation(t, service, principal, unitID, "limit-code")
	atLimit := strings.Repeat("é", 80) // 80 characters, 160 bytes
	if err := service.Fail(t.Context(), principal, limitInvitation.ID, atLimit); err != nil {
		t.Fatal(err)
	}
	if stored := storedCode(limitInvitation.ID); stored != atLimit {
		t.Fatalf("80-character failure_code = %q", stored)
	}

	oversizedInvitation := prepareInvitation(t, service, principal, unitID, "oversized-code")
	if err := service.Fail(t.Context(), principal, oversizedInvitation.ID, strings.Repeat("a", 81)); err != nil {
		t.Fatal(err)
	}
	if stored := storedCode(oversizedInvitation.ID); stored != "PROVISIONING_FAILED" {
		t.Fatalf("oversized failure_code = %q", stored)
	}

	emptyInvitation := prepareInvitation(t, service, principal, unitID, "empty-code")
	if err := service.Fail(t.Context(), principal, emptyInvitation.ID, ""); err != nil {
		t.Fatal(err)
	}
	if stored := storedCode(emptyInvitation.ID); stored != "PROVISIONING_FAILED" {
		t.Fatalf("empty failure_code = %q", stored)
	}
}

func TestInvitationAuthorizationAndPolicy(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	service := NewService(db, audit.NewService(db))
	unitID := inviteUnit(t, db, organizationID)

	unauthorized := principal
	unauthorized.Assignments = append([]access.Assignment(nil), principal.Assignments...)
	unauthorized.Assignments[0].Scope.Type = access.ScopeUnit
	if _, err := service.Prepare(t.Context(), unauthorized, PrepareInput{}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized error = %v", err)
	}
	if _, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: fmt.Sprintf("policy-%s@example.test", uuid.New()), DisplayName: "Policy Staff",
		RoleKey: "authorized_staff", ScopeType: "all_units", UnitIDs: []uuid.UUID{unitID},
	}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("policy error = %v", err)
	}
}

func TestInvitationAuditFailureRollsBackProvisioning(t *testing.T) {
	db := invitationTestDB(t)
	principal, organizationID, _ := invitationPrincipal(t, db)
	unitID := inviteUnit(t, db, organizationID)
	service := NewService(db, audit.NewService(db))
	email := fmt.Sprintf("audit-failure-%s@example.test", uuid.New())
	if err := db.Exec(`
		CREATE OR REPLACE FUNCTION p84e1_reject_invitation_audit() RETURNS trigger AS $$
		BEGIN
			IF NEW.event_type = 'staff.invitation.created' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER p84e1_reject_invitation_audit_insert
		BEFORE INSERT ON security_audit_events
		FOR EACH ROW EXECUTE FUNCTION p84e1_reject_invitation_audit();
	`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(`DROP TRIGGER IF EXISTS p84e1_reject_invitation_audit_insert ON security_audit_events`)
		db.Exec(`DROP FUNCTION IF EXISTS p84e1_reject_invitation_audit()`)
	})

	if _, err := service.Prepare(t.Context(), principal, PrepareInput{
		Email: email, DisplayName: "Audit Failure Staff", RoleKey: "authorized_staff",
		ScopeType: "unit", UnitIDs: []uuid.UUID{unitID},
	}); err == nil {
		t.Fatal("expected injected audit failure")
	}
	var count int64
	if err := db.Raw(`SELECT count(*) FROM staff_invitations WHERE lower(email) = lower(?)`, email).Row().Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("invitation committed without audit: count=%d", count)
	}
}
