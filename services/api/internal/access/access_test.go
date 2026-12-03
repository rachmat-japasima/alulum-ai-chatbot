package access

import (
	"testing"

	"github.com/google/uuid"
)

func TestScopedPermissions(t *testing.T) {
	unitA, unitB := uuid.New(), uuid.New()
	principal := Principal{Assignments: []Assignment{
		{RoleKey: "conversation-viewer", Scope: Scope{Type: ScopeUnit, EducationUnitIDs: []uuid.UUID{unitA}}, Permissions: []string{"conversations.read"}},
		{RoleKey: "knowledge-reviewer", Scope: Scope{Type: ScopeSelectedUnits, EducationUnitIDs: []uuid.UUID{unitA, unitB}}, Permissions: []string{"knowledge.review"}},
		{RoleKey: "unit-admin", Scope: Scope{Type: ScopeAllUnits}, Permissions: []string{"education_units.read"}},
	}}

	if !principal.AllowsUnit("conversations.read", unitA) {
		t.Fatal("single-unit assignment should allow its unit")
	}
	if principal.AllowsUnit("conversations.read", unitB) {
		t.Fatal("single-unit assignment must not allow another unit")
	}
	if !principal.AllowsUnit("knowledge.review", unitB) {
		t.Fatal("selected-units assignment should allow a selected unit")
	}
	if principal.AllowsSystem("education_units.read") {
		t.Fatal("all-units scope must not become system scope")
	}
	if all, _ := principal.AuthorizedUnits("education_units.read"); !all {
		t.Fatal("all-units assignment should authorize all units")
	}
}

func TestNoAssignmentsDenyByDefault(t *testing.T) {
	principal := Principal{}
	if principal.AllowsUnit("conversations.read", uuid.New()) || principal.AllowsSystem("settings.manage") {
		t.Fatal("empty principal must be denied")
	}
}
