package staffadmin

import (
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestStaffStatusControlsApplicationAccess(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	origin := uuid.MustParse("10000000-0000-0000-0000-000000000001")
	adminID, targetID := uuid.New(), uuid.New()
	for _, user := range []struct {
		id   uuid.UUID
		name string
	}{{adminID, "Status Admin"}, {targetID, "Status Target"}} {
		if err := db.Exec(`
			INSERT INTO users (id, email, display_name, organization_id, auth_user_id, auth_onboarding_completed_at)
			VALUES (?, ?, ?, ?, ?, now())
		`, user.id, fmt.Sprintf("status-%s@example.test", user.id), user.name, origin, uuid.New()).Error; err != nil {
			t.Fatal(err)
		}
	}
	var roleIDText string
	if err := db.Raw(`SELECT id::text FROM roles WHERE key = 'super_admin'`).Scan(&roleIDText).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`
		INSERT INTO user_role_assignments (user_id, role_id, scope_type, status, created_by, organization_id)
		VALUES (?, ?::uuid, 'system', 'active', ?, ?)
	`, adminID, roleIDText, adminID, origin).Error; err != nil {
		t.Fatal(err)
	}
	principal, err := access.NewService(access.NewPostgresRepository(db)).Principal(t.Context(), adminID)
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(db, nil)
	result, err := service.SetStatus(t.Context(), principal, targetID, "inactive")
	if err != nil || result.Email == "" {
		t.Fatalf("deactivate result=%+v error=%v", result, err)
	}
	var status string
	if err := db.Raw(`SELECT status FROM users WHERE id = ?`, targetID).Scan(&status).Error; err != nil || status != "inactive" {
		t.Fatalf("inactive status=%q error=%v", status, err)
	}
	if _, err := service.SetStatus(t.Context(), principal, targetID, "active"); err != nil {
		t.Fatal(err)
	}
	if err := db.Raw(`SELECT status FROM users WHERE id = ?`, targetID).Scan(&status).Error; err != nil || status != "active" {
		t.Fatalf("active status=%q error=%v", status, err)
	}
}
