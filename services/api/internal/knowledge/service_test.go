package knowledge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

type fakeStore struct {
	execution    ExecutionContext
	results      []Result
	queriedUnit  uuid.UUID
	queriedLimit int
}

func (s *fakeStore) LoadExecutionContext(context.Context, string) (ExecutionContext, error) {
	if s.execution.RunID == uuid.Nil {
		return ExecutionContext{}, ErrRunNotFound
	}
	return s.execution, nil
}

func (s *fakeStore) SearchPublishedChunks(_ context.Context, unitID uuid.UUID, _ string, limit int) ([]Result, error) {
	s.queriedUnit = unitID
	s.queriedLimit = limit
	return s.results, nil
}

type fakeAccess struct {
	principal access.Principal
	err       error
}

func (a fakeAccess) Principal(context.Context, uuid.UUID) (access.Principal, error) {
	return a.principal, a.err
}

func authorizedFixture() (*fakeStore, *Service) {
	ownerID, unitID := uuid.New(), uuid.New()
	store := &fakeStore{execution: ExecutionContext{
		RunID: uuid.New(), ConversationID: uuid.New(), OwnerUserID: ownerID, EducationUnitID: unitID,
		ConversationStatus: "active", ExecutionStatus: "running", AllowedTools: []string{SearchTool},
	}}
	principal := access.Principal{UserID: ownerID, Assignments: []access.Assignment{{
		Scope:       access.Scope{Type: access.ScopeUnit, EducationUnitIDs: []uuid.UUID{unitID}},
		Permissions: []string{PermissionRead},
	}}}
	return store, NewService(store, fakeAccess{principal: principal})
}

func TestAuthorizedSearchUsesPersistedUnitScope(t *testing.T) {
	store, service := authorizedFixture()
	store.results = make([]Result, 7)
	for index := range store.results {
		store.results[index] = Result{ChunkID: uuid.New(), DocumentID: uuid.New(), Title: "Title", Content: strings.Repeat("é", 1300), EducationUnitID: store.execution.EducationUnitID}
	}
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 3 || store.queriedLimit != 3 || store.queriedUnit != store.execution.EducationUnitID {
		t.Fatalf("unexpected bounded search: response=%d query=%+v", len(response.Results), store)
	}
	if len([]rune(response.Results[0].Content)) != MaxContentRunes {
		t.Fatalf("content was not bounded: %d", len([]rune(response.Results[0].Content)))
	}
}

func TestSearchFailsClosedForExecutionPolicyAndScope(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*fakeStore, *Service)
		want   error
	}{
		{name: "unknown request", mutate: func(store *fakeStore, _ *Service) { store.execution = ExecutionContext{} }, want: ErrRunNotFound},
		{name: "inactive run", mutate: func(store *fakeStore, _ *Service) { store.execution.ExecutionStatus = "completed" }, want: ErrRunNotActive},
		{name: "tool not allowed", mutate: func(store *fakeStore, _ *Service) { store.execution.AllowedTools = []string{"other_tool"} }, want: ErrToolNotAllowed},
		{name: "cross unit", mutate: func(store *fakeStore, service *Service) {
			store.execution.EducationUnitID = uuid.New()
		}, want: ErrScopeForbidden},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, service := authorizedFixture()
			test.mutate(store, service)
			_, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 5})
			if !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
		})
	}
}

func TestInvalidSearchRequest(t *testing.T) {
	_, service := authorizedFixture()
	for _, request := range []SearchRequest{
		{RequestID: "", Query: "ppdb", Limit: 5},
		{RequestID: " request", Query: "ppdb", Limit: 5},
		{RequestID: "request", Query: " ", Limit: 5},
		{RequestID: "request", Query: strings.Repeat("x", 501), Limit: 5},
		{RequestID: "request", Query: "ppdb", Limit: 0},
		{RequestID: "request", Query: "ppdb", Limit: 6},
	} {
		if _, err := service.Search(context.Background(), request); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("expected invalid request for %+v, got %v", request, err)
		}
	}
}
