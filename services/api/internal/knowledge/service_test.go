package knowledge

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rachmat-japasima/alulum-ai-chatbot/services/api/internal/access"
)

type fakeStore struct {
	mu              sync.Mutex
	execution       ExecutionContext
	results         []Result
	queriedUnit     uuid.UUID
	queriedLimit    int
	queriedAllUnits bool
}

func (s *fakeStore) LoadExecutionContext(context.Context, string) (ExecutionContext, error) {
	if s.execution.RunID == uuid.Nil {
		return ExecutionContext{}, ErrRunNotFound
	}
	return s.execution, nil
}

func (s *fakeStore) SearchPublishedChunks(_ context.Context, unitID uuid.UUID, _ string, limit int) ([]Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queriedUnit = unitID
	s.queriedLimit = limit
	s.queriedAllUnits = false
	return append([]Result(nil), s.results...), nil
}

func (s *fakeStore) SearchPublishedChunksAllUnits(_ context.Context, _ string, limit int) ([]Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queriedAllUnits = true
	s.queriedLimit = limit
	return append([]Result(nil), s.results...), nil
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
		RunID: uuid.New(), ConversationID: uuid.New(), OwnerUserID: &ownerID, EducationUnitID: &unitID,
		ChannelKey: "web", ChannelType: "web", ChannelProvider: "internal",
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
		store.results[index] = Result{ChunkID: uuid.New(), DocumentID: uuid.New(), Title: "Title", Content: strings.Repeat("é", 1300), EducationUnitID: *store.execution.EducationUnitID}
	}
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 3 || store.queriedLimit != 3 || store.queriedUnit != *store.execution.EducationUnitID || store.queriedAllUnits {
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
			unitID := uuid.New()
			store.execution.EducationUnitID = &unitID
		}, want: ErrScopeForbidden},
		{name: "inactive conversation", mutate: func(store *fakeStore, _ *Service) { store.execution.ConversationStatus = "closed" }, want: ErrScopeForbidden},
		{name: "web missing owner", mutate: func(store *fakeStore, _ *Service) { store.execution.OwnerUserID = nil }, want: ErrScopeForbidden},
		{name: "web missing unit", mutate: func(store *fakeStore, _ *Service) { store.execution.EducationUnitID = nil }, want: ErrScopeForbidden},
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

func whatsappFixture() (*fakeStore, *Service) {
	contactID := uuid.New()
	store := &fakeStore{execution: ExecutionContext{
		RunID: uuid.New(), ConversationID: uuid.New(), ContactID: &contactID,
		ChannelKey: "whatsapp", ChannelType: "whatsapp", ChannelProvider: "waha",
		ConversationStatus: "active", ExecutionStatus: "running", AllowedTools: []string{SearchTool},
		RunMetadata: []byte(`{"validated_scope":{"type":"all_units"}}`),
	}}
	return store, NewService(store, fakeAccess{})
}

func TestWhatsAppSearchUsesAllUnitsBranchOnlyWithPersistedScope(t *testing.T) {
	store, service := whatsappFixture()
	store.results = []Result{{ChunkID: uuid.New(), DocumentID: uuid.New(), Title: "T", Content: "C", EducationUnitID: uuid.New()}}
	response, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 5})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 1 || !store.queriedAllUnits || store.queriedLimit != 5 {
		t.Fatalf("whatsapp search did not use all-units query: %+v", store)
	}

	tests := []struct {
		name   string
		mutate func(*fakeStore)
		want   error
	}{
		{name: "missing validated scope", mutate: func(s *fakeStore) { s.execution.RunMetadata = []byte(`{}`) }, want: ErrScopeForbidden},
		{name: "wrong validated scope", mutate: func(s *fakeStore) { s.execution.RunMetadata = []byte(`{"validated_scope":{"type":"unit"}}`) }, want: ErrScopeForbidden},
		{name: "invalid metadata", mutate: func(s *fakeStore) { s.execution.RunMetadata = []byte(`not-json`) }, want: ErrScopeForbidden},
		{name: "wrong provider", mutate: func(s *fakeStore) { s.execution.ChannelProvider = "other" }, want: ErrScopeForbidden},
		{name: "owner not null", mutate: func(s *fakeStore) { id := uuid.New(); s.execution.OwnerUserID = &id }, want: ErrScopeForbidden},
		{name: "unit not null", mutate: func(s *fakeStore) { id := uuid.New(); s.execution.EducationUnitID = &id }, want: ErrScopeForbidden},
		{name: "contact missing", mutate: func(s *fakeStore) { s.execution.ContactID = nil }, want: ErrScopeForbidden},
		{name: "tool denied", mutate: func(s *fakeStore) { s.execution.AllowedTools = nil }, want: ErrToolNotAllowed},
		{name: "inactive run", mutate: func(s *fakeStore) { s.execution.ExecutionStatus = "completed" }, want: ErrRunNotActive},
		{name: "inactive conversation", mutate: func(s *fakeStore) { s.execution.ConversationStatus = "closed" }, want: ErrScopeForbidden},
		{name: "unknown run", mutate: func(s *fakeStore) { s.execution = ExecutionContext{} }, want: ErrRunNotFound},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, service := whatsappFixture()
			test.mutate(store)
			if _, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 5}); !errors.Is(err, test.want) {
				t.Fatalf("expected %v, got %v", test.want, err)
			}
			if store.queriedAllUnits {
				t.Fatal("rejected whatsapp search must not query knowledge")
			}
		})
	}
}

func TestWebSearchRejectsWhatsAppAndUnknownChannels(t *testing.T) {
	tests := []struct {
		name string
		edit func(*ExecutionContext)
	}{
		{name: "web channel with whatsapp provider metadata", edit: func(e *ExecutionContext) {
			e.ChannelKey = "whatsapp"
			e.ChannelType = "whatsapp"
			e.ChannelProvider = "waha"
		}},
		{name: "unknown channel type", edit: func(e *ExecutionContext) { e.ChannelType = "other" }},
		{name: "web branch with whatsapp scope shape", edit: func(e *ExecutionContext) { e.ChannelKey = "whatsapp"; e.ChannelType = "web" }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store, service := authorizedFixture()
			test.edit(&store.execution)
			if _, err := service.Search(context.Background(), SearchRequest{RequestID: "request-1", Query: "ppdb", Limit: 5}); !errors.Is(err, ErrScopeForbidden) {
				t.Fatalf("expected forbidden, got %v", err)
			}
			if store.queriedAllUnits || store.queriedUnit != uuid.Nil {
				t.Fatalf("rejected channel must not query knowledge: %+v", store)
			}
		})
	}
}
