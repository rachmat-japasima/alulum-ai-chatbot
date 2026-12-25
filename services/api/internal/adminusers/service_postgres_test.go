package adminusers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/audit"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/staffadmin"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type adminUsersFixture struct {
	db     *gorm.DB
	orgID  uuid.UUID
	unitA  uuid.UUID
	unitB  uuid.UUID
	admin  uuid.UUID
	target uuid.UUID
	other  uuid.UUID
}

func newAdminUsersFixture(t *testing.T) adminUsersFixture {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set")
	}
	db, err := gorm.Open(postgres.Open(url), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	orgID := uuid.New()
	if err := db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Admin Users Integration Org')`, orgID, "adminusers-"+orgID.String()).Error; err != nil {
		t.Fatal(err)
	}
	unitA, unitB := uuid.New(), uuid.New()
	for _, unit := range []uuid.UUID{unitA, unitB} {
		if err := db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Admin Users Unit', ?, ?)`,
			unit, unit.String()[:8], unit.String(), orgID).Error; err != nil {
			t.Fatal(err)
		}
	}
	mkUser := func(label string) uuid.UUID {
		id := uuid.New()
		if err := db.Exec(`INSERT INTO users (id, email, display_name, organization_id, status) VALUES (?, ?, ?, ?, 'active')`,
			id, fmt.Sprintf("%s-%s@example.test", label, id), "Admin Users "+label, orgID).Error; err != nil {
			t.Fatal(err)
		}
		return id
	}
	admin := mkUser("admin")
	target := mkUser("target")
	other := mkUser("other")
	if err := db.Exec(`
		INSERT INTO user_role_assignments (user_id, role_id, scope_type, status, organization_id)
		SELECT ?, id, 'system', 'active', ? FROM roles WHERE key = 'super_admin'`,
		admin, orgID).Error; err != nil {
		t.Fatal(err)
	}
	return adminUsersFixture{db: db, orgID: orgID, unitA: unitA, unitB: unitB, admin: admin, target: target, other: other}
}

func (f adminUsersFixture) principal(t *testing.T, id uuid.UUID) access.Principal {
	t.Helper()
	principal, err := access.NewService(access.NewPostgresRepository(f.db)).Principal(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return principal
}

func (f adminUsersFixture) assign(t *testing.T, userID uuid.UUID, roleKey, scope string, units ...uuid.UUID) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := f.db.Exec(`
		INSERT INTO user_role_assignments (id, user_id, role_id, scope_type, status, organization_id)
		SELECT ?, ?, id, ?, 'active', ? FROM roles WHERE key = ?`,
		id, userID, scope, f.orgID, roleKey).Error; err != nil {
		t.Fatal(err)
	}
	for _, unit := range units {
		if err := f.db.Exec(`INSERT INTO user_role_assignment_scopes (assignment_id, education_unit_id) VALUES (?, ?)`, id, unit).Error; err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestAdminUsersPostgresReadAndCatalog(t *testing.T) {
	f := newAdminUsersFixture(t)
	ctx := t.Context()
	service := NewService(f.db, audit.NewService(f.db))
	adminPrincipal := f.principal(t, f.admin)

	selectedID := f.assign(t, f.target, "authorized_staff", "selected_units", f.unitA)
	if err := f.db.Exec(`UPDATE users SET status = 'inactive' WHERE id = ?`, f.other).Error; err != nil {
		t.Fatal(err)
	}

	users, total, err := service.ListUsers(ctx, adminPrincipal, UserFilter{}, 50, 0)
	if err != nil || total != 3 || len(users) != 3 {
		t.Fatalf("list users total=%d len=%d err=%v", total, len(users), err)
	}
	var targetRow *UserSummary
	for i := range users {
		if users[i].ID == f.target {
			targetRow = &users[i]
		}
	}
	if targetRow == nil || len(targetRow.Assignments) != 1 || targetRow.Assignments[0].ID != selectedID || len(targetRow.Assignments[0].EducationUnitIDs) != 1 || targetRow.Assignments[0].EducationUnitIDs[0] != f.unitA {
		t.Fatalf("target assignments mismatch: %+v", targetRow)
	}
	if users, total, err = service.ListUsers(ctx, adminPrincipal, UserFilter{Status: "inactive", Role: "authorized_staff", Unit: &f.unitA}, 50, 0); err != nil || total != 0 || len(users) != 0 {
		t.Fatalf("combined filters total=%d len=%d err=%v", total, len(users), err)
	}
	if users, total, err = service.ListUsers(ctx, adminPrincipal, UserFilter{Role: "authorized_staff", Unit: &f.unitA}, 50, 0); err != nil || total != 1 || len(users) != 1 || users[0].ID != f.target {
		t.Fatalf("role+unit filter total=%d users=%+v err=%v", total, users, err)
	}
	if _, _, err = service.ListUsers(ctx, adminPrincipal, UserFilter{Role: "missing_role"}, 50, 0); !errors.Is(err, ErrInvalidRole) {
		t.Fatalf("unknown role err=%v", err)
	}

	unitAdmin := f.other
	if err := f.db.Exec(`UPDATE users SET status = 'active' WHERE id = ?`, unitAdmin).Error; err != nil {
		t.Fatal(err)
	}
	f.assign(t, unitAdmin, "administrator", "unit", f.unitA)
	if _, _, err = service.ListUsers(ctx, f.principal(t, unitAdmin), UserFilter{}, 50, 0); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unit-scoped users.read should be forbidden, got %v", err)
	}

	detail, err := service.GetUser(ctx, adminPrincipal, f.target)
	if err != nil {
		t.Fatal(err)
	}
	if len(detail.Assignments) != 1 || len(detail.EffectivePermissions) == 0 {
		t.Fatalf("detail mismatch: %+v", detail)
	}
	hasAdminRead := false
	for _, key := range detail.EffectivePermissions {
		if key == "conversations.admin_read" {
			hasAdminRead = true
		}
	}
	if !hasAdminRead {
		t.Fatalf("effective permissions missing admin_read: %+v", detail.EffectivePermissions)
	}
	if _, err := service.GetUser(ctx, adminPrincipal, uuid.New()); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("missing user err=%v", err)
	}
	otherOrg := uuid.New()
	if err := f.db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Other Org')`, otherOrg, "other-"+otherOrg.String()).Error; err != nil {
		t.Fatal(err)
	}
	foreign := uuid.New()
	if err := f.db.Exec(`INSERT INTO users (id, email, display_name, organization_id) VALUES (?, ?, 'Foreign', ?)`, foreign, foreign.String()+"@example.test", otherOrg).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := service.GetUser(ctx, adminPrincipal, foreign); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("foreign user err=%v", err)
	}

	catalog, err := service.Catalog(ctx, adminPrincipal)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Roles) < 3 || len(catalog.Permissions) == 0 {
		t.Fatalf("catalog too small: %+v", catalog)
	}
	foundRole := false
	for _, role := range catalog.Roles {
		if role.Key == "authorized_staff" {
			foundRole = true
		}
	}
	if !foundRole {
		t.Fatalf("catalog missing authorized_staff: %+v", catalog.Roles)
	}
}

func TestAdminUsersPostgresAssignmentLifecycle(t *testing.T) {
	f := newAdminUsersFixture(t)
	ctx := t.Context()
	auditService := audit.NewService(f.db)
	service := NewService(f.db, auditService)
	adminPrincipal := f.principal(t, f.admin)

	created, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "selected_units", EducationUnitIDs: []uuid.UUID{f.unitB, f.unitA},
	}, "create-key-1")
	if err != nil || replayed || created.Revision != 1 || len(created.EducationUnitIDs) != 2 {
		t.Fatalf("create created=%+v replayed=%v err=%v", created, replayed, err)
	}
	replay, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "selected_units", EducationUnitIDs: []uuid.UUID{f.unitA, f.unitB},
	}, "create-key-1")
	if err != nil || !replayed || replay.ID != created.ID || replay.Revision != 1 {
		t.Fatalf("replay=%+v replayed=%v err=%v", replay, replayed, err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "all_units",
	}, "create-key-1"); !errors.Is(err, ErrIdempotencyKeyReused) {
		t.Fatalf("reused key err=%v", err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "selected_units", EducationUnitIDs: []uuid.UUID{f.unitA, f.unitB},
	}, "create-duplicate"); !errors.Is(err, ErrAssignmentExists) {
		t.Fatalf("duplicate err=%v", err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.admin, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "all_units",
	}, "self-key"); !errors.Is(err, ErrSelfAssignmentForbidden) {
		t.Fatalf("self err=%v", err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "super_admin", ScopeType: "all_units",
	}, "bad-scope"); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("super_admin non-system err=%v", err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "unit", EducationUnitIDs: []uuid.UUID{f.unitA, f.unitB},
	}, "bad-unit-count"); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("unit two units err=%v", err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "selected_units", EducationUnitIDs: []uuid.UUID{f.unitA, f.unitA},
	}, "dup-unit"); !errors.Is(err, ErrInvalidEducationUnit) {
		t.Fatalf("duplicate unit err=%v", err)
	}
	otherOrg := uuid.New()
	if err := f.db.Exec(`INSERT INTO organizations (id, key, name) VALUES (?, ?, 'Other Org')`, otherOrg, "other-"+otherOrg.String()).Error; err != nil {
		t.Fatal(err)
	}
	foreignUnit := uuid.New()
	if err := f.db.Exec(`INSERT INTO education_units (id, code, name, slug, organization_id) VALUES (?, ?, 'Foreign Unit', ?, ?)`,
		foreignUnit, foreignUnit.String()[:8], foreignUnit.String(), otherOrg).Error; err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "unit", EducationUnitIDs: []uuid.UUID{foreignUnit},
	}, "foreign-unit"); !errors.Is(err, ErrEducationUnitUnavailable) {
		t.Fatalf("foreign unit err=%v", err)
	}

	// Update scope with stale revision conflicts, then replay of the committed
	// request must still return the original snapshot before revision checks.
	updated, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 1, ScopeType: ptr("unit"), EducationUnitIDs: &[]uuid.UUID{f.unitA},
	}, "update-key-1")
	if err != nil || replayed || updated.Revision != 2 || updated.ScopeType != "unit" || len(updated.EducationUnitIDs) != 1 {
		t.Fatalf("update updated=%+v replayed=%v err=%v", updated, replayed, err)
	}
	replayedUpdate, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 1, ScopeType: ptr("unit"), EducationUnitIDs: &[]uuid.UUID{f.unitA},
	}, "update-key-1")
	if err != nil || !replayed || replayedUpdate.Revision != 2 || replayedUpdate.ScopeType != "unit" {
		t.Fatalf("update replay=%+v replayed=%v err=%v", replayedUpdate, replayed, err)
	}
	var conflict *AccessRevisionConflictError
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 1, Status: ptr("inactive"),
	}, "update-stale"); !errors.As(err, &conflict) || conflict.Current != 2 || conflict.Expected != 1 {
		t.Fatalf("stale update err=%v", err)
	}
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 2, ScopeType: ptr("selected_units"),
	}, "update-missing-units"); !errors.Is(err, ErrInvalidScope) {
		t.Fatalf("scope change without units err=%v", err)
	}
	deactivated, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 2, Status: ptr("inactive"),
	}, "update-deactivate")
	if err != nil || replayed || deactivated.Status != "inactive" || deactivated.Revision != 3 {
		t.Fatalf("deactivate=%+v replayed=%v err=%v", deactivated, replayed, err)
	}
	reactivated, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 3, Status: ptr("active"), ScopeType: ptr("all_units"), EducationUnitIDs: &[]uuid.UUID{},
	}, "update-reactivate")
	if err != nil || reactivated.Status != "active" || reactivated.Revision != 4 || reactivated.ScopeType != "all_units" || len(reactivated.EducationUnitIDs) != 0 {
		t.Fatalf("reactivate=%+v err=%v", reactivated, err)
	}
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.other, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 4, Status: ptr("inactive"),
	}, "wrong-target"); !errors.Is(err, ErrAssignmentNotFound) {
		t.Fatalf("wrong target err=%v", err)
	}

	// Last active super admin guard.
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.admin, uuid.New(), UpdateAssignmentRequest{
		ExpectedRevision: 1, Status: ptr("inactive"),
	}, "self-update"); !errors.Is(err, ErrSelfAssignmentForbidden) {
		t.Fatalf("self update err=%v", err)
	}
	secondAdmin := uuid.New()
	if err := f.db.Exec(`INSERT INTO users (id, email, display_name, organization_id, status) VALUES (?, ?, 'Second Admin', ?, 'active')`,
		secondAdmin, secondAdmin.String()+"@example.test", f.orgID).Error; err != nil {
		t.Fatal(err)
	}
	secondAssignment := f.assign(t, secondAdmin, "super_admin", "system")
	// Remove the first admin's assignment from the count by mutating direct SQL
	// only after confirming our caller can manage another admin assignment.
	secondUpdated, _, err := service.UpdateAssignment(ctx, adminPrincipal, secondAdmin, secondAssignment, UpdateAssignmentRequest{
		ExpectedRevision: 1, Status: ptr("inactive"),
	}, "deactivate-second-admin")
	if err != nil || secondUpdated.Status != "inactive" {
		// With two active super admins this must succeed; if it fails, log state.
		t.Fatalf("deactivate second admin=%+v err=%v", secondUpdated, err)
	}
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, secondAdmin, secondAssignment, UpdateAssignmentRequest{
		ExpectedRevision: 2, Status: ptr("active"),
	}, "reactivate-second-admin"); err != nil {
		t.Fatalf("reactivate second admin err=%v", err)
	}

	events, total, err := auditService.Query(ctx, audit.ReadQuery{
		OrganizationID: f.orgID, AllUnits: true, IncludeSystemUnits: true,
		ResourceType: "user_assignment", ResourceID: created.ID.String(), Limit: 50,
	})
	if err != nil || total < 4 || len(events) < 4 {
		t.Fatalf("audit events total=%d len=%d err=%v", total, len(events), err)
	}
	actions := map[string]bool{}
	for _, event := range events {
		actions[event.Action] = true
	}
	for _, want := range []string{"user.assignment.created", "user.assignment.updated", "user.assignment.deactivated", "user.assignment.reactivated"} {
		if !actions[want] {
			t.Fatalf("missing audit action %s in %+v", want, actions)
		}
	}
}

func TestAssignmentRevisionInvalidatedByStaffDeactivation(t *testing.T) {
	f := newAdminUsersFixture(t)
	ctx := t.Context()
	auditService := audit.NewService(f.db)
	service := NewService(f.db, auditService)
	adminPrincipal := f.principal(t, f.admin)

	created, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "selected_units", EducationUnitIDs: []uuid.UUID{f.unitA},
	}, "create-before-status")
	if err != nil || replayed || created.Revision != 1 {
		t.Fatalf("create created=%+v replayed=%v err=%v", created, replayed, err)
	}
	if _, err := staffadmin.NewService(f.db, auditService).SetStatus(ctx, adminPrincipal, f.target, "inactive"); err != nil {
		t.Fatalf("deactivate target: %v", err)
	}
	var deactivated struct {
		Status   string
		Revision int64
	}
	if err := f.db.Raw(`SELECT status, revision FROM user_role_assignments WHERE id = ?`, created.ID).Scan(&deactivated).Error; err != nil {
		t.Fatal(err)
	}
	if deactivated.Status != "inactive" || deactivated.Revision != 2 {
		t.Fatalf("deactivated assignment=%+v", deactivated)
	}
	var conflict *AccessRevisionConflictError
	if _, _, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, created.ID, UpdateAssignmentRequest{
		ExpectedRevision: 1, Status: ptr("active"),
	}, "stale-after-deactivate"); !errors.As(err, &conflict) || conflict.Expected != 1 || conflict.Current != 2 {
		t.Fatalf("stale assignment update after deactivation err=%v", err)
	}
}

func assertEmptyEducationUnitIDsJSON(t *testing.T, label string, assignment Assignment) {
	t.Helper()
	raw, err := json.Marshal(assignment)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		EducationUnitIDs json.RawMessage `json:"education_unit_ids"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if string(got.EducationUnitIDs) != "[]" {
		t.Fatalf("%s education_unit_ids JSON = %s, want []; raw=%s", label, got.EducationUnitIDs, raw)
	}
}

func TestAdminUsersPostgresAssignmentEmptyUnitArrayJSON(t *testing.T) {
	f := newAdminUsersFixture(t)
	ctx := t.Context()
	service := NewService(f.db, audit.NewService(f.db))
	adminPrincipal := f.principal(t, f.admin)

	allUnits, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "all_units",
	}, "json-create-all-units")
	if err != nil || replayed || allUnits.ScopeType != "all_units" || allUnits.EducationUnitIDs == nil {
		t.Fatalf("create all_units=%+v replayed=%v err=%v", allUnits, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "create all_units", allUnits)
	allUnitsReplay, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.target, CreateAssignmentRequest{
		RoleKey: "authorized_staff", ScopeType: "all_units",
	}, "json-create-all-units")
	if err != nil || !replayed || allUnitsReplay.EducationUnitIDs == nil {
		t.Fatalf("replay all_units=%+v replayed=%v err=%v", allUnitsReplay, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "create all_units replay", allUnitsReplay)

	system, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.other, CreateAssignmentRequest{
		RoleKey: "super_admin", ScopeType: "system",
	}, "json-create-system")
	if err != nil || replayed || system.ScopeType != "system" || system.EducationUnitIDs == nil {
		t.Fatalf("create system=%+v replayed=%v err=%v", system, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "create system", system)
	systemReplay, replayed, err := service.CreateAssignment(ctx, adminPrincipal, f.other, CreateAssignmentRequest{
		RoleKey: "super_admin", ScopeType: "system",
	}, "json-create-system")
	if err != nil || !replayed || systemReplay.EducationUnitIDs == nil {
		t.Fatalf("replay system=%+v replayed=%v err=%v", systemReplay, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "create system replay", systemReplay)

	updated, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, allUnits.ID, UpdateAssignmentRequest{
		ExpectedRevision: 1, ScopeType: ptr("unit"), EducationUnitIDs: &[]uuid.UUID{f.unitA},
	}, "json-update-unit")
	if err != nil || replayed || len(updated.EducationUnitIDs) != 1 || updated.EducationUnitIDs[0] != f.unitA {
		t.Fatalf("update unit=%+v replayed=%v err=%v", updated, replayed, err)
	}
	backToAll, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, allUnits.ID, UpdateAssignmentRequest{
		ExpectedRevision: 2, ScopeType: ptr("all_units"), EducationUnitIDs: &[]uuid.UUID{},
	}, "json-update-all-units")
	if err != nil || replayed || backToAll.ScopeType != "all_units" || backToAll.EducationUnitIDs == nil {
		t.Fatalf("update all_units=%+v replayed=%v err=%v", backToAll, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "update all_units", backToAll)
	backReplay, replayed, err := service.UpdateAssignment(ctx, adminPrincipal, f.target, allUnits.ID, UpdateAssignmentRequest{
		ExpectedRevision: 2, ScopeType: ptr("all_units"), EducationUnitIDs: &[]uuid.UUID{},
	}, "json-update-all-units")
	if err != nil || !replayed || backReplay.EducationUnitIDs == nil {
		t.Fatalf("update all_units replay=%+v replayed=%v err=%v", backReplay, replayed, err)
	}
	assertEmptyEducationUnitIDsJSON(t, "update all_units replay", backReplay)

	detail, err := service.GetUser(ctx, adminPrincipal, f.target)
	if err != nil {
		t.Fatal(err)
	}
	detailRaw, _ := json.Marshal(detail)
	if strings.Contains(string(detailRaw), `"education_unit_ids":null`) {
		t.Fatalf("detail contains null education_unit_ids: %s", detailRaw)
	}
	for _, assignment := range detail.Assignments {
		if len(assignment.EducationUnitIDs) == 0 {
			assertEmptyEducationUnitIDsJSON(t, "read detail", assignment)
		}
	}
	users, _, err := service.ListUsers(ctx, adminPrincipal, UserFilter{}, 50, 0)
	if err != nil {
		t.Fatal(err)
	}
	listRaw, _ := json.Marshal(users)
	if strings.Contains(string(listRaw), `"education_unit_ids":null`) {
		t.Fatalf("list contains null education_unit_ids: %s", listRaw)
	}
	foundSystem := false
	for _, user := range users {
		for _, assignment := range user.Assignments {
			if user.ID == f.other && assignment.ID == system.ID && assignment.ScopeType == "system" {
				foundSystem = true
			}
			if len(assignment.EducationUnitIDs) == 0 {
				assertEmptyEducationUnitIDsJSON(t, "read list", assignment)
			}
		}
	}
	if !foundSystem {
		t.Fatalf("system assignment missing from list: %s", listRaw)
	}
}

func ptr[T any](value T) *T { return &value }
