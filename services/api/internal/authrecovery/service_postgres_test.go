package authrecovery

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func recoveryDB(t *testing.T) *gorm.DB {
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

func recoveryUsers(t *testing.T, db *gorm.DB) (access.Principal, uuid.UUID) {
	t.Helper()
	origin := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	adminID := uuid.New()
	targetID := uuid.New()
	for _, user := range []struct {
		id   uuid.UUID
		name string
	}{
		{adminID, "Recovery Admin"},
		{targetID, "Recovery Target"},
	} {
		if err := db.Exec(`
			INSERT INTO users (id, email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at)
			VALUES (?, ?, ?, ?, ?, now())
		`, user.id, fmt.Sprintf("recovery-%s@example.test", user.id), user.name, origin, uuid.New()).Error; err != nil {
			t.Fatal(err)
		}
	}
	var roleIDText string
	if err := db.Raw(`SELECT id::text FROM roles WHERE key = 'super_admin'`).Scan(&roleIDText).Error; err != nil {
		t.Fatal(err)
	}
	roleID := uuid.MustParse(roleIDText)
	if err := db.Exec(`
		INSERT INTO user_role_assignments (user_id, role_id, scope_type, status, created_by, organization_id)
		VALUES (?, ?, 'system', 'active', ?, ?)
	`, adminID, roleID, adminID, origin).Error; err != nil {
		t.Fatal(err)
	}
	principal, err := access.NewService(access.NewPostgresRepository(db)).Principal(t.Context(), adminID)
	if err != nil {
		t.Fatal(err)
	}
	return principal, targetID
}

func TestMFARecoveryConcurrencyAndTransition(t *testing.T) {
	db := recoveryDB(t)
	principal, targetID := recoveryUsers(t, db)
	service := NewService(db, nil)

	if _, err := service.PrepareMFA(t.Context(), principal, principal.UserID, "operator requested reset"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("self recovery error = %v", err)
	}
	if _, err := service.PrepareMFA(t.Context(), principal, targetID, "short"); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("reason validation error = %v", err)
	}

	var success Prepared
	var successes int
	var active, invalid, unexpected int
	var lock sync.Mutex
	var waitGroup sync.WaitGroup
	for range 5 {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			prepared, err := service.PrepareMFA(t.Context(), principal, targetID, "helpdesk verified target identity")
			lock.Lock()
			defer lock.Unlock()
			switch {
			case err == nil:
				successes++
				success = prepared
			case errors.Is(err, ErrActiveRecovery):
				active++
			case errors.Is(err, ErrInvalidRequest):
				invalid++
			default:
				unexpected++
				t.Errorf("unexpected recovery error: %v", err)
			}
		}()
	}
	waitGroup.Wait()
	if successes != 1 || success.ID == uuid.Nil || active != 4 || invalid != 0 || unexpected != 0 {
		t.Fatalf("successes=%d success=%+v active=%d invalid=%d unexpected=%d", successes, success, active, invalid, unexpected)
	}
	if err := service.Transition(t.Context(), principal, success.ID, "completed", ""); err != nil {
		t.Fatal(err)
	}
	if err := service.Transition(t.Context(), principal, success.ID, "completed", ""); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("replay transition error = %v", err)
	}
}
