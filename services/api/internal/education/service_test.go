package education

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

type repositorySpy struct {
	all     bool
	unitIDs []uuid.UUID
}

func (s *repositorySpy) ListUnits(_ context.Context, all bool, unitIDs []uuid.UUID, _ ListParams) ([]Unit, int64, error) {
	s.all = all
	s.unitIDs = unitIDs
	return []Unit{}, 0, nil
}

func TestListUnitsUsesAuthorizedScope(t *testing.T) {
	unitID := uuid.New()
	repository := &repositorySpy{}
	svc := NewService(repository)
	principal := access.Principal{Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{PermissionRead},
	}}}

	if _, _, err := svc.ListUnits(context.Background(), principal, ListParams{Limit: 10}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repository.all || len(repository.unitIDs) != 1 || repository.unitIDs[0] != unitID {
		t.Fatalf("repository received wrong scope: all=%v units=%v", repository.all, repository.unitIDs)
	}
}

func TestListUnitsDeniesWithoutPermission(t *testing.T) {
	svc := NewService(&repositorySpy{})
	if _, _, err := svc.ListUnits(context.Background(), access.Principal{}, ListParams{Limit: 10}); err != ErrForbidden {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
}
