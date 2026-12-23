package audit

import (
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestAuditReadPostgresFiltersVisibilityAndRedaction(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	orgID := uuid.New()
	if err := db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Audit Read Org')`, orgID, "auditread-"+orgID.String()).Error; err != nil {
		t.Fatal(err)
	}
	unitA, unitB := uuid.New(), uuid.New()
	for _, unit := range []uuid.UUID{unitA, unitB} {
		if err := db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Audit Unit', ?, ?)`,
			unit, unit.String()[:8], unit.String(), orgID).Error; err != nil {
			t.Fatal(err)
		}
	}
	actor := uuid.New()
	if err := db.Exec(`INSERT INTO users (id, email, display_name, organization_id, status) VALUES (?, ?, 'Audit Actor', ?, 'active')`,
		actor, actor.String()+"@example.test", orgID).Error; err != nil {
		t.Fatal(err)
	}
	foreignActor := uuid.New()
	service := NewService(db)
	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	mk := func(eventType, outcome string, unit *uuid.UUID, at time.Time, metadata map[string]any, resource string) {
		t.Helper()
		encoded, err := json.Marshal(metadata)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`
			INSERT INTO security_audit_events (
				event_type, outcome, actor_user_id, organization_id, education_unit_id,
				resource_type, resource_id, failure_code, subject_hash, ip_hash,
				request_id, trace_id, metadata, created_at
			) VALUES (?, ?, ?, ?, ?, 'conversation', ?, 'FAIL_CODE',
				'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
				'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
				'req-1', 'trace-1', ?::jsonb, ?)`,
			eventType, outcome, actor, orgID, unit, resource, string(encoded), at).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("conversation.taken_over", "success", &unitA, base, map[string]any{
		"conversation_id": "c1", "password": "secret-value", "nested": map[string]any{"api_token": "tok", "safe": "ok"},
	}, "conv-a")
	mk("conversation.taken_over", "success", &unitB, base.Add(time.Minute), map[string]any{"conversation_id": "c2"}, "conv-b")
	mk("conversation.unit_assigned", "denied", nil, base.Add(2*time.Minute), map[string]any{"conversation_id": "c3"}, "conv-null")
	mk("conversation.taken_over", "failure", &unitA, base.Add(3*time.Minute), map[string]any{"conversation_id": "c4"}, "conv-a2")
	mk("conversation.taken_over", "success", &unitA, base.Add(4*time.Minute), map[string]any{"conversation_id": "c5"}, "conv-a2")

	// Unit-scoped reader sees only that unit and hides system/null-unit rows.
	events, total, err := service.Query(ctx, ReadQuery{
		OrganizationID: orgID, UnitIDs: []uuid.UUID{unitA}, Limit: 50, Offset: 0,
	})
	if err != nil || total != 3 || len(events) != 3 {
		t.Fatalf("unit scope total=%d len=%d err=%v", total, len(events), err)
	}
	for _, event := range events {
		if event.EducationUnitID == nil || *event.EducationUnitID != unitA {
			t.Fatalf("unit scope leaked event: %+v", event)
		}
	}
	if events[0].Resource == nil || events[0].Resource.ID != "conv-a2" || events[0].CreatedAt != base.Add(4*time.Minute) {
		t.Fatalf("ordering/resource mismatch: %+v", events[0])
	}

	// all_units without system visibility hides NULL-unit rows.
	events, total, err = service.Query(ctx, ReadQuery{OrganizationID: orgID, AllUnits: true, Limit: 50})
	if err != nil || total != 4 || len(events) != 4 {
		t.Fatalf("all_units total=%d len=%d err=%v", total, len(events), err)
	}
	for _, event := range events {
		if event.EducationUnitID == nil {
			t.Fatalf("all_units without system leaked null unit: %+v", event)
		}
	}
	// System visibility includes NULL-unit rows.
	events, total, err = service.Query(ctx, ReadQuery{OrganizationID: orgID, AllUnits: true, IncludeSystemUnits: true, Limit: 50})
	if err != nil || total != 5 || len(events) != 5 {
		t.Fatalf("system total=%d len=%d err=%v", total, len(events), err)
	}

	// Redaction, actor join, and omitted hashes.
	var redacted *ReadEvent
	for i := range events {
		if events[i].Action == "conversation.taken_over" && events[i].Metadata["conversation_id"] == "c1" {
			redacted = &events[i]
		}
	}
	if redacted == nil {
		t.Fatalf("missing redacted event: %+v", events)
	}
	if _, ok := redacted.Metadata["password"]; ok {
		t.Fatalf("password leaked: %+v", redacted.Metadata)
	}
	nested, _ := redacted.Metadata["nested"].(map[string]any)
	if _, ok := nested["api_token"]; ok || nested["safe"] != "ok" {
		t.Fatalf("nested redaction mismatch: %+v", redacted.Metadata)
	}
	if redacted.Actor.UserID == nil || *redacted.Actor.UserID != actor || redacted.Actor.Email == nil || redacted.Actor.DisplayName == nil {
		t.Fatalf("actor mismatch: %+v", redacted.Actor)
	}
	if redacted.ID == "" || redacted.ID[0] == '0' {
		t.Fatalf("id not decimal string: %+v", redacted.ID)
	}
	if redacted.FailureCode == nil || *redacted.FailureCode != "FAIL_CODE" || redacted.RequestID == nil || *redacted.RequestID != "req-1" {
		t.Fatalf("failure/request mismatch: %+v", redacted)
	}

	// Filters: action, outcome, actor, resource, exact unit, time boundaries.
	from := base.Add(3 * time.Minute)
	to := base.Add(5 * time.Minute)
	events, total, err = service.Query(ctx, ReadQuery{
		OrganizationID: orgID, AllUnits: true, Unit: &unitA, Action: "conversation.taken_over",
		Outcome: "success", ActorUserID: &actor, ResourceType: "conversation", ResourceID: "conv-a2",
		From: &from, To: &to, Limit: 50,
	})
	if err != nil || total != 1 || len(events) != 1 || events[0].Resource.ID != "conv-a2" {
		t.Fatalf("filtered total=%d events=%+v err=%v", total, events, err)
	}
	events, total, err = service.Query(ctx, ReadQuery{
		OrganizationID: orgID, AllUnits: true, IncludeSystemUnits: true, Outcome: "denied", Limit: 50,
	})
	if err != nil || total != 1 || events[0].EducationUnitID != nil || events[0].Outcome != "denied" {
		t.Fatalf("denied filter total=%d events=%+v err=%v", total, events, err)
	}
	toBoundary := base.Add(4 * time.Minute)
	events, total, err = service.Query(ctx, ReadQuery{
		OrganizationID: orgID, AllUnits: true, IncludeSystemUnits: true, From: &base, To: &toBoundary, Limit: 2, Offset: 1,
	})
	if err != nil || total != 4 || len(events) != 2 {
		t.Fatalf("paginated total=%d len=%d err=%v", total, len(events), err)
	}
	if _, _, err := service.Query(ctx, ReadQuery{OrganizationID: orgID, UnitIDs: []uuid.UUID{}, Limit: 10}); err != nil {
		t.Fatalf("empty unit set should return empty result, got %v", err)
	}
	var none []ReadEvent
	var noneTotal int64
	none, noneTotal, err = service.Query(ctx, ReadQuery{OrganizationID: orgID, Limit: 10})
	if err != nil || noneTotal != 0 || len(none) != 0 {
		t.Fatalf("no visibility total=%d len=%d err=%v", noneTotal, len(none), err)
	}
	_ = foreignActor
	// Foreign org isolation.
	otherOrg := uuid.New()
	if err := db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Audit Other Org')`, otherOrg, "auditother-"+otherOrg.String()).Error; err != nil {
		t.Fatal(err)
	}
	none, noneTotal, err = service.Query(ctx, ReadQuery{OrganizationID: otherOrg, AllUnits: true, IncludeSystemUnits: true, Limit: 10})
	if err != nil || noneTotal != 0 || len(none) != 0 {
		t.Fatalf("other org total=%d len=%d err=%v", noneTotal, len(none), err)
	}

	if _, _, err := (*Service)(nil).Query(ctx, ReadQuery{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil service err=%v", err)
	}
	if _, _, err := NewService(nil).Query(ctx, ReadQuery{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("nil db err=%v", err)
	}
}
