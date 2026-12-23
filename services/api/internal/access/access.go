package access

import (
	"errors"
	"sort"

	"github.com/google/uuid"
)

const (
	ScopeSystem        ScopeType = "system"
	ScopeAllUnits      ScopeType = "all_units"
	ScopeSelectedUnits ScopeType = "selected_units"
	ScopeUnit          ScopeType = "unit"
)

var (
	ErrUserNotFound = errors.New("user not found")
	ErrInactiveUser = errors.New("user is inactive")
)

type ScopeType string

type Scope struct {
	Type             ScopeType
	EducationUnitIDs []uuid.UUID
}

type Assignment struct {
	ID          uuid.UUID
	RoleKey     string
	Scope       Scope
	Permissions []string
}

type Principal struct {
	UserID         uuid.UUID
	OrganizationID uuid.UUID
	Email          string
	DisplayName    string
	Assignments    []Assignment
}

func (p Principal) HasSystemRole(roleKey string) bool {
	for _, assignment := range p.Assignments {
		if assignment.Scope.Type == ScopeSystem && assignment.RoleKey == roleKey {
			return true
		}
	}
	return false
}

func (p Principal) PermissionSet() []string {
	seen := make(map[string]struct{})
	for _, assignment := range p.Assignments {
		for _, permission := range assignment.Permissions {
			seen[permission] = struct{}{}
		}
	}
	permissions := make([]string, 0, len(seen))
	for permission := range seen {
		permissions = append(permissions, permission)
	}
	sort.Strings(permissions)
	return permissions
}

func (p Principal) HasPermission(permission string) bool {
	for _, assignment := range p.Assignments {
		if contains(assignment.Permissions, permission) {
			return true
		}
	}
	return false
}

func (p Principal) AllowsSystem(permission string) bool {
	for _, assignment := range p.Assignments {
		if assignment.Scope.Type == ScopeSystem && contains(assignment.Permissions, permission) {
			return true
		}
	}
	return false
}

func (p Principal) AllowsUnit(permission string, unitID uuid.UUID) bool {
	for _, assignment := range p.Assignments {
		if !contains(assignment.Permissions, permission) {
			continue
		}
		switch assignment.Scope.Type {
		case ScopeSystem, ScopeAllUnits:
			return true
		case ScopeSelectedUnits, ScopeUnit:
			if containsUUID(assignment.Scope.EducationUnitIDs, unitID) {
				return true
			}
		}
	}
	return false
}

// AuthorizedUnits returns all=true when the permission covers every unit.
// Otherwise it returns the deduplicated set of explicitly scoped unit IDs.
func (p Principal) AuthorizedUnits(permission string) (all bool, unitIDs []uuid.UUID) {
	seen := make(map[uuid.UUID]struct{})
	for _, assignment := range p.Assignments {
		if !contains(assignment.Permissions, permission) {
			continue
		}
		switch assignment.Scope.Type {
		case ScopeSystem, ScopeAllUnits:
			return true, nil
		case ScopeSelectedUnits, ScopeUnit:
			for _, unitID := range assignment.Scope.EducationUnitIDs {
				seen[unitID] = struct{}{}
			}
		}
	}
	ids := make([]uuid.UUID, 0, len(seen))
	for unitID := range seen {
		ids = append(ids, unitID)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i].String() < ids[j].String() })
	return false, ids
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func containsUUID(values []uuid.UUID, target uuid.UUID) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
