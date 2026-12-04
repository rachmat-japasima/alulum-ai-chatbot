package staffadmin

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type adminFixture struct {
	db     *gorm.DB
	orgID  uuid.UUID
	roleID uuid.UUID
}

func staffDB(t *testing.T) *gorm.DB {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func newAdminFixture(t *testing.T) adminFixture {
	t.Helper()
	db := staffDB(t)
	orgID := uuid.New()
	if err := db.Exec(`
		INSERT INTO organizations (id, key, name)
		VALUES (?, ?, 'P84E1 Isolated Organization')
	`, orgID, "p84e1-"+orgID.String()).Error; err != nil {
		t.Fatal(err)
	}
	var roleID uuid.UUID
	if err := db.Raw(`SELECT id FROM roles WHERE key = 'super_admin'`).Row().Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	return adminFixture{db: db, orgID: orgID, roleID: roleID}
}

func (f adminFixture) user(t *testing.T, status string, superAdmin bool) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.db.Exec(`
		INSERT INTO users (
			id, email, display_name, organization_id, auth_user_id,
			status, auth_onboarding_completed_at
		) VALUES (?, ?, 'P84E1 Staff', ?, ?, ?, now())
	`, id, fmt.Sprintf("staffadmin-%s@example.test", id), f.orgID, uuid.New(), status).Error; err != nil {
		t.Fatal(err)
	}
	if superAdmin {
		if err := f.db.Exec(`
			INSERT INTO user_role_assignments (
				user_id, role_id, scope_type, status, created_by, organization_id
			) VALUES (?, ?, 'system', 'active', ?, ?)
		`, id, f.roleID, id, f.orgID).Error; err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func (f adminFixture) principal(t *testing.T, id uuid.UUID) access.Principal {
	t.Helper()
	principal, err := access.NewService(access.NewPostgresRepository(f.db)).Principal(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return principal
}

func (f adminFixture) activeSuperAdmins(t *testing.T) int64 {
	t.Helper()
	var count int64
	if err := f.db.Raw(`
		SELECT count(DISTINCT users.id)
		FROM users
		JOIN user_role_assignments ON user_role_assignments.user_id = users.id
		JOIN roles ON roles.id = user_role_assignments.role_id
		WHERE users.organization_id = ? AND users.status = 'active' AND users.deleted_at IS NULL
		  AND user_role_assignments.status = 'active'
		  AND user_role_assignments.scope_type = 'system'
		  AND roles.key = 'super_admin'
	`, f.orgID).Row().Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestStaffStatusControlsApplicationAccess(t *testing.T) {
	fixture := newAdminFixture(t)
	adminID := fixture.user(t, "active", true)
	targetID := fixture.user(t, "active", false)
	principal := fixture.principal(t, adminID)
	service := NewService(fixture.db, audit.NewService(fixture.db))

	result, err := service.SetStatus(t.Context(), principal, targetID, "inactive")
	if err != nil || result.Email == "" {
		t.Fatalf("deactivate result=%+v error=%v", result, err)
	}
	var status string
	if err := fixture.db.Raw(`SELECT status FROM users WHERE id = ?`, targetID).Row().Scan(&status); err != nil || status != "inactive" {
		t.Fatalf("inactive status=%q error=%v", status, err)
	}
	if _, err := service.SetStatus(t.Context(), principal, targetID, "active"); err != nil {
		t.Fatal(err)
	}
	if err := fixture.db.Raw(`SELECT status FROM users WHERE id = ?`, targetID).Row().Scan(&status); err != nil || status != "active" {
		t.Fatalf("active status=%q error=%v", status, err)
	}
}

func TestConcurrentSuperAdminsCannotDeactivateEachOther(t *testing.T) {
	fixture := newAdminFixture(t)
	firstID := fixture.user(t, "active", true)
	secondID := fixture.user(t, "active", true)
	first := fixture.principal(t, firstID)
	second := fixture.principal(t, secondID)
	service := NewService(fixture.db, audit.NewService(fixture.db))
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, operation := range []struct {
		principal access.Principal
		target    uuid.UUID
	}{{first, secondID}, {second, firstID}} {
		wait.Add(1)
		go func(operation struct {
			principal access.Principal
			target    uuid.UUID
		}) {
			defer wait.Done()
			<-start
			_, err := service.SetStatus(t.Context(), operation.principal, operation.target, "inactive")
			results <- err
		}(operation)
	}
	close(start)
	wait.Wait()
	close(results)

	successes, forbidden, unexpected := 0, 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrForbidden):
			forbidden++
		default:
			unexpected++
			t.Errorf("unexpected concurrent status error: %v", err)
		}
	}
	if successes != 1 || forbidden != 1 || unexpected != 0 {
		t.Fatalf("successes=%d forbidden=%d unexpected=%d", successes, forbidden, unexpected)
	}
	if count := fixture.activeSuperAdmins(t); count != 1 {
		t.Fatalf("active Super Admin count = %d, want 1", count)
	}
}

func TestConcurrentRepeatedDeactivationIsIdempotent(t *testing.T) {
	fixture := newAdminFixture(t)
	adminID := fixture.user(t, "active", true)
	targetID := fixture.user(t, "active", true)
	principal := fixture.principal(t, adminID)
	service := NewService(fixture.db, audit.NewService(fixture.db))
	start := make(chan struct{})
	results := make(chan error, 5)
	var wait sync.WaitGroup
	for range 5 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := service.SetStatus(t.Context(), principal, targetID, "inactive")
			results <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatalf("repeated deactivation failed: %v", err)
		}
	}
	if count := fixture.activeSuperAdmins(t); count != 1 {
		t.Fatalf("active Super Admin count = %d, want 1", count)
	}
}

func TestConcurrentActivationAndDeactivationPreserveInvariant(t *testing.T) {
	fixture := newAdminFixture(t)
	adminID := fixture.user(t, "active", true)
	targetID := fixture.user(t, "active", true)
	replacementID := fixture.user(t, "inactive", true)
	principal := fixture.principal(t, adminID)
	service := NewService(fixture.db, audit.NewService(fixture.db))
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for _, operation := range []struct {
		target uuid.UUID
		status string
	}{{targetID, "inactive"}, {replacementID, "active"}} {
		wait.Add(1)
		go func(operation struct {
			target uuid.UUID
			status string
		}) {
			defer wait.Done()
			<-start
			_, err := service.SetStatus(t.Context(), principal, operation.target, operation.status)
			results <- err
		}(operation)
	}
	close(start)
	wait.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	if count := fixture.activeSuperAdmins(t); count != 2 {
		t.Fatalf("active Super Admin count = %d, want 2", count)
	}
}

func TestStaffStatusAuditFailureRollsBackAfterLock(t *testing.T) {
	fixture := newAdminFixture(t)
	adminID := fixture.user(t, "active", true)
	targetID := fixture.user(t, "active", true)
	principal := fixture.principal(t, adminID)
	service := NewService(fixture.db, audit.NewService(fixture.db))
	if err := fixture.db.Exec(`
		CREATE OR REPLACE FUNCTION p84e1_reject_staff_audit() RETURNS trigger AS $$
		BEGIN
			IF NEW.event_type = 'account.deactivated' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER p84e1_reject_staff_audit_insert
		BEFORE INSERT ON security_audit_events
		FOR EACH ROW EXECUTE FUNCTION p84e1_reject_staff_audit()
	`).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetStatus(t.Context(), principal, targetID, "inactive"); err == nil {
		t.Fatal("expected injected staff audit failure")
	}
	if err := fixture.db.Exec(`
		DROP TRIGGER p84e1_reject_staff_audit_insert ON security_audit_events;
		DROP FUNCTION p84e1_reject_staff_audit()
	`).Error; err != nil {
		t.Fatal(err)
	}
	if count := fixture.activeSuperAdmins(t); count != 2 {
		t.Fatalf("failed audited mutation changed Super Admin count to %d", count)
	}
	if _, err := service.SetStatus(t.Context(), principal, targetID, "inactive"); err != nil {
		t.Fatalf("advisory lock was not released after rollback: %v", err)
	}
}
