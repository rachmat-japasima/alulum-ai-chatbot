package authrecovery

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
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
	service := NewService(db, audit.NewService(db))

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

func TestMFARecoveryReasonRuneBoundary(t *testing.T) {
	db := recoveryDB(t)
	principal, targetID := recoveryUsers(t, db)
	service := NewService(db, audit.NewService(db))

	// Multibyte content so 500 runes exceed 500 bytes: a byte-counted bound
	// would reject the accepted case below.
	accepted := strings.Repeat("é", 500)
	if len(accepted) <= 500 {
		t.Fatalf("fixture must exceed 500 bytes, got %d", len(accepted))
	}
	rejected := strings.Repeat("é", 501)
	if _, err := service.PrepareMFA(t.Context(), principal, targetID, rejected); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("501-rune reason error = %v, want ErrInvalidRequest", err)
	}
	prepared, err := service.PrepareMFA(t.Context(), principal, targetID, accepted)
	if err != nil {
		t.Fatalf("500-rune reason rejected: %v", err)
	}
	if prepared.ID == uuid.Nil {
		t.Fatal("500-rune reason produced no recovery action")
	}
}

func TestMFARecoveryFailureCodeTruncationKeepsValidUTF8(t *testing.T) {
	db := recoveryDB(t)
	principal, targetID := recoveryUsers(t, db)
	service := NewService(db, audit.NewService(db))

	prepared, err := service.PrepareMFA(t.Context(), principal, targetID, "helpdesk verified target identity")
	if err != nil {
		t.Fatal(err)
	}
	code := strings.Repeat("gagal-é", 20)
	if err := service.Transition(t.Context(), principal, prepared.ID, "failed", code); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.Raw(`SELECT failure_code FROM auth_recovery_actions WHERE id = ?`, prepared.ID).Row().Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !utf8.ValidString(stored) || utf8.RuneCountInString(stored) != 80 {
		t.Fatalf("stored failure_code runes=%d valid=%v", utf8.RuneCountInString(stored), utf8.ValidString(stored))
	}
	if stored != truncateRunes(code, 80) {
		t.Fatalf("stored failure_code = %q", stored)
	}
}

func TestTruncateRunesKeepsValidUTF8(t *testing.T) {
	code := strings.Repeat("é", 100)
	got := truncateRunes(code, 80)
	if got != strings.Repeat("é", 80) || !utf8.ValidString(got) {
		t.Fatalf("multibyte truncation = %q", got)
	}
	if short := truncateRunes("pendek", 80); short != "pendek" {
		t.Fatalf("short value changed = %q", short)
	}
}

func TestMFARecoveryAuditFailureRollsBackMutation(t *testing.T) {
	db := recoveryDB(t)
	principal, targetID := recoveryUsers(t, db)
	service := NewService(db, audit.NewService(db))

	if err := db.Exec(`
		CREATE OR REPLACE FUNCTION p84e1_reject_recovery_audit() RETURNS trigger AS $$
		BEGIN
			IF NEW.event_type = 'authentication.mfa_recovery.prepared' THEN
				RAISE EXCEPTION 'injected audit failure';
			END IF;
			RETURN NEW;
		END;
		$$ LANGUAGE plpgsql
	`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
		CREATE TRIGGER p84e1_reject_recovery_audit_insert
		BEFORE INSERT ON security_audit_events
		FOR EACH ROW EXECUTE FUNCTION p84e1_reject_recovery_audit()
	`).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Exec(`DROP TRIGGER IF EXISTS p84e1_reject_recovery_audit_insert ON security_audit_events`)
		db.Exec(`DROP FUNCTION IF EXISTS p84e1_reject_recovery_audit()`)
	})

	if _, err := service.PrepareMFA(t.Context(), principal, targetID, "helpdesk verified target identity"); err == nil {
		t.Fatal("expected injected audit failure")
	}
	var count int64
	if err := db.Raw(`SELECT count(*) FROM auth_recovery_actions WHERE target_user_id = ?`, targetID).Scan(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("recovery mutation committed without audit: count=%d", count)
	}
}
